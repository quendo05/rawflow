package web

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/meta"
)

// driveInfo ist eine gefundene Kamerakarte mit dem, was man ohne langes Einlesen
// über sie weiß. Marke und Modell der Karte ("SanDisk Extreme") gehören nicht dazu:
// Über einen USB-Kartenleser meldet Windows nur den Leser, nicht die Karte.
type driveInfo struct {
	Path   string `json:"path"`
	Label  string `json:"label"` // Laufwerksname, bei Karten aus der Kamera oft leer
	FS     string `json:"fs"`    // z. B. "exFAT"
	Size   int64  `json:"size"`
	Free   int64  `json:"free"`
	Files  int    `json:"files"`  // Fotos und Videos unter DCIM
	First  string `json:"first"`  // ältestes Dateidatum (YYYY-MM-DD), leer ohne Dateien
	Last   string `json:"last"`   // neuestes Dateidatum
	Camera string `json:"camera"` // Kamera des ersten Fotos, mit Namens-Mapping
}

// findDrives sucht Laufwerke/Volumes mit DCIM-Ordner – so legt jede Kamera ihre Fotos ab.
func findDrives(cfg config.Config) []driveInfo {
	var roots []string
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			roots = append(roots, string(c)+`:\`)
		}
	} else {
		entries, _ := os.ReadDir("/Volumes")
		for _, e := range entries {
			roots = append(roots, filepath.Join("/Volumes", e.Name()))
		}
	}
	drives := []driveInfo{}
	for _, root := range roots {
		if st, err := os.Stat(filepath.Join(root, "DCIM")); err != nil || !st.IsDir() {
			continue
		}
		d := cardStats(root, cfg)
		d.Label, d.FS, d.Size, d.Free = volumeInfo(root)
		drives = append(drives, d)
	}
	return drives
}

// cardStats zählt die Fotos und Videos unter DCIM und merkt sich ältestes und neuestes
// Dateidatum. Gelesen werden nur Verzeichnisse – bis auf ein einziges Foto, aus dem
// das Kameramodell kommt. Deshalb ist das auch bei tausenden Dateien schnell.
func cardStats(root string, cfg config.Config) driveInfo {
	d := driveInfo{Path: root}
	var lo, hi time.Time
	var firstPhoto string
	_ = filepath.WalkDir(filepath.Join(root, "DCIM"), func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := e.Name()
		if e.IsDir() {
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		kind := meta.KindOf(path)
		if kind == meta.KindOther || strings.HasPrefix(name, "._") {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return nil
		}
		d.Files++
		if t := info.ModTime(); lo.IsZero() || t.Before(lo) {
			lo = t
		}
		if t := info.ModTime(); t.After(hi) {
			hi = t
		}
		if firstPhoto == "" && kind != meta.KindVideo {
			firstPhoto = path
		}
		return nil
	})
	if d.Files > 0 {
		d.First, d.Last = lo.Format("2006-01-02"), hi.Format("2006-01-02")
	}
	if firstPhoto != "" {
		if m, err := meta.Read(firstPhoto); err == nil && m.Model != "" {
			d.Camera = cfg.CameraName(m.Model)
			if !cfg.HasCamera(m.Model) {
				d.Camera = config.SuggestName(m.Model) // noch nicht hinzugefügt: wenigstens ein lesbarer Name
			}
		}
	}
	return d
}

// noAccess: Das System verweigert das Lesen von dir. Unter macOS liegt das fast
// immer am Datenschutz (Schreibtisch, Dokumente, Wechseldatenträger), und man
// kann es selbst freigeben – also sagen, wo.
func noAccess(dir string) string {
	if runtime.GOOS == "darwin" {
		return i18n.Sprintf("Kein Zugriff auf %s – macOS sperrt den Ordner. Freigeben unter Systemeinstellungen → Datenschutz & Sicherheit → Dateien und Ordner (bei rawflow, oder beim Terminal, wenn du rawflow dort startest).", dir)
	}
	return i18n.Sprintf("Kein Zugriff auf %s", dir)
}
