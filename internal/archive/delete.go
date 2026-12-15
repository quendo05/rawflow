package archive

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

// isJunk: Krümel, die Windows oder macOS von selbst in Ordner legen. Sie halten
// einen sonst leeren Ordner nicht auf – alles andere schon.
func isJunk(name string) bool {
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", ".ds_store":
		return true
	}
	return strings.HasPrefix(name, "._") // macOS-Begleitdateien
}

// emptyish sagt, ob in dir (fs-Pfad mit /) nichts liegt außer leeren
// Unterordnern und Krümeln (isJunk). Verknüpfungen und alles Unbekannte zählen
// als Inhalt.
func emptyish(fsys fs.FS, dir string) (bool, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		switch {
		case e.Type().IsDir():
			if ok, err := emptyish(fsys, dir+"/"+e.Name()); !ok || err != nil {
				return false, err
			}
		case e.Type().IsRegular() && isJunk(e.Name()):
		default:
			return false, nil
		}
	}
	return true, nil
}

// errNotEmpty: Beim Aufräumen lag doch etwas im Ordner.
var errNotEmpty = errors.New("nicht leer")

// pruneDir entfernt dir samt leeren Unterordnern und Krümeln – aber nur, wenn
// darin sonst nichts liegt (emptyish). Liefert true, wenn dir danach weg ist.
// Es löscht nie eine Datei außer Krümeln; Remove auf einen Ordner, in den
// inzwischen doch etwas gekommen ist, schlägt fehl und lässt ihn stehen.
func pruneDir(root *os.Root, dir string) (bool, error) {
	info, err := root.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil || !info.IsDir() {
		return false, err // keine Verknüpfung, keine Datei
	}
	if ok, err := emptyish(root.FS(), filepath.ToSlash(dir)); !ok || err != nil {
		return false, err
	}
	return true, removeEmpty(root, dir)
}

// removeEmpty räumt einen von emptyish geprüften Ordner von unten nach oben weg.
func removeEmpty(root *os.Root, dir string) error {
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.Type().IsDir():
			err = removeEmpty(root, p)
		case e.Type().IsRegular() && isJunk(e.Name()):
			err = root.Remove(p)
		default:
			err = errNotEmpty // seit emptyish dazugekommen
		}
		if err != nil {
			return err
		}
	}
	return root.Remove(dir)
}

// pruneUp räumt von dir aus nach oben leere Ordner weg, höchstens bis zum
// Fotoordner stop (inklusive) – Jahres- und Kameraordner bleiben immer.
// Liefert, wie viele Ordner weg sind. dir muss in stop liegen.
func pruneUp(root *os.Root, dir, stop string) (int, error) {
	rel, err := filepath.Rel(stop, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return 0, fmt.Errorf("%s liegt nicht in %s", dir, stop)
	}
	n := 0
	for dir != "." && dir != "" {
		_, err := root.Lstat(dir)
		existed := err == nil // schon weg (von einer Datei davor weggeräumt): nicht nochmal zählen
		gone, err := pruneDir(root, dir)
		if err != nil || !gone {
			return n, err
		}
		if existed {
			n++
		}
		if strings.EqualFold(dir, stop) {
			break
		}
		dir = filepath.Dir(dir)
	}
	return n, nil
}

// StartDelete löscht auf dem NAS die angehakten Lösch-Vorschläge (files, NAS-
// Pfade) und leeren Ordner (folders). Es rechnet den Abgleich selbst neu und
// nimmt nur, was JETZT noch Vorschlag ist – Pfade aus der Anfrage gehen nie
// direkt an das Dateisystem. Fortschritt, Abbrechen und "es läuft schon etwas"
// wie beim Sync (gleicher Job-Typ).
func StartDelete(cfg config.Config, proto *Protocol, files, folders []string) *SyncJob {
	ctx, cancel := context.WithCancel(context.Background())
	j := &SyncJob{cancel: cancel, start: time.Now(), st: SyncStatus{Running: true, Comparing: true, Deleting: true}}
	go func() {
		defer cancel()
		defer j.update(func(s *SyncStatus) {
			s.Running, s.Finished, s.Comparing, s.Current = false, true, false, ""
			j.end = time.Now() // update hält j.mu
		})
		j.runDelete(ctx, cfg, proto, files, folders)
		if ctx.Err() != nil {
			j.update(func(s *SyncStatus) { s.Cancelled = true })
		}
	}()
	return j
}

