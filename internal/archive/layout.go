package archive

import (
	"os"
	"slices"
	"strings"
	"unicode"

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
	byYear := byYear(cfg)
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

// withoutCameraFolders nimmt aus foreign die Ordner heraus, die am Inhalt als
// Kameraordner zu erkennen sind: Sie enthalten einen Jahresordner. So zählt ein
// Archiv auf dem NAS auch dann, wenn die Kamera (noch) nicht eingetragen ist
// oder anders heißt. Bleiben: fast gleich geschriebene Namen eingetragener
// Kameras (dafür gibt es den Hinweis zum Umbenennen) und alles bei Jahr oben,
// wo Kameraordner nicht nach oben gehören. Nicht lesbar = bleibt fremd.
func withoutCameraFolders(cfg config.Config, root *os.Root, foreign []string) []string {
	if byYear(cfg) {
		return foreign
	}
	alike := Lookalikes(cfg, foreign)
	return slices.DeleteFunc(foreign, func(name string) bool {
		_, ok := alike[name]
		return !ok && hasYearDir(root, name)
	})
}

// hasYearDir meldet, ob im Ordner name ein Jahresordner liegt. Gelesen wird
// stückweise und nur bis zum ersten Treffer – ein großer fremder Ordner auf
// einem langsamen NAS soll die Prüfung nicht in den Timeout treiben.
func hasYearDir(root *os.Root, name string) bool {
	d, err := root.Open(name)
	if err != nil {
		return false
	}
	defer d.Close()
	for {
		entries, err := d.ReadDir(64)
		if slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.IsDir() && isYear(e.Name()) }) {
			return true
		}
		if err != nil {
			return false // Ende (io.EOF), kein Ordner oder nicht lesbar
		}
	}
}

// Lookalikes sucht unter den fremden Namen oben im NAS-Ordner solche, die fast
// wie ein Kameraordner heißen ("Fujifilm XT-2" statt "Fujifilm X-T2"): gleich
// bis auf Groß-/Kleinschreibung, Leer- und Satzzeichen. Der Sync legte sonst
// einen zweiten Ordner daneben an. Ergebnis: fremder Name → Kameraordner.
func Lookalikes(cfg config.Config, foreign []string) map[string]string {
	if byYear(cfg) {
		return nil // Kameraordner liegen dann unter den Jahren, nicht oben
	}
	// Vereinfachter Name → Kameraordner. Der Ordner für Fotos ohne Modell fehlt
	// absichtlich: Seinen Namen legt rawflow fest, nicht der Nutzer.
	want := map[string]string{}
	ambiguous := map[string]bool{}
	for model := range cfg.Cameras {
		f := importer.CameraFolder(cfg, model)
		k := squash(f)
		if prev, ok := want[k]; ok && !strings.EqualFold(prev, f) {
			ambiguous[k] = true // zwei Kameras, fast gleicher Name: lieber kein Hinweis als ein zufälliger
		}
		want[k] = f
	}
	var out map[string]string
	for _, name := range foreign {
		k := squash(name)
		if f, ok := want[k]; ok && k != "" && !ambiguous[k] {
			if out == nil {
				out = map[string]string{}
			}
			out[name] = f
		}
	}
	return out
}

// byYear: Bei diesen Layouts liegen oben im Ordner Jahre, keine Kameras.
func byYear(cfg config.Config) bool {
	return cfg.Layout == config.LayoutYearCamera || cfg.Layout == config.LayoutYear || cfg.Layout == config.LayoutYearMonth
}

// isMonthOf: ein Monatsordner im Jahr year, z. B. "2024-07" in "2024".
func isMonthOf(year, name string) bool {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	return len(name) == 7 && name[:5] == year+"-" && digit(name[5]) && digit(name[6]) && name[5:] >= "01" && name[5:] <= "12"
}

// squash lässt nur Buchstaben und Ziffern übrig, klein: "Fujifilm XT-2" → "fujifilmxt2".
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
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
