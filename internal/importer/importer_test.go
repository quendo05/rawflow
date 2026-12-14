package importer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

// Ende-zu-Ende: Karte scannen, importieren, dann erneut planen → alles "vorhanden".
func TestImportAndDuplicates(t *testing.T) {
	card := filepath.Join(t.TempDir(), "DCIM", "100_FUJI")
	os.MkdirAll(card, 0o755)
	f := filepath.Join(card, "DSCF0001.MOV") // ohne Metadaten → Dateidatum
	os.WriteFile(f, []byte("fake video data"), 0o644)
	day := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	os.Chtimes(f, day, day)

	cfg := config.Default()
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

	job := Start(plan, nil, "")
	for job.Snapshot().Running {
		time.Sleep(10 * time.Millisecond)
	}
	if p := job.Snapshot(); len(p.Errors) > 0 || p.Done != 1 {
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
	if err := copyVerified(src, dst, nil); !errors.Is(err, errExists) {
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
