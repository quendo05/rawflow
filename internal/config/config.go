// Package config lädt und speichert die Einstellungen von rawflow.
//
// Die Datei (rawflow.config.json) liegt im Benutzerordner oder portabel neben
// der Programmdatei (siehe DefaultPath) und ist per .gitignore aus dem Repo
// ausgeschlossen, weil sie persönliche Pfade enthält.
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

// FileName ist der Name der Konfigurationsdatei.
const FileName = "rawflow.config.json"

// Config enthält alle Einstellungen. Die `json:"..."`-Tags sagen dem
// encoding/json-Paket, wie die Felder in der Datei heißen.
type Config struct {
	// Source ist das Quelllaufwerk/-verzeichnis, z. B. "F:\" (SD-Karte).
	Source string `json:"source"`
	// WorkDir ist der lokale Arbeitsordner, z. B. "E:\Fotos".
	WorkDir string `json:"workDir"`
	// Layout bestimmt die oberen Ordnerebenen (siehe Layout-Konstanten).
	// Die unterste Ebene ergibt sich immer aus der Event-Logik:
	// "2024-07-13 Italien" für Events (nur Starttag), "2024-07" bzw. "2024-07-13" ohne Event.
	Layout string `json:"layout"`
	// PhotoFolder: Unterordner im Event-Ordner für Fotos (RAW + JPG). Leer = direkt hinein.
	PhotoFolder string `json:"photoFolder"`
	// VideoFolder: Unterordner für Videos. Leer = zu den Fotos.
	VideoFolder string `json:"videoFolder"`
	// ExportFolder wird leer im Event-Ordner angelegt (Ziel für Lightroom-Exporte).
	// Leer = keinen Ordner anlegen.
	ExportFolder string `json:"exportFolder"`
	// NoEventGrouping: Tage ohne Event landen pro Monat ("month", Standard) oder
	// pro Tag ("day"). Beim Layout Jahr\Monat immer pro Tag (siehe DayFolders).
	NoEventGrouping string `json:"noEventGrouping"`
	// Cameras sind die Kameras des Nutzers: EXIF-Modell → Ordnername ("X-T2" →
	// "Fujifilm X-T2"). Nur Fotos dieser Modelle werden importiert.
	Cameras map[string]string `json:"cameras"`
	// ArchiveDir ist der eigene Ordner auf dem NAS, z. B. Z:\Fotos\Ich (leer = noch nicht eingerichtet).
	ArchiveDir string `json:"archiveDir"`
	// NASSync schaltet den Abgleich mit dem NAS an (Standard) oder aus. Aus:
	// rawflow greift nicht aufs NAS zu, ArchiveDir bleibt aber gespeichert.
	NASSync bool `json:"nasSync"`
	// DeletePreselect: In der Liste "Auf dem NAS löschen" ist alles vorab
	// angehakt. Aus (Standard): Jeder hakt selbst an, was weg soll.
	DeletePreselect bool `json:"deletePreselect"`
	// UIScale: Größe der Oberfläche, "small" oder "large" ("" = normal). Nur die
	// Oberfläche liest den Wert; Unbekanntes gilt dort als normal.
	UIScale string `json:"uiScale,omitempty"`
	// Theme: Farben "light" oder "dark" ("" = wie das Betriebssystem).
	Theme string `json:"theme,omitempty"`
	// Language: Sprache der Oberfläche, "de" oder "en" ("" = wie das System).
	// Ordnernamen hängen nicht davon ab.
	Language string `json:"language,omitempty"`
}

// Werte für NoEventGrouping.
const (
	GroupByMonth = "month"
	GroupByDay   = "day"
)

// Werte für Layout: die Ordnerebenen über dem Event-/Monatsordner.
const (
	LayoutCameraYear = "camera-year" // Fujifilm X-T2\2024\…
	LayoutYearCamera = "year-camera" // 2024\Fujifilm X-T2\…
	LayoutYear       = "year"        // 2024\…
	LayoutYearMonth  = "year-month"  // 2024\2024-07\…
)

// DayFolders: Tage ohne Event bekommen je einen eigenen Ordner ("2024-07-13")
// statt eines Monatsordners. Bei Jahr\Monat immer – ein Monatsordner im
// Monatsordner wäre doppelt.
func (c Config) DayFolders() bool {
	return c.NoEventGrouping == GroupByDay || c.Layout == LayoutYearMonth
}

// Default liefert sinnvolle Startwerte.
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
		// Keine Kameras vorgegeben: Der Nutzer wählt seine eigenen aus. Vorgaben
		// hier kämen nach dem Löschen wieder, weil json.Unmarshal in eine
		// bestehende Map hineinmischt, statt sie zu ersetzen.
		Cameras: map[string]string{},
		// An: Ältere Einstellungsdateien ohne "nasSync" behalten den NAS-Abgleich,
		// weil Load sie über diese Standardwerte liest.
		NASSync: true,
	}
}

// Store kapselt Config + Dateipfad und schützt beides mit einem Mutex,
// weil HTTP-Handler in Go parallel (in eigenen Goroutines) laufen.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

// Load liest die Datei; fehlt sie, werden Standardwerte verwendet.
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

// Get gibt eine Kopie der aktuellen Einstellungen zurück.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.cfg
	c.Cameras = maps.Clone(s.cfg.Cameras) // eine Map ist ein Verweis – ohne Kopie teilten sich alle Aufrufer dieselbe
	return c
}

// Save übernimmt neue Einstellungen und schreibt sie atomar
// (erst in eine Temp-Datei, dann umbenennen – so bleibt nie eine halbe Datei liegen).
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

// CameraName wendet das Mapping an; unbekannte Modelle bleiben unverändert.
func (c Config) CameraName(model string) string {
	if model == "" {
		return "Unbekannt"
	}
	if n, ok := c.Cameras[model]; ok && n != "" {
		return n
	}
	return model
}
