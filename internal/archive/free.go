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

// "Lokal Platz schaffen": Fotoordner, die komplett auf dem NAS liegen, lokal
// löschen. Danach liegen die Fotos nur noch auf dem NAS – darum prüft der Job
// direkt davor jede Datei auf beiden Seiten per SHA-256 gegen das Protokoll und
// löscht endgültig (der Windows-Papierkorb hat ein Größenlimit; ein großes Event
// passt oft nicht hinein).

// checkFree prüft für jeden freigebbaren Ordner, ob lokal noch etwas darin
// liegt, das der Abgleich nicht sieht (versteckte Ordner wie #Auswahl,
// Verknüpfungen) – das läge nicht auf dem NAS. Dann bleibt er in der Liste, aber
// gesperrt. Liest nur lokal; Sync und Löschen brauchen das nicht.
// Ohne gespeichertes Protokoll gibt es nichts: Die Markierung "freigegeben"
// ginge sonst beim nächsten Start verloren (siehe Synced.Freed).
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

// filesIn: die lokalen Dateien eines Fotoordners (Pfad klein → Datei).
func (c *comparison) filesIn(folder string) map[string]FileInfo {
	m := map[string]FileInfo{}
	for _, f := range c.local.Files {
		if strings.EqualFold(f.Folder, folder) {
			m[strings.ToLower(f.Path)] = f
		}
	}
	return m
}

// extraContent sagt, was im lokalen Fotoordner folder liegt, aber nicht in
// known (Pfad relativ zum Arbeitsordner, klein) und kein Krümel (isJunk) ist.
// "" = nichts. Verknüpfungen und Junctions zählen immer: Was dahinter liegt,
// weiß rawflow nicht.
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

// StartFree löscht die Fotoordner folders (wie in Preview.Free) lokal –
// endgültig –, nachdem jede Datei darin geprüft ist (siehe runFree).
func StartFree(cfg config.Config, proto *Protocol, folders []string) *SyncJob {
	return startJob(SyncStatus{Freeing: true}, func(ctx context.Context, j *SyncJob) {
		j.runFree(ctx, cfg, proto, folders)
	})
}

// runFree: Nur Ordner, die ein frischer Abgleich als freigebbar und nicht
// gesperrt sieht – Pfade kommen nie aus der Anfrage. Pro Ordner:
//  1. Jede Datei lokal und auf dem NAS: gleich groß und alt wie im Protokoll,
//     nicht dieselbe Datei (NAS-Pfad, der auf den Arbeitsordner zeigt), und beide
//     Inhalte per SHA-256 gleich dem Protokoll-Hash.
//  2. Direkt davor nochmal: keine neue oder veränderte Datei (Lightroom kann
//     während des Prüfens schreiben), nichts Verstecktes, keine Verknüpfung.
//  3. Im Protokoll als freigegeben merken und speichern – erst dann löschen. So
//     bleibt der Schutz auch, wenn das Löschen mittendrin scheitert.
//
// Scheitert etwas, bleibt der Ordner, und es geht mit dem nächsten weiter.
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
		total += 2 * ff.Bytes // beide Seiten werden gelesen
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
				return // abgebrochen: kein Fehler, der Ordner bleibt einfach
			}
			keep(err)
			continue
		}
		// Ab hier ist ein Abbruch zu spät: Der Ordner ist geprüft.
		paths := make([]string, 0, len(files))
		for _, f := range files {
			paths = append(paths, f.Path)
		}
		// Erst merken und speichern, dann ganz zuletzt nochmal prüfen und löschen.
		// Geht etwas davon schief, wird die Markierung zurückgenommen – ein lokal
		// noch vorhandener Ordner soll sich normal verhalten.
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

// verifyFree prüft die Dateien eines Ordners (Schritt 1 von runFree).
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
		// Zeigt der NAS-Pfad in Wahrheit auf den Arbeitsordner (Freigabe auf diesem
		// PC), wäre die "Kopie" dieselbe Datei – und nach dem Löschen alles weg.
		// os.Stat statt der Roots: os.SameFile braucht Infos von os.Stat.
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

// recheck: direkt vor dem Löschen nichts Neues und nichts verändert (Schritt 2).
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

// sameAs: fi ist eine normale Datei, so groß und so alt wie im Protokoll.
func sameAs(fi os.FileInfo, s Synced) error {
	switch {
	case !fi.Mode().IsRegular():
		return i18n.Errorf("keine normale Datei")
	case fi.Size() != s.Size || !sameTime(fi.ModTime(), s.Time):
		return i18n.Errorf("seit dem Sync verändert")
	}
	return nil
}

// startJob startet run in einer eigenen Goroutine; st ist der Anfangszustand
// (Running und Comparing setzt startJob selbst). Abbrechen über Cancel.
func startJob(st SyncStatus, run func(context.Context, *SyncJob)) *SyncJob {
	ctx, cancel := context.WithCancel(context.Background())
	st.Running, st.Comparing = true, true
	j := &SyncJob{cancel: cancel, start: time.Now(), st: st}
	go func() {
		defer cancel()
		defer j.update(func(s *SyncStatus) {
			s.Running, s.Finished, s.Comparing, s.Current = false, true, false, ""
			j.end = time.Now() // update hält j.mu
		})
		run(ctx, j)
		if ctx.Err() != nil {
			j.update(func(s *SyncStatus) { s.Cancelled = true })
		}
	}()
	return j
}
