package importer

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

// parentFolder returns the levels above the event/month folder, e.g.
// "Fujifilm X-T2\2024" – for the day date ("2024-07-13").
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

// Parents returns the parent folders (e.g. "Fujifilm X-T2\2024") into which
// these items would be imported – that's where their possible event folders are.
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

// parentsOf: the parent folders in which an event for the day date can lie.
// For Year\Month also the previous month: an event that began on July 30 lies in the
// July folder – it should appear as a destination for photos from August 2 too. Only
// within the same year: an event never ends in the next year (see ValidateEvents).
func parentsOf(cfg config.Config, camera, date string) []string {
	out := []string{parentFolder(cfg, camera, date)}
	if cfg.Layout == config.LayoutYearMonth {
		if t, err := time.Parse("2006-01-02", date); err == nil && t.Month() > time.January {
			out = append(out, parentFolder(cfg, camera, t.AddDate(0, 0, -t.Day()).Format("2006-01-02")))
		}
	}
	return out
}

// folderFor decides the event/month folder of an item (relative to the working folder).
//
//	without event:          "2024-07" (or "2024-07-13" for day folders)
//	existing folder:        "2024-07-13 Japan" – taken over unchanged
//	new event:              start day + name, e.g. "2024-07-13 Japan"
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

// eventOf returns the event key of a folder ("…\2024-07-13 Japan" → "2024-07-13 Japan"),
// empty for month/day folders.
func eventOf(folder string) string {
	if base := filepath.Base(folder); isEventFolderName(base) {
		return base
	}
	return ""
}

// CameraFolder is the folder name under which photos of a camera model end up.
func CameraFolder(cfg config.Config, model string) string {
	return sanitize(cfg.CameraName(model))
}

// subDir appends a subfolder (RAW, Video, Export). Empty name = no subfolder.
func subDir(dir, name string) string {
	if s := sanitize(name); s != "" {
		return filepath.Join(dir, s)
	}
	return dir
}

// sanitize removes characters that are forbidden in Windows file names (including \ and /,
// so an event name doesn't create subfolders), and trims whitespace at the edges.
func sanitize(s string) string {
	s = strings.Map(func(c rune) rune {
		if strings.ContainsRune(`<>:"|?*\/`, c) || c < 32 {
			return '_'
		}
		return c
	}, s)
	s = strings.Join(strings.Fields(s), " ") // collapse multiple spaces
	return strings.Trim(s, " -_.")
}
