package importer

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// mustFolderID creates the ID of the working folder (test helper).
func mustFolderID(t *testing.T, workDir string) string {
	t.Helper()
	id, err := EnsureFolderID(workDir)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFolderID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Fotos") // doesn't exist yet
	if id := ReadFolderID(dir); id != "" {
		t.Fatalf("ohne Datei: %q", id)
	}
	id := mustFolderID(t, dir)
	if len(id) != 32 || ReadFolderID(dir) != id || mustFolderID(t, dir) != id {
		t.Fatalf("Kennung nicht stabil: %q / %q", id, ReadFolderID(dir))
	}

	// Folder moved: the ID moves with it.
	moved := filepath.Join(t.TempDir(), "woanders")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if ReadFolderID(moved) != id {
		t.Error("Kennung nach dem Verschieben verloren")
	}

	// Broken, hidden file: is replaced by a new one (Rename replaces a hidden
	// file on Windows too).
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

// The core: a new, empty working folder doesn't know the deleted photos of the old
// one – everything is imported normally there. In the old one deleted stays deleted,
// even after it was moved.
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
	runJobWith(t, p, h, "K1")
	if ReadFolderID(cfg.WorkDir) == "" || h.Len() != 1 {
		t.Fatalf("Import hat keine Kennung angelegt oder nichts eingetragen: %d", h.Len())
	}
	if err := os.Remove(p.Items[0].Dest); err != nil { // rejected photo deleted
		t.Fatal(err)
	}
	if p := BuildPlan(items, cfg, Options{History: h}); p.Items[0].Status != StatusDeleted {
		t.Errorf("im alten Ordner: %s, erwartet gelöscht", p.Items[0].Status)
	}

	// Moved (different drive): stays deleted.
	moved := filepath.Join(t.TempDir(), "neu-laufwerk")
	if err := os.Rename(cfg.WorkDir, moved); err != nil {
		t.Fatal(err)
	}
	cfg.WorkDir = moved
	if p := BuildPlan(items, cfg, Options{History: h}); p.Items[0].Status != StatusDeleted {
		t.Errorf("nach Verschieben: %s, erwartet gelöscht", p.Items[0].Status)
	}

	// New, empty folder: new.
	cfg.WorkDir = filepath.Join(t.TempDir(), "leer")
	if p := BuildPlan(items, cfg, Options{History: h}); p.Items[0].Status != StatusNew {
		t.Errorf("im neuen Ordner: %s, erwartet neu", p.Items[0].Status)
	}
}

// Several concurrent calls (import + scan) get the same ID.
func TestFolderIDConcurrent(t *testing.T) {
	dir := t.TempDir()
	ids := make(chan string, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1) // WaitGroup.Go only as of Go 1.25, the module still allows 1.24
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

// If the ID can't be created (drive gone), the import doesn't even start.
func TestImportNeedsFolderID(t *testing.T) {
	cfg := testConfig()
	blocker := filepath.Join(t.TempDir(), "datei")
	writeFile(t, blocker, "x", time.Now())
	cfg.WorkDir = filepath.Join(blocker, "Fotos") // under a file: can't be created
	card := t.TempDir()
	writeFile(t, filepath.Join(card, "a.JPG"), "aaa", time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local))
	items, _, err := Scan(card, cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := &History{}
	if pr := runJobWith(t, BuildPlan(items, cfg, Options{History: h}), h, "K1"); pr.Copied != 0 || len(pr.Errors) == 0 || h.Len() != 0 {
		t.Errorf("Import ohne Kennung: %+v, %d Einträge", pr, h.Len())
	}
}

func TestAdoptLegacy(t *testing.T) {
	it := Item{Name: "a.JPG", Size: 3, ModTime: time.Date(2024, 7, 13, 12, 0, 0, 0, time.UTC)}
	h, _ := LoadHistory(filepath.Join(t.TempDir(), HistoryFile))
	h.Add("", "K1", time.Now(), it) // entry from before the ID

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

	// Folder with an ID (created by this version, e.g. after switching to
	// a new folder): adopts no old entries.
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
	// Add assigns the old entry as soon as the file is found there – without a duplicate.
	before := h.Len()
	h.Add(freshID, "K1", time.Now(), other)
	if !h.Has(other, freshID) || h.Len() != before {
		t.Errorf("alter Eintrag nicht übernommen: has=%v, %d → %d Einträge", h.Has(other, freshID), before, h.Len())
	}
	// Saved: still assigned after reloading.
	h2, err := LoadHistory(h.path)
	if err != nil || !h2.Has(it, id) {
		t.Errorf("nach Neuladen nicht zugeordnet: %v", err)
	}
}
