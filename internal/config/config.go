// Package config loads and saves rawflow's settings.
//
// The file (rawflow.config.json) lives in the user folder or, when portable, next to
// the executable (see DefaultPath) and is excluded from the repo via .gitignore
// because it contains personal paths.
package config

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// FileName is the name of the config file.
const FileName = "rawflow.config.json"

// Config holds all settings. The `json:"..."` tags tell the
// encoding/json package what the fields are called in the file.
type Config struct {
	// Source is the source drive/directory, e.g. "F:\" (SD card).
	Source string `json:"source"`
	// WorkDir is the local working folder, e.g. "E:\Fotos".
	WorkDir string `json:"workDir"`
	// Layout determines the upper folder levels (see the Layout constants).
	// The lowest level always follows from the event logic:
	// "2024-07-13 Italien" for events (start day only), "2024-07" or "2024-07-13" without an event.
	Layout string `json:"layout"`
	// PhotoFolder: subfolder in the event folder for photos (RAW + JPG). Empty = directly into it.
	PhotoFolder string `json:"photoFolder"`
	// VideoFolder: subfolder for videos. Empty = with the photos.
	VideoFolder string `json:"videoFolder"`
	// ExportFolder is created empty in the event folder (target for Lightroom exports).
	// Empty = don't create a folder.
	ExportFolder string `json:"exportFolder"`
	// NoEventGrouping: days without an event are grouped per month ("month", default) or
	// per day ("day"). With the Year\Month layout always per day (see DayFolders).
	NoEventGrouping string `json:"noEventGrouping"`
	// Cameras are the user's cameras: EXIF model → folder name ("X-T2" →
	// "Fujifilm X-T2"). Only photos from these models are imported.
	Cameras map[string]string `json:"cameras"`
	// ArchiveDir is the user's own folder on the NAS, e.g. Z:\Fotos\Ich (empty = not set up yet).
	ArchiveDir string `json:"archiveDir"`
	// NASSync turns syncing with the NAS on (default) or off. Off:
	// rawflow doesn't access the NAS, but ArchiveDir stays saved.
	NASSync bool `json:"nasSync"`
	// DeletePreselect: in the "Delete on the NAS" list everything is checked
	// in advance. Off (default): users check what should go themselves.
	DeletePreselect bool `json:"deletePreselect"`
	// UIScale: size of the UI, "small" or "large" ("" = normal). Only the
	// UI reads the value; it treats unknown values as normal.
	UIScale string `json:"uiScale,omitempty"`
	// Theme: colors "light" or "dark" ("" = follow the operating system).
	Theme string `json:"theme,omitempty"`
	// Language: UI language, "de" or "en" ("" = follow the system).
	// Folder names don't depend on it.
	Language string `json:"language,omitempty"`
}

// Values for NoEventGrouping.
const (
	GroupByMonth = "month"
	GroupByDay   = "day"
)

// Values for Layout: the folder levels above the event/month folder.
const (
	LayoutCameraYear = "camera-year" // Fujifilm X-T2\2024\…
	LayoutYearCamera = "year-camera" // 2024\Fujifilm X-T2\…
	LayoutYear       = "year"        // 2024\…
	LayoutYearMonth  = "year-month"  // 2024\2024-07\…
)

// DayFolders: days without an event each get their own folder ("2024-07-13")
// instead of a month folder. Always with Year\Month – a month folder inside the
// month folder would be redundant.
func (c Config) DayFolders() bool {
	return c.NoEventGrouping == GroupByDay || c.Layout == LayoutYearMonth
}

// Default returns sensible initial values.
func Default() Config {
	work := `E:\Fotos`
	if runtime.GOOS != "windows" {
		home, _ := os.UserHomeDir()
		work = filepath.Join(home, "Pictures", "Fotos")
	}
	return Config{
		WorkDir:         work,
		Layout:          LayoutCameraYear,
		PhotoFolder:     "RAW",
		VideoFolder:     "Video",
		ExportFolder:    "Export",
		NoEventGrouping: GroupByMonth,
		// No preset cameras: the user picks their own. Presets
		// here would come back after being deleted, because json.Unmarshal merges into an
		// existing map instead of replacing it.
		Cameras: map[string]string{},
		// On: older settings files without "nasSync" keep NAS syncing,
		// because Load reads them on top of these defaults.
		NASSync: true,
	}
}

// Store wraps Config + file path and guards both with a mutex,
// because HTTP handlers in Go run in parallel (in their own goroutines).
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

// Load reads the file; if it is missing, defaults are used.
func Load(path string) (*Store, error) {
	s := &Store{path: path, cfg: Default()}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.cfg); err != nil {
		return nil, err
	}
	if s.cfg.Cameras == nil {
		s.cfg.Cameras = map[string]string{}
	}
	return s, nil
}

// Get returns a copy of the current settings.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.cfg
	c.Cameras = maps.Clone(s.cfg.Cameras) // a map is a reference – without a copy all callers would share the same one
	return c
}

// Save applies new settings and writes them atomically
// (first to a temp file, then rename – so a half-written file is never left behind).
func (s *Store) Save(c Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		os.Remove(tmp)
		return err
	}
	s.cfg = c
	return nil
}

// CameraName applies the mapping; unknown models stay unchanged.
func (c Config) CameraName(model string) string {
	if model == "" {
		return "Unbekannt"
	}
	if n, ok := c.Cameras[model]; ok && n != "" {
		return n
	}
	return model
}
