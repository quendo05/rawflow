package importer

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

// parentFolder liefert die Ebenen über dem Event-/Monatsordner, z. B.
// "Fujifilm X-T2\2024" – für den Tag date ("2024-07-13").
func parentFolder(cfg config.Config, camera, date string) string {
	camera = sanitize(camera)
	year := yearOf(date)
	switch cfg.Layout {
	case config.LayoutYearCamera:
		return filepath.Join(year, camera)
	case config.LayoutYear:
		return year
	case config.LayoutYearMonth:
		return filepath.Join(year, monthOf(date))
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
		for _, pf := range parentsOf(cfg, cfg.CameraName(it.Model), it.Date) {
			if !slices.Contains(out, pf) {
				out = append(out, pf)
			}
		}
	}
	return out
}

// parentsOf: die Elternordner, in denen ein Event für den Tag date liegen kann.
// Bei Jahr\Monat auch der Vormonat: Ein Event, das am 30. Juli begann, liegt im
// Juli-Ordner – auch für Fotos vom 2. August soll es als Ziel erscheinen. Nur
// im selben Jahr: Ein Event endet nie im nächsten Jahr (siehe ValidateEvents).
func parentsOf(cfg config.Config, camera, date string) []string {
	out := []string{parentFolder(cfg, camera, date)}
	if cfg.Layout == config.LayoutYearMonth {
		if t, err := time.Parse("2006-01-02", date); err == nil && t.Month() > time.January {
			out = append(out, parentFolder(cfg, camera, t.AddDate(0, 0, -t.Day()).Format("2006-01-02")))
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
		if !cfg.DayFolders() && len(name) == 10 {
			name = name[:7]
		}
	case isEventFolderName(event):
		day, name = event, event
	default:
		day = starts[event]
		name = day + " " + event
	}
	return filepath.Join(parentFolder(cfg, it.Camera, day), sanitize(name))
}

// yearOf: "2024-07-13" → "2024".
func yearOf(date string) string {
	if len(date) < 4 {
		return ""
	}
	return date[:4]
}

// monthOf: "2024-07-13" → "2024-07".
func monthOf(date string) string {
	if len(date) < 7 {
		return ""
	}
	return date[:7]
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
