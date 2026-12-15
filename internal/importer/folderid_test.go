package importer

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// mustFolderID legt die Kennung des Arbeitsordners an (Testhelfer).
func mustFolderID(t *testing.T, workDir string) string {
	t.Helper()
	id, err := EnsureFolderID(workDir)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFolderID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Fotos") // gibt es noch nicht
	if id := ReadFolderID(dir); id != "" {
		t.Fatalf("ohne Datei: %q", id)
	}
	id := mustFolderID(t, dir)
	if len(id) != 32 || ReadFolderID(dir) != id || mustFolderID(t, dir) != id {
		t.Fatalf("Kennung nicht stabil: %q / %q", id, ReadFolderID(dir))
	}

	// Ordner verschoben: Die Kennung zieht mit.
	moved := filepath.Join(t.TempDir(), "woanders")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if ReadFolderID(moved) != id {
		t.Error("Kennung nach dem Verschieben verloren")
	}

	// Kaputte, versteckte Datei: wird durch eine neue ersetzt (Rename ersetzt auch
	// unter Windows eine versteckte Datei).
	path := filepath.Join(moved, FolderIDFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("kaputt"), 0o644); err != nil {
		t.Fatal(err)
	}
	hide(path)
	if ReadFolderID(moved) != "" {
		t.Error("kaputte Datei als Kennung gelesen")
	}
	if n := mustFolderID(t, moved); n == "" || n == id || ReadFolderID(moved) != n {
		t.Errorf("kaputte Kennung nicht ersetzt: %q", n)
	}
}

// Der Kern: Ein neuer, leerer Arbeitsordner kennt die gelöschten Fotos des alten
// nicht – dort wird alles normal importiert. Im alten bleibt Gelöschtes gelöscht,
// auch nachdem er verschoben wurde.
func TestDeletedOnlyInSameWorkDir(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = filepath.Join(t.TempDir(), "alt")
	card := t.TempDir()
	day := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	writeFile(t, filepath.Join(card, "a.JPG"), "aaa", day)
	items, _, err := Scan(card, cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := &History{}
	p := BuildPlan(items, cfg, Options{History: h})
	job := Start(p, h, "K1")
	for job.Snapshot().Running {
		time.Sleep(10 * time.Millisecond)
	}
	if ReadFolderID(cfg.WorkDir) == "" || h.Len() != 1 {
		t.Fatalf("Import hat keine Kennung angelegt oder nichts eingetragen: %d", h.Len())
	}
	if err := os.Remove(p.Items[0].Dest); err != nil { // Ausschuss gelöscht
		t.Fatal(err)
	}
	if p := BuildPlan(items, cfg, Options{History: h}); p.Items[0].Status != StatusDeleted {
		t.Errorf("im alten Ordner: %s, erwartet gelöscht", p.Items[0].Status)
	}

	// Verschoben (anderes Laufwerk): bleibt gelöscht.
	moved := filepath.Join(t.TempDir(), "neu-laufwerk")
	if err := os.Rename(cfg.WorkDir, moved); err != nil {
		t.Fatal(err)
	}
	cfg.WorkDir = moved
	if p := BuildPlan(items, cfg, Options{History: h}); p.Items[0].Status != StatusDeleted {
		t.Errorf("nach Verschieben: %s, erwartet gelöscht", p.Items[0].Status)
	}

	// Neuer, leerer Ordner: neu.
	cfg.WorkDir = filepath.Join(t.TempDir(), "leer")
	if p := BuildPlan(items, cfg, Options{History: h}); p.Items[0].Status != StatusNew {
		t.Errorf("im neuen Ordner: %s, erwartet neu", p.Items[0].Status)
	}
}

// Mehrere gleichzeitige Aufrufe (Import + Einlesen) bekommen dieselbe Kennung.
func TestFolderIDConcurrent(t *testing.T) {
	dir := t.TempDir()
	ids := make(chan string, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1) // WaitGroup.Go erst ab Go 1.25, das Modul erlaubt noch 1.24
		go func() { defer wg.Done(); id, _ := EnsureFolderID(dir); ids <- id }()
	}
	wg.Wait()
	close(ids)
	want := ReadFolderID(dir)
	for id := range ids {
		if id == "" || id != want {
			t.Errorf("Kennung %q, in der Datei steht %q", id, want)
		}
	}
}

