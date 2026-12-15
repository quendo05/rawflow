package archive

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

// SyncStatus ist der Zustand eines Syncs, den die UI abfragt.
type SyncStatus struct {
	Running    bool   `json:"running"`
	Finished   bool   `json:"finished"`
	Cancelled  bool   `json:"cancelled"`
	Comparing  bool   `json:"comparing"` // liest noch beide Seiten
	Total      int    `json:"total"`     // Dateien, die der Sync anfasst
	Done       int    `json:"done"`
	Bytes      int64  `json:"bytes"` // lokal gelesen (kopieren, prüfen)
	TotalBytes int64  `json:"totalBytes"`
	Current    string `json:"current"`
	Copied     int    `json:"copied"`
	Replaced   int    `json:"replaced"`
	Moved      int    `json:"moved"`
	Skipped    int    `json:"skipped"` // doppelt, schon gleich auf dem NAS
	// Löschen (StartDelete) nutzt denselben Job:
	Deleting       bool     `json:"deleting,omitempty"`
	Deleted        int      `json:"deleted"`
	Kept           int      `json:"kept"`           // nicht gelöscht, weil sich seit dem Abgleich etwas geändert hat
	FoldersRemoved int      `json:"foldersRemoved"` // leere Ordner weggeräumt
	LocalRemoved   int      `json:"localRemoved"`   // davon auch lokal (Fotoordner, die lokal schon leer waren)
	Seconds        float64  `json:"seconds"`        // Laufzeit bisher, nach dem Ende die Dauer
	Errors         []string `json:"errors,omitempty"`
}

// SyncJob ist ein laufender oder fertiger Sync.
type SyncJob struct {
	mu     sync.Mutex
	st     SyncStatus
	cancel context.CancelFunc
	start  time.Time // für SyncStatus.Seconds
	end    time.Time // null, solange der Sync läuft
}

// Status liefert eine Kopie des Zustands.
func (j *SyncJob) Status() SyncStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.st
	st.Errors = append([]string(nil), j.st.Errors...)
	st.Seconds = importer.Elapsed(j.start, j.end)
	return st
}

// Cancel bricht nach der aktuellen Datei ab.
func (j *SyncJob) Cancel() { j.cancel() }

func (j *SyncJob) update(f func(*SyncStatus)) {
	j.mu.Lock()
	f(&j.st)
	j.mu.Unlock()
}

func (j *SyncJob) fail(format string, args ...any) {
	j.update(func(s *SyncStatus) { s.Errors = append(s.Errors, fmt.Sprintf(format, args...)) })
}

// StartSync startet den Sync in einer eigenen Goroutine. folders sind die
// angehakten Fotoordner (Schlüssel klein geschrieben, wie in der Vorschau);
// alles andere bleibt, wie es ist. Gelöscht wird auf dem NAS nichts.
func StartSync(cfg config.Config, proto *Protocol, folders map[string]bool) *SyncJob {
	ctx, cancel := context.WithCancel(context.Background())
	j := &SyncJob{cancel: cancel, start: time.Now(), st: SyncStatus{Running: true, Comparing: true}}
	go func() {
		defer cancel()
		defer j.update(func(s *SyncStatus) {
			s.Running, s.Finished, s.Comparing, s.Current = false, true, false, ""
			j.end = time.Now() // update hält j.mu
		})
		j.run(ctx, cfg, proto, folders)
		if ctx.Err() != nil {
			j.update(func(s *SyncStatus) { s.Cancelled = true })
		}
	}()
	return j
}

// syncTask ist eine Datei, die der Sync anfasst.
type syncTask struct {
	act   Action // ActionCopy, ActionReplace, ActionMove, ActionDuplicate oder "" (nur eintragen)
	local FileInfo
	from  string // verschieben/doppelt: NAS-Pfad
}