func (j *SyncJob) runDelete(ctx context.Context, cfg config.Config, proto *Protocol, files, folders []string) {
	c, err := compare(ctx, cfg, proto, nil)
	if err != nil {
		j.fail("%v", err)
		return
	}
	if c.preview.DeleteBlocked != "" && len(files) > 0 {
		j.fail("%s", c.preview.DeleteBlocked)
		return
	}
	if _, err := Check(ctx, cfg); err != nil {
		j.fail("%v", err)
		return
	}
	workID := importer.ReadFolderID(cfg.WorkDir)
	want := map[string]bool{}
	for _, p := range files {
		want[strings.ToLower(filepath.Clean(p))] = true
	}
	var tasks []DeleteFile
	for _, d := range c.preview.Delete {
		if want[strings.ToLower(d.Path)] {
			tasks = append(tasks, d)
		}
	}
	wantDir := map[string]bool{}
	for _, f := range folders {
		wantDir[strings.ToLower(filepath.Clean(f))] = true
	}
	var empties []string
	for _, f := range c.preview.EmptyFolders {
		if wantDir[strings.ToLower(f)] {
			empties = append(empties, f)
		}
	}
	if workID == "" && len(tasks) > 0 {
		j.fail("Der Arbeitsordner hat keine Kennung – gelöscht wird nichts")
		return
	}
	j.update(func(s *SyncStatus) { s.Comparing, s.Total = false, len(tasks)+len(empties) })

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

	// Leere Ordner nach den Dateien wegräumen – auch nach Abbruch.
	type up struct{ dir, stop string }
	var prune []up
	pruned := map[string]bool{}       // jeden Ordner nur einmal
	emptyLocal := map[string]string{} // lokaler Fotoordner (klein), der lokal schon ganz leer ist → Name
	// Zu einem lokalen Fotoordner können mehrere NAS-Ordner gehören (der
	// gleichnamige und, nach Umbenennungen, alte Namen). Lokal weg darf er erst,
	// wenn sie alle weg sind – sonst fehlt der Anker für die übrigen NAS-Fotos.
	nasOf := map[string][]string{}
	for _, d := range c.preview.Delete {
		k := strings.ToLower(d.Folder)
		if nasOf[k] == nil {
			nasOf[k] = []string{d.Folder}
		}
		nasOf[k] = append(nasOf[k], d.NASFolder)
	}
	defer func() {
		gone := map[string]bool{} // gezählt werden ganze Fotoordner, nicht RAW\ & Co.
		for _, p := range prune {
			if _, err := pruneUp(root, p.dir, p.stop); err != nil {
				j.fail("%s aufräumen: %v", p.dir, err)
			}
			if nasGone(root, p.stop) && !gone[strings.ToLower(p.stop)] {
				gone[strings.ToLower(p.stop)] = true
				j.update(func(s *SyncStatus) { s.FoldersRemoved++ })
			}
		}
		for k, local := range emptyLocal {
			if !slices.ContainsFunc(nasOf[k], func(n string) bool { return !nasGone(root, n) }) {
				j.tidyLocal(cfg.WorkDir, local)
			}
		}
	}()

	for _, d := range tasks {
		if ctx.Err() != nil {
			return
		}
		j.update(func(s *SyncStatus) { s.Current = d.Path })
		switch err := deleteOne(root, cfg.WorkDir, c.synced[strings.ToLower(d.Path)], d); {
		case errors.Is(err, errChanged):
			j.update(func(s *SyncStatus) { s.Kept++ })
		case err != nil:
			j.fail("%s: %v", d.Path, err)
		default:
			proto.Forget(workID, c.dir, d.Path)
			if dir := filepath.Dir(d.Path); !pruned[strings.ToLower(dir)] {
				pruned[strings.ToLower(dir)] = true
				prune = append(prune, up{dir, d.NASFolder})
			}
			if d.FolderEmpty {
				emptyLocal[strings.ToLower(d.Folder)] = d.Folder
			}
			j.update(func(s *SyncStatus) { s.Deleted++ })
		}
		j.update(func(s *SyncStatus) { s.Done++ })
	}
	for _, f := range empties {
		if ctx.Err() != nil {
			return
		}
		j.update(func(s *SyncStatus) { s.Current = f })
		gone, err := pruneDir(root, f)
		switch {
		case err != nil:
			j.fail("%s: %v", f, err)
		case !gone:
			j.fail("%s: nicht leer – bleibt", f)
		default:
			j.update(func(s *SyncStatus) { s.FoldersRemoved++ })
		}
		j.update(func(s *SyncStatus) { s.Done++ })
	}
}

