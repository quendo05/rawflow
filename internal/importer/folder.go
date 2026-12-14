package importer

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/quendo05/rawflow/internal/config"
)

// parentFolder liefert die Ebenen über dem Event-/Monatsordner, z. B. "Fujifilm X-T2\2024".
func parentFolder(cfg config.Config, camera, year string) string {
	camera = sanitize(camera)
	switch cfg.Layout {
	case config.LayoutYearCamera:
		return filepath.Join(year, camera)
	case config.LayoutYear:
		return year
	default:
		return filepath.Join(camera, year)
	}
}

// Parents liefert die Elternordner (z. B. "Fujifilm X-T2\2024"), in die
// diese Items importiert würden – dort liegen ihre möglichen Event-Ordner.
func Parents(items []Item, cfg config.Config) []string {
	var out []string
	for _, it := range items {
		if len(it.Date) != 10 {
			continue
		}
		if pf := parentFolder(cfg, cfg.CameraName(it.Model), it.Date[:4]); !slices.Contains(out, pf) {
			out = append(out, pf)
		}
	}
	return out
}

// folderFor entscheidet den Event-/Monatsordner eines Items (relativ zum Arbeitsordner).
//
//	ohne Event:             "2024-07" (oder "2024-07-13" bei Tagesordnern)
//	bestehender Ordner:     "2024-07-13 Japan" – unverändert übernommen
//	neues Event:            Starttag + Name, z. B. "2024-07-13 Japan"
func folderFor(it Item, event string, starts map[string]string, cfg config.Config) string {
	var day, name string
	switch {
	case event == "":
		day, name = it.Date, it.Date
		if cfg.NoEventGrouping != config.GroupByDay && len(name) == 10 {
			name = name[:7]
		}
	case isEventFolderName(event):
		day, name = event, event
	default:
		day = starts[event]
		name = day + " " + event
	}
	return filepath.Join(parentFolder(cfg, it.Camera, yearOf(day)), sanitize(name))
}

// yearOf: "2024-07-13" → "2024".
func yearOf(date string) string {
	if len(date) < 4 {
		return ""
	}
	return date[:4]
}

// eventOf liefert den Event-Schlüssel eines Ordners ("…\2024-07-13 Japan" → "2024-07-13 Japan"),
// leer bei Monats-/Tagesordnern.
func eventOf(folder string) string {
	if base := filepath.Base(folder); isEventFolderName(base) {
		return base
	}
	return ""
}

// CameraFolder ist der Ordnername, unter dem Fotos eines Kameramodells landen.
func CameraFolder(cfg config.Config, model string) string {
	return sanitize(cfg.CameraName(model))
}

// subDir hängt einen Unterordner an (RAW, Video, Export). Leerer Name = kein Unterordner.
func subDir(dir, name string) string {
	if s := sanitize(name); s != "" {
		return filepath.Join(dir, s)
	}
	return dir
}

// sanitize entfernt Zeichen, die in Windows-Dateinamen verboten sind (auch \ und /,
// damit ein Eventname keine Unterordner erzeugt), und räumt Leerzeichen am Rand auf.
func sanitize(s string) string {
	s = strings.Map(func(c rune) rune {
		if strings.ContainsRune(`<>:"|?*\/`, c) || c < 32 {
			return '_'
		}
		return c
	}, s)
	s = strings.Join(strings.Fields(s), " ") // Mehrfach-Leerzeichen zusammenfassen
	return strings.Trim(s, " -_.")
}
