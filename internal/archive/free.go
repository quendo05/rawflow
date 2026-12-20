package archive

import (
	"context"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
)

// "Lokal Platz schaffen" (free up local space): delete photo folders locally that are
// completely on the NAS. Afterwards the photos exist only on the NAS – that's why the job,
// right before, checks every file on both sides via SHA-256 against the log and
// deletes permanently (the Windows recycle bin has a size limit; a large event
// often doesn't fit).

// checkFree checks for every freeable folder whether there's still something inside
// locally that the comparison doesn't see (hidden folders like #Auswahl,
// links) – that wouldn't be on the NAS. Then it stays in the list, but
// blocked. Reads only locally; sync and delete don't need this.
// Without a saved log, no folder is offered for freeing: the "freed" mark would
// otherwise be lost at the next start (see Synced.Freed).
func (c *comparison) checkFree(workDir string, proto *Protocol) {
	if len(c.preview.Free) > 0 && !proto.Persistent() {
		c.preview.Free = nil
		c.preview.FreeBlocked = i18n.T("Das Sync-Protokoll ließ sich beim Start nicht lesen – lokal löscht rawflow erst nach einem Neustart wieder etwas.")
		return
	}
	for i, ff := range c.preview.Free {
		c.preview.Free[i].Blocked = extraContent(workDir, ff.Folder, c.filesIn(ff.Folder))
	}
}

// filesIn: the local files of a photo folder (path lowercase → file).
func (c *comparison) filesIn(folder string) map[string]FileInfo {
	m := map[string]FileInfo{}
	for _, f := range c.local.Files {
		if strings.EqualFold(f.Folder, folder) {
			m[strings.ToLower(f.Path)] = f
		}
	}
	return m
}

// extraContent says what is in the local photo folder folder but not in
// known (path relative to the working folder, lowercase) and isn't a junk file (isJunk).
// "" = nothing. Links and junctions always count: rawflow doesn't know
// what lies behind them.
func extraContent(workDir, folder string, known map[string]FileInfo) string {
	top := filepath.Join(workDir, folder)
	var found string
	err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(top, path)
		_, isKnown := known[strings.ToLower(filepath.Join(folder, rel))]
		switch {
		case d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			found = i18n.Sprintf("%s ist eine Verknüpfung", rel)
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			found = i18n.Sprintf("%s ist keine normale Datei", rel)
		case isKnown || isJunk(d.Name()):
			return nil
		default:
			found = i18n.Sprintf("%s liegt nicht auf dem NAS", rel)
		}
		return fs.SkipAll
	})
	if err != nil && found == "" {
		return i18n.Sprintf("lässt sich nicht ganz lesen: %v", err)
	}
	return found
}

// StartFree deletes the photo folders folders (as in Preview.Free) locally –
// permanently – after every file in them has been verified (see runFree).
func StartFree(cfg config.Config, proto *Protocol, folders []string) *SyncJob {
	return startJob(SyncStatus{Freeing: true}, func(ctx context.Context, j *SyncJob) {
		j.runFree(ctx, cfg, proto, folders)
	})
}

// runFree: only folders that a fresh comparison sees as freeable and not
// blocked – paths never come from the request. Per folder:
//  1. Every file locally and on the NAS: same size and modification time as in the log,
//     not the same file (a NAS path pointing to the working folder), and both
//     contents equal to the log hash via SHA-256.
//  2. Once more right before: no new or changed file (Lightroom may
//     write during the check), nothing hidden, no link.
//  3. Mark as freed in the log and save – only then delete. This way
//     the protection holds even if deleting fails midway.
//
// If something fails, the folder stays, and it continues with the next one.
func (j *SyncJob) runFree(ctx context.Context, cfg config.Config, proto *Protocol, folders []string) {
	c, err := compare(ctx, cfg, proto, nil)
	if err != nil {
		j.fail("%v", err)
		return
	}
	if c.preview.DeleteBlocked != "" {
		j.fail("%s", c.preview.DeleteBlocked)
		return
	}
	work := filepath.Clean(cfg.WorkDir)
	c.checkFree(work, proto)
	if c.preview.FreeBlocked != "" {
		j.fail("%s", c.preview.FreeBlocked)
		return
	}
	free := map[string]FreeFolder{}
	for _, ff := range c.preview.Free {
		if ff.Blocked == "" {
			free[strings.ToLower(ff.Folder)] = ff
		}
	}
	var tasks []FreeFolder
	var total int64
	seen := map[string]bool{}
	for _, f := range folders {
		k := strings.ToLower(filepath.Clean(f))
		if seen[k] {
			continue
		}
		seen[k] = true
		ff, ok := free[k]
		if !ok {
			j.fail("%s: liegt nicht mehr komplett auf dem NAS – bleibt", f)
			j.update(func(s *SyncStatus) { s.Kept++ })
			continue
		}
		tasks = append(tasks, ff)
		total += 2 * ff.Bytes // both sides are read
	}
	workID := importer.ReadFolderID(work)
	if workID == "" {
		j.fail("Der Arbeitsordner hat keine Kennung – gelöscht wird nichts")
		return
	}
	j.update(func(s *SyncStatus) { s.Comparing, s.Total, s.TotalBytes = false, len(tasks), total })
	nas, err := os.OpenRoot(c.dir)
	if err != nil {
		j.fail("NAS-Ordner öffnen: %v", err)
		return
	}
	defer nas.Close()
	local, err := os.OpenRoot(work)
	if err != nil {
		j.fail("Arbeitsordner öffnen: %v", err)
		return
	}
	defer local.Close()
	defer func() {
		if err := proto.Save(); err != nil {
			j.fail("Sync-Protokoll speichern: %v", err)
		}
	}()
	countBytes := func(n int64) { j.update(func(s *SyncStatus) { s.Bytes += n }) }
	for _, ff := range tasks {
		if ctx.Err() != nil {
			return
		}
		files := c.filesIn(ff.Folder)
		keep := func(err error) {
			j.fail("%s: %v – bleibt", ff.Folder, err)
			j.update(func(s *SyncStatus) { s.Kept++; s.Done++ })
		}
		if err := j.verifyFree(ctx, nas, local, c, work, files, countBytes); err != nil {
			if ctx.Err() != nil {
				return // cancelled: not an error, the folder simply stays
			}
			keep(err)
			continue
		}
		// From here on, cancelling is too late: the folder has been verified.
		paths := make([]string, 0, len(files))
		for _, f := range files {
			paths = append(paths, f.Path)
		}
		// First mark and save, then at the very end check once more and delete.
		// If any of that goes wrong, the mark is reverted – a folder that still
		// exists locally should behave normally.
		proto.SetFreed(workID, c.dir, true, paths...)
		err := proto.Save()
		if err == nil {
			err = recheck(local, work, ff.Folder, files, c.synced)
		}
		if err != nil {
			proto.SetFreed(workID, c.dir, false, paths...)
			_ = proto.Save()
			keep(err)
			continue
		}
		j.update(func(s *SyncStatus) { s.Current = ff.Folder })
		if err := local.RemoveAll(ff.Folder); err != nil {
			j.fail("%s: nur teilweise gelöscht: %v", ff.Folder, err)
			j.update(func(s *SyncStatus) { s.Done++ })
			continue
		}
		j.update(func(s *SyncStatus) { s.Freed++; s.FreedBytes += ff.Bytes; s.Done++ })
	}
}

