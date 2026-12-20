package archive

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
)

// SyncStatus is the state of a sync that the UI polls.
type SyncStatus struct {
	Running    bool   `json:"running"`
	Finished   bool   `json:"finished"`
	Cancelled  bool   `json:"cancelled"`
	Comparing  bool   `json:"comparing"` // still reading both sides
	Total      int    `json:"total"`     // files the sync touches
	Done       int    `json:"done"`
	Bytes      int64  `json:"bytes"` // read locally (copy, verify)
	TotalBytes int64  `json:"totalBytes"`
	Current    string `json:"current"`
	Copied     int    `json:"copied"`
	Replaced   int    `json:"replaced"`
	Moved      int    `json:"moved"`
	Skipped    int    `json:"skipped"` // duplicate, already identical on the NAS
	// Deleting (StartDelete) uses the same job:
	Deleting       bool `json:"deleting,omitempty"`
	Deleted        int  `json:"deleted"`
	Kept           int  `json:"kept"`           // not deleted because something changed since the comparison
	FoldersRemoved int  `json:"foldersRemoved"` // empty folders removed
	LocalRemoved   int  `json:"localRemoved"`   // of those, also locally (photo folders that were already empty locally)
	// Freeing up local space (StartFree) uses it too; Kept then counts folders:
	Freeing    bool     `json:"freeing,omitempty"`
	Freed      int      `json:"freed"`      // photo folders deleted locally
	FreedBytes int64    `json:"freedBytes"` // this much space freed
	Seconds    float64  `json:"seconds"`    // running time so far, after the end the duration
	Errors     []string `json:"errors,omitempty"`
}

// SyncJob is a running or finished sync.
type SyncJob struct {
	mu     sync.Mutex
	st     SyncStatus
	cancel context.CancelFunc
	start  time.Time // for SyncStatus.Seconds
	end    time.Time // zero while the sync is running
}

// Status returns a copy of the state.
func (j *SyncJob) Status() SyncStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.st
	st.Errors = append([]string(nil), j.st.Errors...)
	st.Seconds = importer.Elapsed(j.start, j.end)
	return st
}

// Cancel aborts after the current file.
func (j *SyncJob) Cancel() { j.cancel() }

func (j *SyncJob) update(f func(*SyncStatus)) {
	j.mu.Lock()
	f(&j.st)
	j.mu.Unlock()
}

func (j *SyncJob) fail(format string, args ...any) {
	j.update(func(s *SyncStatus) { s.Errors = append(s.Errors, i18n.Sprintf(format, args...)) })
}

// StartSync starts the sync in its own goroutine. folders are the
// checked photo folders (keys lowercase, as in the preview);
// everything else stays as it is. Nothing is deleted on the NAS.
func StartSync(cfg config.Config, proto *Protocol, folders map[string]bool) *SyncJob {
	return startJob(SyncStatus{}, func(ctx context.Context, j *SyncJob) { j.run(ctx, cfg, proto, folders) })
}

// syncTask is a file the sync touches.
type syncTask struct {
	act   Action // ActionCopy, ActionReplace, ActionMove, ActionDuplicate or "" (record only)
	local FileInfo
	from  string // move/duplicate: NAS path
}