// Lässt sich die Kennung nicht anlegen (Platte weg), fängt der Import gar nicht erst an.
func TestImportNeedsFolderID(t *testing.T) {
	cfg := testConfig()
	blocker := filepath.Join(t.TempDir(), "datei")
	writeFile(t, blocker, "x", time.Now())
	cfg.WorkDir = filepath.Join(blocker, "Fotos") // unter einer Datei: nicht anlegbar
	card := t.TempDir()
	writeFile(t, filepath.Join(card, "a.JPG"), "aaa", time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local))
	items, _, err := Scan(card, cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := &History{}
	job := Start(BuildPlan(items, cfg, Options{History: h}), h, "K1")
	for job.Snapshot().Running {
		time.Sleep(10 * time.Millisecond)
	}
	if pr := job.Snapshot(); pr.Copied != 0 || len(pr.Errors) == 0 || h.Len() != 0 {
		t.Errorf("Import ohne Kennung: %+v, %d Einträge", pr, h.Len())
	}
}

func TestAdoptLegacy(t *testing.T) {
	it := Item{Name: "a.JPG", Size: 3, ModTime: time.Date(2024, 7, 13, 12, 0, 0, 0, time.UTC)}
	h, _ := LoadHistory(filepath.Join(t.TempDir(), HistoryFile))
	h.Add("", "K1", time.Now(), it) // Eintrag von vor der Kennung

	empty := t.TempDir()
	if n, err := h.AdoptLegacy(empty); n != 0 || err != nil || ReadFolderID(empty) != "" {
		t.Fatalf("leerer Ordner darf die alten Einträge nicht übernehmen: %d, %v", n, err)
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "Fuji"), 0o755); err != nil {
		t.Fatal(err)
	}
	n, err := h.AdoptLegacy(work)
	id := ReadFolderID(work)
	if n != 1 || err != nil || id == "" || !h.Has(it, id) {
		t.Fatalf("übernommen: %d, %v, Kennung %q", n, err, id)
	}
	if n, _ := h.AdoptLegacy(work); n != 0 {
		t.Errorf("zweiter Lauf hat nochmal %d übernommen", n)
	}

	// Ordner mit Kennung (von dieser Version angelegt, z. B. nach Umstellen auf
	// einen neuen Ordner): übernimmt keine alten Einträge.
	other := Item{Name: "b.JPG", Size: 3, ModTime: it.ModTime}
	h.Add("", "K1", time.Now(), other)
	fresh := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fresh, "Fuji"), 0o755); err != nil {
		t.Fatal(err)
	}
	freshID := mustFolderID(t, fresh)
	if n, _ := h.AdoptLegacy(fresh); n != 0 || h.Has(other, freshID) {
		t.Errorf("Ordner mit Kennung hat %d alte Einträge übernommen", n)
	}
	// Add ordnet den alten Eintrag zu, sobald die Datei dort gefunden wird – ohne Duplikat.
	before := h.Len()
	h.Add(freshID, "K1", time.Now(), other)
	if !h.Has(other, freshID) || h.Len() != before {
		t.Errorf("alter Eintrag nicht übernommen: has=%v, %d → %d Einträge", h.Has(other, freshID), before, h.Len())
	}
	// Gespeichert: nach dem Neuladen noch zugeordnet.
	h2, err := LoadHistory(h.path)
	if err != nil || !h2.Has(it, id) {
		t.Errorf("nach Neuladen nicht zugeordnet: %v", err)
	}
}
