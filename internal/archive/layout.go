package archive

import (
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

// ExpectedTop returns which names are expected at the top of the NAS folder: everything
// at the top of the working folder (the sync mirrors it) and, depending on the layout, the
// camera folders or years. Case doesn't matter – as on Windows.
func ExpectedTop(cfg config.Config) func(name string) bool {
	known := map[string]bool{}
	// If the working folder is missing, it's just cameras or years – this is only about a warning.
	if entries, err := os.ReadDir(cfg.WorkDir); err == nil {
		for _, e := range entries {
			known[strings.ToLower(e.Name())] = true
		}
	}
	byYear := byYear(cfg)
	if !byYear {
		known[strings.ToLower(importer.CameraFolder(cfg, ""))] = true // photos without a camera model
		for model := range cfg.Cameras {
			known[strings.ToLower(importer.CameraFolder(cfg, model))] = true
		}
	}
	return func(name string) bool {
		return known[strings.ToLower(name)] || byYear && isYear(name)
	}
}

// withoutCameraFolders removes from foreign the folders that can be recognized as
// camera folders by their content: they contain a year folder. This way an
// archive on the NAS counts even if the camera isn't configured (yet)
// or is named differently. What stays: names spelled almost like configured
// cameras (there's the rename hint for those) and everything in year-first layouts,
// where camera folders don't belong at the top. Not readable = stays foreign.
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

// hasYearDir reports whether the folder name contains a year folder. It reads
// in chunks and only up to the first match – a large foreign folder on
// a slow NAS shouldn't push the check into the timeout.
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
			return false // end (io.EOF), not a folder or not readable
		}
	}
}

// Lookalikes finds, among the foreign names at the top of the NAS folder, those named almost
// like a camera folder ("Fujifilm XT-2" instead of "Fujifilm X-T2"): identical
// except for case, spaces and punctuation. Otherwise the sync would create
// a second folder next to it. Result: foreign name → camera folder.
func Lookalikes(cfg config.Config, foreign []string) map[string]string {
	if byYear(cfg) {
		return nil // camera folders are then below the years, not at the top
	}
	// Simplified name → camera folder. The folder for photos without a model is left out
	// on purpose: rawflow sets its name, not the user.
	want := map[string]string{}
	ambiguous := map[string]bool{}
	for model := range cfg.Cameras {
		f := importer.CameraFolder(cfg, model)
		k := squash(f)
		if prev, ok := want[k]; ok && !strings.EqualFold(prev, f) {
			ambiguous[k] = true // two cameras, almost the same name: better no hint than a random one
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

// byYear: with these layouts, the top of the folder holds years, not cameras.
func byYear(cfg config.Config) bool {
	return cfg.Layout == config.LayoutYearCamera || cfg.Layout == config.LayoutYear || cfg.Layout == config.LayoutYearMonth
}

// isMonthOf: a month folder in the year year, e.g. "2024-07" in "2024".
func isMonthOf(year, name string) bool {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	return len(name) == 7 && name[:5] == year+"-" && digit(name[5]) && digit(name[6]) && name[5:] >= "01" && name[5:] <= "12"
}

// squash keeps only letters and digits, lowercase: "Fujifilm XT-2" → "fujifilmxt2".
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// isYear: four digits, e.g. "2024".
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