// tidyLocal entfernt einen lokal schon leeren Fotoordner, nachdem er auch auf
// dem NAS weg ist – wie dort nur, wenn darin nichts außer leeren Ordnern und
// Krümeln liegt (pruneDir). Liegt inzwischen wieder etwas darin, bleibt er.
func (j *SyncJob) tidyLocal(workDir, folder string) {
	root, err := os.OpenRoot(workDir)
	if err != nil {
		j.fail("Arbeitsordner öffnen: %v", err)
		return
	}
	defer root.Close()
	if _, err := root.Lstat(folder); err != nil {
		return // schon weg
	}
	gone, err := pruneDir(root, folder)
	if err != nil {
		j.fail("%s lokal aufräumen: %v", folder, err)
		return
	}
	if gone {
		j.update(func(s *SyncStatus) { s.LocalRemoved++ })
	}
}

// nasGone: Der Ordner ist auf dem NAS weg – sein Elternordner (Jahresordner,
// den das Aufräumen nie entfernt) aber noch da. Fällt die Freigabe mitten im
// Löschen weg, meldet Windows sonst für alles "gibt es nicht".
func nasGone(root *os.Root, dir string) bool {
	if _, err := root.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	_, err := root.Lstat(filepath.Dir(dir))
	return err == nil
}

// errChanged: Seit dem Abgleich hat sich etwas geändert – nicht gelöscht.
var errChanged = errors.New("hat sich geändert")

// deleteOne löscht eine NAS-Datei – nach zwei letzten Prüfungen direkt davor:
// Lokal darf es sie an ihrer Stelle (und im umbenannten Ordner) nicht geben,
// gefragt wird das lokale Dateisystem selbst (es kennt seine Groß/Klein-Regeln
// und Verknüpfungen, die der Abgleich überspringt). Und auf dem NAS muss sie
// noch so liegen, wie der Sync sie gebracht hat.
func deleteOne(root *os.Root, workDir string, s Synced, d DeleteFile) error {
	mapped := d.Path // wo sie lokal läge – nach einem Umbenennen im neuen Ordner
	if sub, err := filepath.Rel(d.NASFolder, d.Path); err == nil {
		mapped = filepath.Join(d.Folder, sub)
	}
	// Ihr Fotoordner muss lokal noch da sein: Fehlt er, weil die Platte mitten
	// im Löschen abgesteckt wurde, meldet Windows für die Datei ebenfalls "gibt
	// es nicht".
	if info, err := os.Stat(filepath.Join(workDir, d.Folder)); err != nil || !info.IsDir() {
		return errChanged
	}
	// Darunter darf ihr Unterordner fehlen (lokal ausgeräumt) – ist er aber da,
	// muss er ein echter Ordner sein. Eine Verknüpfung auf eine abgesteckte
	// Platte meldet für die Datei sonst ebenfalls "gibt es nicht".
	if rel, err := filepath.Rel(d.Folder, filepath.Dir(mapped)); err == nil && rel != "." {
		dir := filepath.Join(workDir, d.Folder)
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			dir = filepath.Join(dir, part)
			info, err := os.Lstat(dir)
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			if err != nil || info.Mode().Type() != fs.ModeDir {
				return errChanged
			}
		}
	}
	for _, p := range []string{d.Path, mapped} {
		if _, err := os.Lstat(filepath.Join(workDir, p)); !errors.Is(err, fs.ErrNotExist) {
			return errChanged // lokal (wieder) da – oder nicht sicher, dass sie fehlt
		}
	}
	info, err := root.Lstat(d.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errChanged
		}
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != s.Size || !sameTime(info.ModTime(), s.Time) {
		return errChanged
	}
	return root.Remove(d.Path)
}
