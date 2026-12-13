// Package importer scannt eine Quelle (SD-Karte), plant die Zielpfade und
// kopiert die Dateien mit Prüfsummen-Verifikation.
//
// Der Ablauf ist bewusst zweistufig: Scan+Plan ist rein lesend und liefert
// die Vorschau für die UI; erst Run schreibt etwas. So kann der Nutzer
// vorher sehen, was wohin geht.
package importer

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/meta"
)

// Status einer geplanten Datei.
type Status string

const (
	StatusNew       Status = "neu"
	StatusDuplicate Status = "vorhanden" // gleicher Name + gleiche Größe am Ziel
	StatusConflict  Status = "konflikt"  // gleicher Name, andere Größe → bekommt Suffix
)

// Item ist eine Datei auf der Karte samt geplantem Ziel.
type Item struct {
	Src          string    `json:"src"`
	Name         string    `json:"name"`
	Size         int64     `json:"size"`
	Kind         meta.Kind `json:"kind"`
	Model        string    `json:"model"`
	Camera       string    `json:"camera"`
	Date         string    `json:"date"` // YYYY-MM-DD, Gruppierungsschlüssel
	DateFromFile bool      `json:"dateFromFile"`
	Dest         string    `json:"dest"`
	Status       Status    `json:"status"`
	// Folder ist der Event-/Monatsordner relativ zum Arbeitsordner, also der
	// Ordner über RAW/Video/Export (z. B. "Fujifilm X-T2\2024\2024-07-13 Italien").
	// Die UI baut daraus den Explorer-Baum.
	Folder       string `json:"folder"`
	FolderExists bool   `json:"folderExists"` // Ordner gibt es schon am Ziel
	Event        string `json:"event"`
}

// ValidateEvents prüft, dass kein Event über eine Jahresgrenze geht –
// sonst wäre unklar, in welchen Jahresordner es gehört.
func ValidateEvents(items []Item, events map[string]string) error {
	years := map[string]string{} // Event → Jahr
	for _, it := range items {
		name := strings.TrimSpace(events[it.Date])
		if name == "" || len(it.Date) < 4 {
			continue
		}
		y := it.Date[:4]
		if prev, ok := years[name]; ok && prev != y {
			return fmt.Errorf("Event %q geht über den Jahreswechsel (%s/%s) – bitte pro Jahr ein eigenes Event", name, prev, y)
		}
		years[name] = y
	}
	return nil
}

// Group fasst Items eines Tages zusammen (für die Event-Eingabe in der UI).
type Group struct {
	Date    string   `json:"date"`
	Event   string   `json:"event"`
	Cameras []string `json:"cameras"`
	Count   int      `json:"count"`
	Bytes   int64    `json:"bytes"`
	Folder  string   `json:"folder"` // Beispiel-Zielordner
}

// Plan ist das Ergebnis von Scan + Zielberechnung.
type Plan struct {
	Items  []Item  `json:"items"`
	Groups []Group `json:"groups"`
	New    int     `json:"new"`
	Dupes  int     `json:"dupes"`
	Bytes  int64   `json:"bytes"` // Bytes, die tatsächlich kopiert werden
	Root   string  `json:"root"`  // Arbeitsordner (Wurzel des Baums)
	// ExportDirs werden nach dem Import leer angelegt (falls in den Einstellungen aktiviert).
	ExportDirs []string `json:"exportDirs"`
}

// siblingDir liefert einen Ordner neben dir, z. B. ...\Event\RAW → ...\Event\Video.
func siblingDir(dir, name string) string {
	return filepath.Join(filepath.Dir(dir), name)
}

// Scan liest alle unterstützten Dateien unter source samt Metadaten.
// Das ist der langsame Teil (jede Datei wird geöffnet), daher getrennt von BuildPlan.
func Scan(source string, cfg config.Config) ([]Item, error) {
	var items []Item
	// filepath.WalkDir ruft die übergebene Funktion für jeden Eintrag auf.
	// Funktionen sind in Go "first-class": man kann sie als Wert übergeben.
	err := filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unlesbare Ordner überspringen statt abzubrechen
		}
		if d.IsDir() {
			n := d.Name()
			if path != source && (strings.HasPrefix(n, ".") || strings.EqualFold(n, "System Volume Information")) {
				return filepath.SkipDir
			}
			return nil
		}
		kind := meta.KindOf(path)
		if kind == meta.KindOther || strings.HasPrefix(d.Name(), "._") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		m, err := meta.Read(path)
		if err != nil {
			return nil
		}
		items = append(items, Item{
			Src:          path,
			Name:         d.Name(),
			Size:         fi.Size(),
			Kind:         kind,
			Model:        m.Model,
			Date:         m.Taken.Format("2006-01-02"),
			DateFromFile: m.DateFromFile,
		})
		return nil
	})
	fillMissingModels(items)
	sort.Slice(items, func(i, j int) bool { return items[i].Src < items[j].Src })
	return items, err
}

