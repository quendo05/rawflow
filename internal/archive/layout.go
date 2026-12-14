package archive

import (
	"os"
	"strings"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

// ExpectedTop liefert, welche Namen oben im NAS-Ordner erwartet sind: alles, was
// oben im Arbeitsordner liegt (der Sync spiegelt ihn), und je nach Layout die
// Kameraordner oder Jahre. Groß-/Kleinschreibung zählt nicht – wie unter Windows.
func ExpectedTop(cfg config.Config) func(name string) bool {
	known := map[string]bool{}
	// Fehlt der Arbeitsordner, bleibt es bei Kameras bzw. Jahren – es geht nur um eine Warnung.
	if entries, err := os.ReadDir(cfg.WorkDir); err == nil {
		for _, e := range entries {
			known[strings.ToLower(e.Name())] = true
		}
	}
	byYear := cfg.Layout == config.LayoutYearCamera || cfg.Layout == config.LayoutYear
	if !byYear {
		known[strings.ToLower(importer.CameraFolder(cfg, ""))] = true // Fotos ohne Kameramodell
		for model := range cfg.Cameras {
			known[strings.ToLower(importer.CameraFolder(cfg, model))] = true
		}
	}
	return func(name string) bool {
		return known[strings.ToLower(name)] || byYear && isYear(name)
	}
}

// isYear: vier Ziffern, z. B. "2024".
func isYear(name string) bool {
	if len(name) != 4 {
		return false
	}
	for _, r := range name {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