// verifyFree verifies the files of a folder (step 1 of runFree).
func (j *SyncJob) verifyFree(ctx context.Context, nas, local *os.Root, c comparison, work string, files map[string]FileInfo, onBytes func(int64)) error {
	for k, f := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		j.update(func(s *SyncStatus) { s.Current = f.Path })
		s, ok := c.synced[k]
		if !ok {
			return i18n.Errorf("%s steht nicht im Sync-Protokoll", f.Path)
		}
		li, err := local.Lstat(f.Path)
		if err != nil {
			return err
		}
		if err := sameAs(li, s); err != nil {
			return fmt.Errorf("%s lokal: %w", f.Path, err)
		}
		ni, err := nas.Lstat(f.Path)
		if err != nil {
			return i18n.Errorf("%s auf dem NAS: %w", f.Path, err)
		}
		if err := sameAs(ni, s); err != nil {
			return i18n.Errorf("%s auf dem NAS: %w", f.Path, err)
		}
		// If the NAS path actually points to the working folder (a share on this
		// PC), the "copy" would be the same file – and after deleting everything would be gone.
		// os.Stat instead of the roots: os.SameFile needs info from os.Stat.
		lp, _ := os.Stat(filepath.Join(work, f.Path))
		np, _ := os.Stat(filepath.Join(c.dir, f.Path))
		if lp == nil || np == nil || os.SameFile(lp, np) {
			return i18n.Errorf("%s: NAS-Ordner und Arbeitsordner sind dieselbe Platte – gelöscht wird nichts", f.Path)
		}
		for _, side := range []struct {
			name string
			d    *os.Root
		}{{i18n.T("auf dem NAS"), nas}, {i18n.T("lokal"), local}} {
			sum, err := importer.HashFile(side.d, f.Path, onBytes)
			if err != nil {
				return i18n.Errorf("%s %s lesen: %w", f.Path, side.name, err)
			}
			if hex.EncodeToString(sum) != s.Hash {
				return i18n.Errorf("%s %s: Inhalt anders als beim Sync", f.Path, side.name)
			}
		}
	}
	return nil
}

// recheck: right before deleting, nothing new and nothing changed (step 2).
func recheck(local *os.Root, work, folder string, files map[string]FileInfo, synced map[string]Synced) error {
	if extra := extraContent(work, folder, files); extra != "" {
		return fmt.Errorf("%s", extra)
	}
	for k, f := range files {
		li, err := local.Lstat(f.Path)
		if err != nil {
			return err
		}
		if err := sameAs(li, synced[k]); err != nil {
			return i18n.Errorf("%s hat sich gerade geändert", f.Path)
		}
	}
	return nil
}

// sameAs: fi is a regular file with the same size and modification time as in the log.
func sameAs(fi os.FileInfo, s Synced) error {
	switch {
	case !fi.Mode().IsRegular():
		return i18n.Errorf("keine normale Datei")
	case fi.Size() != s.Size || !sameTime(fi.ModTime(), s.Time):
		return i18n.Errorf("seit dem Sync verändert")
	}
	return nil
}

// startJob starts run in its own goroutine; st is the initial state
// (startJob sets Running and Comparing itself). Cancel via Cancel.
func startJob(st SyncStatus, run func(context.Context, *SyncJob)) *SyncJob {
	ctx, cancel := context.WithCancel(context.Background())
	st.Running, st.Comparing = true, true
	j := &SyncJob{cancel: cancel, start: time.Now(), st: st}
	go func() {
		defer cancel()
		defer j.update(func(s *SyncStatus) {
			s.Running, s.Finished, s.Comparing, s.Current = false, true, false, ""
			j.end = time.Now() // update holds j.mu
		})
		run(ctx, j)
		if ctx.Err() != nil {
			j.update(func(s *SyncStatus) { s.Cancelled = true })
		}
	}()
	return j
}
