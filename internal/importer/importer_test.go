package importer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Ende-zu-Ende: Karte scannen, importieren, dann erneut planen → alles "vorhanden".
func TestImportAndDuplicates(t *testing.T) {
	card := filepath.Join(t.TempDir(), "DCIM", "100_FUJI")
	os.MkdirAll(card, 0o755)
	f := filepath.Join(card, "DSCF0001.MOV") // ohne Metadaten → Dateidatum
	os.WriteFile(f, []byte("fake video data"), 0o644)
	day := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	os.Chtimes(f, day, day)

	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	items, _, err := Scan(filepath.Dir(card), cfg)
	if err != nil || len(items) != 1 {
		t.Fatalf("scan: %v, %d items", err, len(items))
	}
	plan := BuildPlan(items, cfg, Options{Events: map[string]string{"2024-07-13": "Test"}})
	want := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07-13 Test", "Video", "DSCF0001.MOV")
	if plan.Items[0].Dest != want {
		t.Fatalf("dest %q, want %q", plan.Items[0].Dest, want)
	}

	if p := runJob(t, plan); len(p.Errors) > 0 || p.Done != 1 {
		t.Fatalf("progress %+v", p)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}

	if st, err := os.Stat(filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07-13 Test", "Export")); err != nil || !st.IsDir() {
		t.Fatalf("Export-Ordner fehlt: %v", err)
	}

	again := BuildPlan(items, cfg, Options{Events: map[string]string{"2024-07-13": "Test"}})
	if again.Dupes != 1 || again.New != 0 {
		t.Fatalf("second plan: %+v", again)
	}
}

// Eine Datei am Ziel wird nie ersetzt – auch wenn ein Plan es verlangen würde.
func TestCopyNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "karte.JPG"), filepath.Join(dir, "bearbeitet.JPG")
	writeFile(t, src, "original", time.Now())
	writeFile(t, dst, "aus Lightroom", time.Now())
	if _, err := CopyVerified(Local, src, dst, false, nil); !errors.Is(err, errExists) {
		t.Fatalf("got %v, want errExists", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "aus Lightroom" {
		t.Errorf("Ziel wurde überschrieben: %q", b)
	}
	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Errorf(".part blieb liegen: %v", err)
	}
	for _, s := range []Status{StatusSkipped, StatusDeleted, Status("bearbeitet")} {
		if s.copied() {
			t.Errorf("%q darf nicht kopiert werden", s)
		}
	}
}

// Über ein os.Root (so schreibt der NAS-Sync): kopieren, mit replace ersetzen,
// und nichts kommt aus dem Root heraus.
func TestCopyVerifiedRoot(t *testing.T) {
	base := t.TempDir()
	nas := filepath.Join(base, "nas")
	if err := os.Mkdir(nas, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(nas)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	shot := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	src := filepath.Join(base, "a.RAF")
	writeFile(t, src, "neu", shot)

	dst := filepath.Join("Fuji", "2024", "Japan", "RAW", "a.RAF")
	if _, err := CopyVerified(root, src, dst, false, nil); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(nas, dst))
	if err != nil || !st.ModTime().Equal(shot) {
		t.Fatalf("kopiert: %v, Zeit %v", err, st)
	}

	writeFile(t, src, "bearbeitet", shot.Add(time.Hour))
	if _, err := CopyVerified(root, src, dst, false, nil); !errors.Is(err, errExists) {
		t.Errorf("ohne replace: %v, erwartet errExists", err)
	}
	if _, err := CopyVerified(root, src, dst, true, nil); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(nas, dst)); string(b) != "bearbeitet" {
		t.Errorf("nicht ersetzt: %q", b)
	}
	if _, err := os.Stat(filepath.Join(nas, dst+".part")); !os.IsNotExist(err) {
		t.Errorf(".part liegt noch: %v", err)
	}

	// Ausbruch über ".." wird vom Root verweigert, außerhalb entsteht nichts.
	if _, err := CopyVerified(root, src, filepath.Join("..", "draussen.RAF"), false, nil); err == nil {
		t.Error("Schreiben außerhalb des Roots wurde erlaubt")
	}
	if _, err := os.Stat(filepath.Join(base, "draussen.RAF")); !os.IsNotExist(err) {
		t.Errorf("Datei außerhalb angelegt: %v", err)
	}
}