// fillMissingModels: Videos haben oft kein lesbares Kameramodell. Wir nehmen
// das häufigste Modell vom selben Tag, sonst das häufigste der ganzen Karte.
func fillMissingModels(items []Item) {
	byDay := map[string]map[string]int{}
	all := map[string]int{}
	for _, it := range items {
		if it.Model == "" {
			continue
		}
		if byDay[it.Date] == nil {
			byDay[it.Date] = map[string]int{}
		}
		byDay[it.Date][it.Model]++
		all[it.Model]++
	}
	for i := range items { // per Index, damit wir das Original ändern, nicht eine Kopie
		if items[i].Model == "" {
			if m := mostCommon(byDay[items[i].Date]); m != "" {
				items[i].Model = m
			} else {
				items[i].Model = mostCommon(all)
			}
		}
	}
}

func mostCommon(m map[string]int) string {
	best, n := "", 0
	for k, v := range m {
		if v > n || (v == n && k < best) {
			best, n = k, v
		}
	}
	return best
}

// eventRanges ermittelt für jeden Eventnamen den ersten und letzten Tag –
// aus den Tagen, die auf der Karte tatsächlich vorkommen.
func eventRanges(items []Item, events map[string]string) map[string][2]string {
	r := map[string][2]string{}
	for _, it := range items {
		name := strings.TrimSpace(events[it.Date])
		if name == "" {
			continue
		}
		cur, ok := r[name]
		if !ok {
			cur = [2]string{it.Date, it.Date}
		}
		// Datumsstrings im Format YYYY-MM-DD lassen sich direkt als Text vergleichen.
		if it.Date < cur[0] {
			cur[0] = it.Date
		}
		if it.Date > cur[1] {
			cur[1] = it.Date
		}
		r[name] = cur
	}
	return r
}

// folderDate entscheidet, welches Datum im Ordnernamen landet.
func folderDate(it Item, event string, ranges map[string][2]string, cfg config.Config) FolderDate {
	if event != "" {
		rg := ranges[event]
		return RangeDate(rg[0], rg[1])
	}
	if cfg.NoEventGrouping == config.GroupByDay {
		return DayDate(it.Date)
	}
	return MonthDate(it.Date)
}

// BuildPlan berechnet für jedes Item den Zielpfad. events: Datum → Eventname.
// Mehrere Tage mit gleichem Eventnamen landen in einem gemeinsamen Ordner.
func BuildPlan(items []Item, cfg config.Config, events map[string]string) Plan {
	p := Plan{Items: make([]Item, len(items)), Root: cfg.WorkDir}
	groups := map[string]*Group{}
	taken := map[string]bool{} // innerhalb dieses Imports vergebene Zielpfade
	exportDirs := map[string]bool{}
	ranges := eventRanges(items, events)
	folderExists := map[string]bool{} // Cache, damit nicht jede Datei ein os.Stat auslöst

	for i, it := range items {
		it.Camera = cfg.CameraName(it.Model)
		event := strings.TrimSpace(events[it.Date])
		fd := folderDate(it, event, ranges, cfg)
		rel := RenderTemplate(cfg.Template, it.Camera, fd, event)
		photoDir := filepath.Join(cfg.WorkDir, rel)
		it.Folder = filepath.Dir(rel)
		it.Event = event
		exists, ok := folderExists[it.Folder]
		if !ok {
			_, err := os.Stat(filepath.Join(cfg.WorkDir, it.Folder))
			exists = err == nil
			folderExists[it.Folder] = exists
		}
		it.FolderExists = exists
		dir := photoDir
		if it.Kind == meta.KindVideo && cfg.VideoFolder != "" {
			dir = siblingDir(photoDir, sanitize(cfg.VideoFolder))
		}
		if cfg.ExportFolder != "" {
			exportDirs[siblingDir(photoDir, sanitize(cfg.ExportFolder))] = true
		}
		dest := filepath.Join(dir, it.Name)
		it.Status = StatusNew

		if st, err := os.Stat(dest); err == nil {
			if st.Size() == it.Size {
				it.Status = StatusDuplicate
			} else {
				it.Status = StatusConflict
				dest = uniqueName(dest, taken)
			}
		} else if taken[dest] {
			// zwei Dateien gleichen Namens auf der Karte (z. B. zwei Ordner 100_FUJI/101_FUJI)
			it.Status = StatusConflict
			dest = uniqueName(dest, taken)
		}
		taken[dest] = true
		it.Dest = dest

		g := groups[it.Date]
		if g == nil {
			g = &Group{Date: it.Date, Event: events[it.Date], Folder: photoDir}
			groups[it.Date] = g
		}
		g.Count++
		g.Bytes += it.Size
		if !contains(g.Cameras, it.Camera) {
			g.Cameras = append(g.Cameras, it.Camera)
		}
		if it.Status == StatusDuplicate {
			p.Dupes++
		} else {
			p.New++
			p.Bytes += it.Size
		}
		p.Items[i] = it
	}
	for _, g := range groups {
		p.Groups = append(p.Groups, *g)
	}
	sort.Slice(p.Groups, func(i, j int) bool { return p.Groups[i].Date < p.Groups[j].Date })
	for d := range exportDirs {
		p.ExportDirs = append(p.ExportDirs, d)
	}
	sort.Strings(p.ExportDirs)
	return p
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// uniqueName hängt _1, _2, … an, bis der Name weder existiert noch vergeben ist.
func uniqueName(dest string, taken map[string]bool) string {
	ext := filepath.Ext(dest)
	base := strings.TrimSuffix(dest, ext)
	for i := 1; ; i++ {
		c := base + "_" + strconv.Itoa(i) + ext
		if _, err := os.Stat(c); err != nil && !taken[c] {
			return c
		}
	}
}