func (j *SyncJob) run(ctx context.Context, cfg config.Config, proto *Protocol, folders map[string]bool) {
	// Compare afresh – something may have changed locally or on the NAS since the preview.
	c, err := compare(ctx, cfg, proto, nil)
	if err != nil {
		j.fail("%v", err)
		return
	}
	// Write test right before: better say right away that it doesn't work than midway.
	if _, err := Check(ctx, cfg); err != nil {
		j.fail("%v", err)
		return
	}
	workID, err := importer.EnsureFolderID(cfg.WorkDir)
	if err != nil {
		j.fail("%v", err)
		return
	}
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		j.fail("NAS-Ordner öffnen: %v", err)
		return
	}
	defer root.Close()
	defer func() {
		if err := proto.Save(); err != nil {
			j.fail("Sync-Protokoll speichern: %v", err)
		}
	}()
	// Which working folder was synced: deleting only makes suggestions as long as it's the same one.
	proto.SetWorkPath(workID, c.dir, filepath.Clean(cfg.WorkDir))

	// At the end, remove folders that files were moved out of if they're empty
	// (folder renamed) – even after cancelling. Never beyond the photo folder.
	nasFolder := map[string]string{}
	for _, n := range c.nas.Files {
		nasFolder[strings.ToLower(n.Path)] = n.Folder
	}
	renameTo := map[string]string{} // renamed NAS photo folder (lowercase) → new name
	for _, r := range c.preview.Renamed {
		renameTo[strings.ToLower(r.From)] = r.To
	}
	movedFrom := map[string]string{} // folder (lowercase) → [folder, photo folder]
	var movedDirs [][2]string
	defer func() {
		for _, m := range movedDirs {
			if _, err := pruneUp(root, m[0], m[1]); err != nil {
				j.fail("%s aufräumen: %v", m[0], err)
			}
		}
	}()

	tasks := plan(c, folders)
	var total int64
	for _, t := range tasks {
		total += t.local.Size
	}
	j.update(func(s *SyncStatus) { s.Comparing, s.Total, s.TotalBytes = false, len(tasks), total })

	// Remove partial copies from an aborted run – but only of files the
	// sync put there or is putting there now. It doesn't touch a foreign .part.
	ours := map[string]bool{}
	for k := range c.synced {
		ours[k] = true
	}
	for _, t := range tasks {
		ours[strings.ToLower(t.local.Path)] = true
	}
	for _, f := range c.nas.Partial {
		if folders[strings.ToLower(f.Folder)] && ours[strings.TrimSuffix(strings.ToLower(f.Path), partSuffix)] {
			if err := root.Remove(f.Path); err != nil {
				j.fail("%s: %v", f.Path, err)
			}
		}
	}

	countBytes := func(n int64) { j.update(func(s *SyncStatus) { s.Bytes += n }) }
	saved := time.Now()
	for _, t := range tasks {
		if ctx.Err() != nil {
			return
		}
		j.update(func(s *SyncStatus) { s.Current = t.local.Path })
		rec, gone, err := j.do(root, cfg.WorkDir, c.synced, t, countBytes)
		if err != nil {
			j.fail("%s: %v", t.local.Path, err)
		}
		if gone != "" {
			proto.Forget(workID, c.dir, gone) // moved: the old location no longer exists
			if from := nasFolder[strings.ToLower(gone)]; renameTo[strings.ToLower(from)] != "" {
				proto.RecordRename(workID, c.dir, from, renameTo[strings.ToLower(from)])
			}
			if d := filepath.Dir(gone); movedFrom[strings.ToLower(d)] == "" {
				movedFrom[strings.ToLower(d)] = d
				movedDirs = append(movedDirs, [2]string{d, nasFolder[strings.ToLower(gone)]})
			}
		}
		if rec != nil {
			proto.Record(workID, c.dir, *rec)
		}
		j.update(func(s *SyncStatus) { s.Done++ })
		if time.Since(saved) > protocolSaveEvery { // in case rawflow is closed midway
			_ = proto.Save()
			saved = time.Now()
		}
	}
}

// protocolSaveEvery: how often the sync writes the log in between.
const protocolSaveEvery = 5 * time.Second

