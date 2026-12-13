package importer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

// writeFile legt eine Datei mit Inhalt und Änderungsdatum an.
func writeFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper() // Fehler werden der aufrufenden Zeile zugeordnet, nicht dieser
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func runJob(t *testing.T, plan Plan) Progress {
	t.Helper()
	job := Start(plan)
	for job.Snapshot().Running {
		time.Sleep(10 * time.Millisecond)
	}
	return job.Snapshot()
}

// Importierte Fotos werden ordnerunabhängig erkannt und nie doppelt kopiert –
// auch nicht nach Umstellen auf Tagesordner oder Zuordnen zu einem Event.
func TestImportedFilesStayWhereTheyAre(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	day := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	month := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07", "RAW")

	// a.JPG wurde schon (monatlich) importiert, b.JPG ist neu vom selben Tag.
	writeFile(t, filepath.Join(card, "a.JPG"), "aaa", day)
	writeFile(t, filepath.Join(card, "b.JPG"), "bbb", day.Add(time.Hour))
	writeFile(t, filepath.Join(month, "a.JPG"), "aaa", day)
	items, err := Scan(card, cfg)
	if err != nil || len(items) != 2 {
		t.Fatalf("scan: %v, %d items", err, len(items))
	}

	cfg.NoEventGrouping = config.GroupByDay
	for _, events := range []map[string]string{nil, {"2024-07-13": "Japan"}} {
		p := BuildPlan(items, cfg, events)
		a, b := p.Items[0], p.Items[1]
		if a.Status != StatusDuplicate || a.Verify || a.Dest != filepath.Join(month, "a.JPG") {
			t.Errorf("events %v: a.JPG sollte im Monatsordner erkannt werden, got %+v", events, a)
		}
		want := filepath.Join(month, "b.JPG") // ohne Event: zum Rest des Tages
		if events != nil {
			want = filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07-13 Japan", "RAW", "b.JPG")
		}
		if b.Status != StatusNew || b.Dest != want {
			t.Errorf("events %v: b.JPG got %q (%s), want %q", events, b.Dest, b.Status, want)
		}
		if p.New != 1 || p.Dupes != 1 {
			t.Errorf("events %v: new %d, dupes %d", events, p.New, p.Dupes)
		}
	}

	// Import fasst nur die neue Datei an.
	pr := runJob(t, BuildPlan(items, cfg, nil))
	if pr.Total != 1 || pr.Copied != 1 || pr.Skipped != 1 || len(pr.Errors) > 0 {
		t.Errorf("progress %+v", pr)
	}
}

// Gleicher Name + gleiche Größe, aber anderes Datum (Zähler übergelaufen):
// per Hash prüfen und als eigenes Foto mit Suffix kopieren.
func TestSameNameDifferentPhoto(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	month := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07", "RAW")
	writeFile(t, filepath.Join(month, "DSCF0001.JPG"), "alt", time.Date(2024, 7, 2, 12, 0, 0, 0, time.Local))
	writeFile(t, filepath.Join(card, "DSCF0001.JPG"), "neu", time.Date(2024, 7, 28, 12, 0, 0, 0, time.Local))

	items, _ := Scan(card, cfg)
	p := BuildPlan(items, cfg, nil)
	if it := p.Items[0]; it.Status != StatusDuplicate || !it.Verify {
		t.Fatalf("sollte als unsicheres Duplikat markiert sein: %+v", it)
	}
	pr := runJob(t, p)
	if pr.Copied != 1 || pr.Skipped != 0 || len(pr.Errors) > 0 {
		t.Errorf("progress %+v", pr)
	}
	if b, err := os.ReadFile(filepath.Join(month, "DSCF0001_1.JPG")); err != nil || string(b) != "neu" {
		t.Errorf("neues Foto sollte als DSCF0001_1.JPG landen: %q, %v", b, err)
	}
}
