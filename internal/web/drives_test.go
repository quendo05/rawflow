package web

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

func TestCardStats(t *testing.T) {
	root := t.TempDir()
	files := map[string]time.Time{
		"DCIM/100_FUJI/DSCF0001.RAF": time.Date(2024, 7, 13, 10, 0, 0, 0, time.Local),
		"DCIM/100_FUJI/DSCF0001.JPG": time.Date(2024, 7, 13, 10, 0, 0, 0, time.Local),
		"DCIM/101_FUJI/DSCF0002.MOV": time.Date(2024, 8, 2, 18, 0, 0, 0, time.Local),
		"DCIM/101_FUJI/notiz.txt":    time.Date(2020, 1, 1, 0, 0, 0, 0, time.Local), // zählt nicht
		"DCIM/.Trashes/alt.JPG":      time.Date(2019, 1, 1, 0, 0, 0, 0, time.Local), // versteckt
	}
	for name, mod := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	d := cardStats(root, config.Default())
	if d.Files != 3 || d.First != "2024-07-13" || d.Last != "2024-08-02" {
		t.Errorf("got %+v", d)
	}
	// Kein lesbares EXIF in den Testdateien → keine Kamera, aber auch kein Fehler.
	if d.Camera != "" {
		t.Errorf("camera %q", d.Camera)
	}
}