func (j *SyncJob) run(ctx context.Context, cfg config.Config, proto *Protocol, folders map[string]bool) {
	// Frisch vergleichen – seit der Vorschau kann sich lokal oder auf dem NAS etwas geändert haben.
	c, err := compare(ctx, cfg, proto, nil)
	if err != nil {
		j.fail("%v", err)
		return
	}
	// Schreibtest direkt davor: lieber gleich sagen, dass es nicht geht, als mittendrin.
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
	// Mit welchem Arbeitsordner gesynct wurde: Löschen schlägt nur vor, solange es derselbe ist.
	proto.SetWorkPath(workID, c.dir, filepath.Clean(cfg.WorkDir))

	// Ordner, aus denen verschoben wurde, am Ende wegräumen, wenn sie leer sind
	// (Ordner umbenannt) – auch nach Abbruch. Nie über den Fotoordner hinaus.
	nasFolder := map[string]string{}
	for _, n := range c.nas.Files {
		nasFolder[strings.ToLower(n.Path)] = n.Folder
	}
	renameTo := map[string]string{} // umbenannter NAS-Fotoordner (klein) → neuer Name
	for _, r := range c.preview.Renamed {
		renameTo[strings.ToLower(r.From)] = r.To
	}
	movedFrom := map[string]string{} // Ordner (klein) → [Ordner, Fotoordner]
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

	// Halbe Kopien eines abgebrochenen Laufs weg – aber nur von Dateien, die der
	// Sync gebracht hat oder jetzt bringt. Eine fremde .part fasst er nicht an.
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
			proto.Forget(workID, c.dir, gone) // verschoben: die alte Stelle gibt es nicht mehr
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
		if time.Since(saved) > protocolSaveEvery { // falls rawflow mittendrin beendet wird
			_ = proto.Save()
			saved = time.Now()
		}
	}
}

// protocolSaveEvery: So oft schreibt der Sync das Protokoll zwischendurch.
const protocolSaveEvery = 5 * time.Second

// plan macht aus dem Abgleich die Liste der Dateien – nur in angehakten Ordnern.
// Erst verschieben (macht Platz und spart Kopien), dann ersetzen, kopieren,
// Doppelte prüfen und zuletzt eintragen, was schon gleich auf dem NAS liegt.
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
	// Gleiche Dateien, die noch nicht (oder anders) im Protokoll stehen: eintragen,
	// damit der Sync sie später verschieben darf. Ihr Inhalt liegt lokal und auf
	// dem NAS gleich (Größe + Zeit); gehasht wird nur die lokale Seite.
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
			continue // steht schon so drin
		}
		buckets[4] = append(buckets[4], syncTask{local: f})
	}
	var tasks []syncTask
	for _, b := range buckets {
		tasks = append(tasks, b...)
	}
	return tasks
}

// errMoveTarget: Am Ziel einer Verschiebung liegt schon etwas – nichts angefasst.
var errMoveTarget = errors.New("am Ziel liegt schon eine Datei – nicht verschoben")

// do führt eine Aufgabe aus und liefert den Protokolleintrag (nil = keiner) und
// den NAS-Pfad, der nicht mehr existiert (nur nach einer Verschiebung).
// Verschieben und "doppelt" prüft es per SHA-256, bevor es sich darauf verlässt;
// passt der Inhalt nicht, wird stattdessen kopiert.
//
// yagni: Hängt das NAS mitten in einer Datei, wartet das Kopieren auf Windows'
// eigene SMB-Zeitgrenze – Abbrechen greift erst danach.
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
	// Muss nach dem Prüfen doch kopiert werden, kommen die Bytes zum Gesamtumfang dazu.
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
			return copyAfterAll() // lokal anders als das, was damals aufs NAS kam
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
			return copyAfterAll() // gleicher Name, Größe und Zeit, aber anderer Inhalt
		}
		j.update(func(s *SyncStatus) { s.Skipped++ })
		return nil, "", nil // liegt woanders – nicht unsere Stelle, nichts einzutragen
	default: // liegt schon gleich auf dem NAS: nur eintragen
		sum, err := importer.HashFile(importer.Local, src, onBytes)
		if err != nil {
			return nil, "", err
		}
		j.update(func(s *SyncStatus) { s.Skipped++ })
		return rec(sum), "", nil
	}
}
