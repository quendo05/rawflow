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

// driveInfo is a detected camera card with what can be known about it without a
// long scan. The card's brand and model ("SanDisk Extreme") are not included:
// through a USB card reader, Windows reports only the reader, not the card.
type driveInfo struct {
	Path   string `json:"path"`
	Label  string `json:"label"` // volume name, often empty for cards formatted in the camera
	FS     string `json:"fs"`    // e.g. "exFAT"
	Size   int64  `json:"size"`
	Free   int64  `json:"free"`
	Files  int    `json:"files"`  // photos and videos under DCIM
	First  string `json:"first"`  // oldest file date (YYYY-MM-DD), empty without files
	Last   string `json:"last"`   // newest file date
	Camera string `json:"camera"` // camera of the first photo, with name mapping
}

// findDrives looks for drives/volumes with a DCIM folder – that's where every camera stores its photos.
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

// cardStats counts the photos and videos under DCIM and records the oldest and newest
// file date. Only directories are read – except for a single photo, which provides
// the camera model. That's why this is fast even with thousands of files.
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
				d.Camera = config.SuggestName(m.Model) // not added yet: at least a readable name
			}
		}
	}
	return d
}

// noAccess: the system refuses to read dir. On macOS this is almost always due
// to privacy protection (Desktop, Documents, removable volumes), and the user
// can grant access themselves – so tell them where.
func noAccess(dir string) string {
	if runtime.GOOS == "darwin" {
		return i18n.Sprintf("Kein Zugriff auf %s – macOS sperrt den Ordner. Freigeben unter Systemeinstellungen → Datenschutz & Sicherheit → Dateien und Ordner (bei rawflow, oder beim Terminal, wenn du rawflow dort startest).", dir)
	}
	return i18n.Sprintf("Kein Zugriff auf %s", dir)
}
