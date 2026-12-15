package archive

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

func runFree(t *testing.T, cfg config.Config, proto *Protocol, folders ...string) SyncStatus {
	t.Helper()
	j := StartFree(cfg, proto, folders)
	for j.Status().Running {
		time.Sleep(10 * time.Millisecond)
	}
	return j.Status()
}

// link legt dir als Verknüpfung auf target an (ohne Admin-Rechte als Junction).
func link(t *testing.T, target, dir string) {
	t.Helper()
	if err := os.Symlink(target, dir); err != nil {
		if runtime.GOOS != "windows" || exec.Command("cmd", "/c", "mklink", "/J", dir, target).Run() != nil {
			t.Skipf("Verknüpfung anlegen geht hier nicht: %v", err)
		}
	}
}

func preview(t *testing.T, cfg config.Config, proto *Protocol) Preview {
	t.Helper()
	p, err := SyncPreview(context.Background(), cfg, proto, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFree(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	herbst := filepath.Join("Fuji", "2023", "2023-10-03 Herbst")
	hidden := filepath.Join("Fuji", "2024", "2024-08-01 Versteckt")
	raw := func(folder, name string) string { return filepath.Join(folder, "RAW", name) }
	put(t, filepath.Join(work, raw(japan, "A.RAF")), "aaa", t0)
	put(t, filepath.Join(work, raw(japan, "B.JPG")), "bb", t0)
	put(t, filepath.Join(work, japan, "RAW", "Thumbs.db"), "x", t0) // Krümel halten nicht auf
	put(t, filepath.Join(work, raw(herbst, "H.RAF")), "hhh", t0)
	put(t, filepath.Join(work, raw(hidden, "V.RAF")), "vvv", t0)
	put(t, filepath.Join(work, hidden, "#Auswahl", "V.JPG"), "nur lokal", t0) // sieht der Abgleich nicht
	if st := runSync(t, cfg, proto, japan, herbst, hidden); len(st.Errors) > 0 || st.Copied != 4 {
		t.Fatalf("Sync: %+v", st)
	}

	p := preview(t, cfg, proto)
	blocked := map[string]string{}
	var order []string
	for _, ff := range p.Free {
		order = append(order, ff.Folder)
		blocked[ff.Folder] = ff.Blocked
	}
	if strings.Join(order, "|") != strings.Join([]string{herbst, japan, hidden}, "|") {
		t.Fatalf("frei: %v", order)
	}
	if blocked[japan] != "" || !strings.Contains(blocked[hidden], "#Auswahl") {
		t.Errorf("gesperrt: %q", blocked)
	}

	// Auf dem NAS verdorben (gleich groß und alt, anderer Inhalt): bleibt lokal.
	put(t, filepath.Join(nas, raw(herbst, "H.RAF")), "XXX", t0)
	st := runFree(t, cfg, proto, herbst, hidden, filepath.Join("..", "..", "Windows"))
	if st.Freed != 0 || st.Kept != 3 || !exists(filepath.Join(work, raw(herbst, "H.RAF"))) || !exists(filepath.Join(work, hidden)) {
		t.Fatalf("hätte nichts löschen dürfen: %+v", st)
	}
	if !strings.Contains(strings.Join(st.Errors, "\n"), "Inhalt anders") {
		t.Errorf("Fehler nennt den Grund nicht: %v", st.Errors)
	}

	st = runFree(t, cfg, proto, japan)
	if st.Freed != 1 || st.FreedBytes != 5 || len(st.Errors) > 0 || exists(filepath.Join(work, japan)) {
		t.Fatalf("Japan: %+v", st)
	}
	if read(t, filepath.Join(nas, raw(japan, "A.RAF"))) != "aaa" {
		t.Error("NAS-Kopie angefasst")
	}
	reloaded, _ := LoadProtocol(proto.path)
	files := reloaded.Files(importer.ReadFolderID(work), nas)
	if !files[strings.ToLower(raw(japan, "A.RAF"))].Freed || files[strings.ToLower(raw(herbst, "H.RAF"))].Freed {
		t.Errorf("Protokoll: %+v", files)
	}

	// Neuer Import ins freigegebene Event: A und B auf dem NAS sind kein Lösch-Vorschlag.
	put(t, filepath.Join(work, raw(japan, "N.RAF")), "neu", t0)
	p = preview(t, cfg, proto)
	if len(p.Delete) > 0 {
		t.Errorf("freigegebene Dateien als Lösch-Vorschlag: %+v", p.Delete)
	}
	for _, ff := range p.Free {
		if ff.Folder == japan {
			t.Error("Japan frei, obwohl N nicht auf dem NAS liegt")
		}
	}

	// Ein Foto genau so zurückgeholt, gesynct und dann lokal wieder gelöscht: Es
	// bleibt freigegeben, der Sync setzt die Markierung nicht zurück.
	put(t, filepath.Join(work, raw(japan, "A.RAF")), "aaa", t0)
	if st := runSync(t, cfg, proto, japan); len(st.Errors) > 0 || st.Copied != 1 {
		t.Fatalf("Sync nach dem Zurückholen: %+v", st)
	}
	if err := os.Remove(filepath.Join(work, raw(japan, "A.RAF"))); err != nil {
		t.Fatal(err)
	}
	if p := preview(t, cfg, proto); len(p.Delete) > 0 {
		t.Errorf("zurückgeholtes und wieder gelöschtes Foto als Lösch-Vorschlag: %+v", p.Delete)
	}

	// Kopierter Arbeitsordner (gleiche Kennung, anderer Pfad): nichts freigeben.
	clone := t.TempDir()
	if err := os.CopyFS(clone, os.DirFS(work)); err != nil {
		t.Fatal(err)
	}
	_ = filepath.WalkDir(clone, func(path string, d fs.DirEntry, err error) error { // CopyFS übernimmt die Zeiten nicht
		if err == nil && !d.IsDir() {
			err = os.Chtimes(path, t0, t0)
		}
		return err
	})
	cloned := cfg
	cloned.WorkDir = clone
	if p := preview(t, cloned, proto); len(p.Free) > 0 || p.DeleteBlocked == "" {
		t.Errorf("Klon: frei %v, gesperrt %q", p.Free, p.DeleteBlocked)
	}
	if st := runFree(t, cloned, proto, herbst); st.Freed != 0 || !exists(filepath.Join(clone, raw(herbst, "H.RAF"))) {
		t.Errorf("Klon: %+v", st)
	}
}

// Ließ sich das Protokoll beim Start nicht lesen, wird nichts gespeichert – dann
// ginge die Markierung "freigegeben" verloren. Also wird nichts freigegeben.
func TestFreeNeedsSavedProtocol(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto := new(Protocol) // wie nach einem Lesefehler: nur im Speicher
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	put(t, filepath.Join(work, japan, "RAW", "A.RAF"), "aaa", t0)
	runSync(t, cfg, proto, japan)
	if p := preview(t, cfg, proto); len(p.Free) > 0 || p.FreeBlocked == "" {
		t.Errorf("frei %v, gesperrt %q", p.Free, p.FreeBlocked)
	}
	if st := runFree(t, cfg, proto, japan); st.Freed != 0 || !exists(filepath.Join(work, japan, "RAW", "A.RAF")) {
		t.Errorf("ohne gespeichertes Protokoll freigegeben: %+v", st)
	}
}

// Alles freigegeben: Der leere Arbeitsordner ist kein Irrtum, der Abgleich geht weiter.
func TestFreeLastFolder(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	put(t, filepath.Join(work, japan, "RAW", "A.RAF"), "aaa", t0)
	runSync(t, cfg, proto, japan)
	if st := runFree(t, cfg, proto, japan); st.Freed != 1 {
		t.Fatalf("Freigeben: %+v", st)
	}
	if p := preview(t, cfg, proto); len(p.Delete) > 0 || len(p.Free) > 0 {
		t.Errorf("nach dem Freigeben: %+v", p)
	}
	// Ein anderer, leerer Arbeitsordner bleibt verdächtig.
	cfg.WorkDir = t.TempDir()
	if _, err := SyncPreview(context.Background(), cfg, proto, nil); err != ErrNoPhotos {
		t.Errorf("anderer leerer Arbeitsordner: %v, erwartet ErrNoPhotos", err)
	}
}

// Ist die NAS-Datei in Wahrheit dieselbe Datei wie die lokale (z. B. der
// NAS-Ordner ist eine Freigabe auf diesem PC; im Test ein Hardlink), wird nichts
// gelöscht – sonst wäre danach alles weg.
func TestFreeSameFile(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	a := filepath.Join(japan, "RAW", "A.RAF")
	put(t, filepath.Join(work, a), "aaa", t0)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(nas, a)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(work, a), filepath.Join(nas, a)); err != nil {
		t.Skipf("Hardlink geht hier nicht: %v", err)
	}
	if st := runSync(t, cfg, proto, japan); len(st.Errors) > 0 || st.Skipped != 1 { // "liegt schon gleich da" – trägt ein
		t.Fatalf("Sync: %+v", st)
	}
	if p := preview(t, cfg, proto); len(p.Free) != 1 {
		t.Fatalf("frei: %+v", p.Free)
	}
	st := runFree(t, cfg, proto, japan)
	if st.Freed != 0 || !exists(filepath.Join(work, japan, "RAW", "A.RAF")) {
		t.Fatalf("dieselbe Datei gelöscht: %+v", st)
	}
	if !strings.Contains(strings.Join(st.Errors, "\n"), "dieselbe Platte") {
		t.Errorf("Fehler: %v", st.Errors)
	}
}

func TestExtraContentAndRecheck(t *testing.T) {
	work := t.TempDir()
	event := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	a := filepath.Join(event, "RAW", "A.RAF")
	put(t, filepath.Join(work, a), "aaa", t0)
	put(t, filepath.Join(work, event, "desktop.ini"), "x", t0)
	known := map[string]FileInfo{strings.ToLower(a): {Path: a, Folder: event, Size: 3, ModTime: t0}}
	synced := map[string]Synced{strings.ToLower(a): {Path: a, Size: 3, Time: t0}}
	if got := extraContent(work, event, known); got != "" {
		t.Errorf("nur Bekanntes und Krümel: %q", got)
	}
	root, _ := os.OpenRoot(work)
	defer root.Close()
	if err := recheck(root, work, event, known, synced); err != nil {
		t.Errorf("unverändert: %v", err)
	}
	put(t, filepath.Join(work, a), "anders", t0.Add(time.Minute)) // Lightroom schreibt gerade
	if err := recheck(root, work, event, known, synced); err == nil {
		t.Error("veränderte Datei nicht bemerkt")
	}
	put(t, filepath.Join(work, a), "aaa", t0)
	put(t, filepath.Join(work, event, "Export", "A.JPG"), "neu", t0)
	if got := extraContent(work, event, known); !strings.Contains(got, filepath.Join("Export", "A.JPG")) {
		t.Errorf("neue Datei: %q", got)
	}
	if err := recheck(root, work, event, known, synced); err == nil {
		t.Error("neue Datei nicht bemerkt")
	}
	if err := os.Remove(filepath.Join(work, event, "Export", "A.JPG")); err != nil {
		t.Fatal(err)
	}
	link(t, t.TempDir(), filepath.Join(work, event, "Mehr"))
	if got := extraContent(work, event, known); !strings.Contains(got, "Verknüpfung") {
		t.Errorf("Verknüpfung: %q", got)
	}
}