// plan turns the comparison into the list of files – only in checked folders.
// First move (frees space and saves copies), then replace, copy,
// verify duplicates and finally record what's already identical on the NAS.
func plan(c comparison, folders map[string]bool) []syncTask {
	localAt := map[string]FileInfo{}
	for _, f := range c.local.Files {
		localAt[strings.ToLower(f.Path)] = f
	}
	order := map[Action]int{ActionMove: 0, ActionReplace: 1, ActionCopy: 2, ActionDuplicate: 3}
	buckets := make([][]syncTask, 5)
	for _, fd := range c.preview.Folders {
		if !folders[strings.ToLower(fd.Folder)] {
			continue
		}
		for _, ch := range fd.Changes {
			buckets[order[ch.Action]] = append(buckets[order[ch.Action]],
				syncTask{act: ch.Action, local: localAt[strings.ToLower(ch.Path)], from: ch.From})
		}
	}
	// Identical files not yet in the log (or with a different entry): record them
	// so the sync may move them later. Their content is the same locally and on
	// the NAS (size + time); only the local side is hashed.
	nasAt := map[string]FileInfo{}
	for _, n := range c.nas.Files {
		nasAt[strings.ToLower(n.Path)] = n
	}
	for _, f := range c.local.Files {
		k := strings.ToLower(f.Path)
		n, ok := nasAt[k]
		if !ok || !folders[strings.ToLower(f.Folder)] || n.Size != f.Size || !sameTime(n.ModTime, f.ModTime) {
			continue
		}
		if s, ok := c.synced[k]; ok && s.Size == f.Size && sameTime(s.Time, f.ModTime) {
			continue // already recorded like this
		}
		buckets[4] = append(buckets[4], syncTask{local: f})
	}
	var tasks []syncTask
	for _, b := range buckets {
		tasks = append(tasks, b...)
	}
	return tasks
}

// errMoveTarget: something already exists at the destination of a move – nothing touched.
var errMoveTarget = i18n.Error("am Ziel liegt schon eine Datei – nicht verschoben")

// do runs a task and returns the log entry (nil = none) and
// the NAS path that no longer exists (only after a move).
// It verifies moves and "duplicate" via SHA-256 before relying on them;
// if the content doesn't match, it copies instead.
//
// yagni: if the NAS hangs in the middle of a file, copying waits for Windows'
// own SMB timeout – cancelling only takes effect after that.
func (j *SyncJob) do(root *os.Root, workDir string, synced map[string]Synced, t syncTask, onBytes func(int64)) (*Synced, string, error) {
	src := filepath.Join(workDir, t.local.Path)
	rec := func(sum []byte) *Synced {
		return &Synced{Path: t.local.Path, Size: t.local.Size, Time: t.local.ModTime, Hash: hex.EncodeToString(sum)}
	}
	copyTo := func(replace bool) (*Synced, string, error) {
		sum, err := importer.CopyVerified(root, src, t.local.Path, replace, onBytes)
		if err != nil {
			return nil, "", err
		}
		j.update(func(s *SyncStatus) {
			if replace {
				s.Replaced++
			} else {
				s.Copied++
			}
		})
		return rec(sum), "", nil
	}
	// If verification shows the file must be copied after all, its bytes are added to the total.
	copyAfterAll := func() (*Synced, string, error) {
		j.update(func(s *SyncStatus) { s.TotalBytes += t.local.Size })
		return copyTo(false)
	}

	switch t.act {
	case ActionCopy:
		return copyTo(false)
	case ActionReplace:
		return copyTo(true)
	case ActionMove:
		sum, err := importer.HashFile(importer.Local, src, onBytes)
		if err != nil {
			return nil, "", err
		}
		if hex.EncodeToString(sum) != synced[strings.ToLower(t.from)].Hash {
			return copyAfterAll() // locally different from what went to the NAS back then
		}
		if _, err := root.Lstat(t.local.Path); err == nil {
			return nil, "", errMoveTarget
		}
		if err := root.MkdirAll(filepath.Dir(t.local.Path), 0o755); err != nil {
			return nil, "", err
		}
		if err := root.Rename(t.from, t.local.Path); err != nil {
			return nil, "", err
		}
		j.update(func(s *SyncStatus) { s.Moved++ })
		return rec(sum), t.from, nil
	case ActionDuplicate:
		local, err := importer.HashFile(importer.Local, src, onBytes)
		if err != nil {
			return nil, "", err
		}
		nas, err := importer.HashFile(root, t.from, nil)
		if err != nil {
			return nil, "", err
		}
		if !bytes.Equal(local, nas) {
			return copyAfterAll() // same name, size and time, but different content
		}
		j.update(func(s *SyncStatus) { s.Skipped++ })
		return nil, "", nil // lives elsewhere – not our location, nothing to record
	default: // already identical on the NAS: just record
		sum, err := importer.HashFile(importer.Local, src, onBytes)
		if err != nil {
			return nil, "", err
		}
		j.update(func(s *SyncStatus) { s.Skipped++ })
		return rec(sum), "", nil
	}
}
