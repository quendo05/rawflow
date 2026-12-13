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
	"time"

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
	Orientation  int       `json:"orientation,omitempty"` // EXIF-Drehung für die Vorschau
	Dest         string    `json:"dest"`
	Status       Status    `json:"status"`
	// Folder ist der Event-/Monatsordner relativ zum Arbeitsordner, also der
	// Ordner über RAW/Video/Export (z. B. "Fujifilm X-T2\2024\2024-07-13 Italien").
	// Die UI baut daraus den Explorer-Baum.
	Folder       string `json:"folder"`
	FolderExists bool   `json:"folderExists"` // Ordner gibt es schon am Ziel
	Event        string `json:"event"`

	ModTime  time.Time `json:"-"` // Änderungsdatum auf der Karte, zum Wiedererkennen
	Verify   bool      `json:"-"` // Duplikat nur über Name + Größe erkannt → Import prüft per Hash
	Fallback string    `json:"-"` // Ziel, falls die Hash-Prüfung einen Unterschied findet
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
		// Ein bestehender Event-Ordner gehört fest in sein Jahr.
		if isEventFolderName(name) && name[:4] != y {
			return fmt.Errorf("Der %s passt nicht in %q – das Event liegt in %s", fmtDate(it.Date), name, name[:4])
		}
		if prev, ok := years[name]; ok && prev != y {
			return fmt.Errorf("Event %q geht über den Jahreswechsel (%s/%s) – bitte pro Jahr ein eigenes Event", name, prev, y)
		}
		years[name] = y
	}
	return nil
}

// fmtDate: "2024-07-13" → "13.07.2024" für Fehlermeldungen.
func fmtDate(d string) string {
	if len(d) != 10 {
		return d
	}
	return d[8:10] + "." + d[5:7] + "." + d[:4]
}

// Plan ist das Ergebnis von Scan + Zielberechnung.
type Plan struct {
	Items []Item `json:"items"`
	New   int    `json:"new"`
	Dupes int    `json:"dupes"`
	Bytes int64  `json:"bytes"` // Bytes, die tatsächlich kopiert werden
	Root  string `json:"root"`  // Arbeitsordner (Wurzel des Baums)
	// ExportDirs werden nach dem Import leer angelegt (falls in den Einstellungen aktiviert).
	ExportDirs []string `json:"exportDirs"`
	// Existing sind die Event-Ordner, die im Arbeitsordner schon liegen (Ziele im Baum).
	Existing []ExistingEvent `json:"existing"`
	// Suggest: Datum → bestehendes Event, in dessen Zeitraum ein Tag ohne Event fällt.
	Suggest map[string]string `json:"suggest"`
	// ScanID setzt der Server: gehört zu den Vorschaubild-Adressen (/api/thumb?scan=…).
	ScanID int `json:"scanId"`
}

// subDir hängt einen Unterordner an (RAW, Video, Export). Leerer Name = kein Unterordner.
func subDir(dir, name string) string {
	if s := sanitize(name); s != "" {
		return filepath.Join(dir, s)
	}
	return dir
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
			ModTime:      fi.ModTime(),
			Orientation:  m.Orientation,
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

// eventStarts ermittelt für jeden Eventnamen den ersten Tag auf der Karte.
// Nur der Starttag kommt in den Ordnernamen: Er bleibt richtig, auch wenn
// später noch Fotos dazukommen, und der Ordner muss nie umbenannt werden.
func eventStarts(items []Item, events map[string]string) map[string]string {
	r := map[string]string{}
	for _, it := range items {
		name := strings.TrimSpace(events[it.Date])
		if name == "" {
			continue
		}
		// Datumsstrings im Format YYYY-MM-DD lassen sich direkt als Text vergleichen.
		if cur, ok := r[name]; !ok || it.Date < cur {
			r[name] = it.Date
		}
	}
	return r
}

// parentFolder liefert die Ebenen über dem Event-/Monatsordner, z. B. "Fujifilm X-T2\2024".
func parentFolder(cfg config.Config, camera, year string) string {
	return RenderTemplate(strings.Join(cfg.Levels(), `\`), camera, FolderDate{Year: year}, "")
}

// folderFor entscheidet den Event-/Monatsordner eines Items (relativ zum Arbeitsordner).
func folderFor(it Item, event string, starts map[string]string, cfg config.Config) string {
	var year, name string
	switch {
	case event == "":
		fd := MonthDate(it.Date)
		if cfg.NoEventGrouping == config.GroupByDay {
			fd = DayDate(it.Date)
		}
		year, name = fd.Year, fd.Label
	case isEventFolderName(event):
		// bestehender Event-Ordner (oder ein Name, der schon ein Datum trägt): unverändert übernehmen
		year, name = event[:4], event
	default:
		start := starts[event]
		year, name = DayDate(start).Year, start+" "+event
	}
	return filepath.Join(parentFolder(cfg, it.Camera, year), sanitize(name))
}

// eventOf liefert den Event-Schlüssel eines Ordners ("…\2024-07-13 Japan" → "2024-07-13 Japan"),
// leer bei Monats-/Tagesordnern.
func eventOf(folder string) string {
	if base := filepath.Base(folder); isEventFolderName(base) {
		return base
	}
	return ""
}

// BuildPlan berechnet für jedes Item den Zielpfad. events: Datum → Eventname.
//
//   - Schon importierte Fotos werden über Name + Größe + Datum wiedererkannt,
//     egal in welchem Ordner sie liegen. Sie bleiben, wo sie sind: kein zweites
//     Kopieren, kein Verschieben (das würde Lightroom-Kataloge kaputt machen).
//   - Neue Fotos eines Tages, der schon teilweise importiert ist, kommen in
//     denselben Ordner wie die alten – außer der Tag bekommt ein Event.
//   - Mehrere Tage mit gleichem Eventnamen landen in einem gemeinsamen Ordner.
//     Ein Name, der schon wie ein Ordner aussieht ("2024-07-13 Japan"), zeigt
//     auf einen bestehenden Event-Ordner.
func BuildPlan(items []Item, cfg config.Config, events map[string]string) Plan {
	p := Plan{Items: make([]Item, len(items)), Root: cfg.WorkDir}

	// 1. Kamera und Elternordner jedes Items, damit wir wissen, welche Teile
	//    des Arbeitsordners wir lesen müssen.
	parentOf := map[string][]string{} // Datum → Elternordner, in denen dieser Tag landen würde
	var parents []string
	for i, it := range items {
		it.Camera = cfg.CameraName(it.Model)
		if len(it.Date) == 10 {
			pf := parentFolder(cfg, it.Camera, it.Date[:4])
			if !contains(parentOf[it.Date], pf) {
				parentOf[it.Date] = append(parentOf[it.Date], pf)
			}
			if !contains(parents, pf) {
				parents = append(parents, pf)
			}
		}
		p.Items[i] = it
	}
	idx := scanWorkDir(cfg.WorkDir, parents, cfg.ExportFolder)
	p.Existing = idx.events

	// 2. Was ist schon importiert? Daraus ergibt sich pro Tag ein fester Ordner.
	type match struct {
		kf       knownFile
		sure, ok bool
	}
	found := make([]match, len(items))
	votes := map[string]map[string]int{} // Datum → Ordner → Anzahl importierter Fotos
	for i, it := range p.Items {
		kf, sure, ok := findImported(it, idx.files)
		found[i] = match{kf, sure, ok}
		if ok {
			if votes[it.Date] == nil {
				votes[it.Date] = map[string]int{}
			}
			votes[it.Date][kf.folder]++
		}
	}
	home := map[string]string{} // Datum → Ordner, in dem der Tag schon liegt
	for d, v := range votes {
		home[d] = mostCommon(v)
	}

	// 3. Ziel für jedes Item.
	starts := eventStarts(items, events)
	taken := map[string]bool{}        // innerhalb dieses Imports vergebene Zielpfade
	folderExists := map[string]bool{} // Cache, damit nicht jede Datei ein os.Stat auslöst
	exportDirs := map[string]bool{}
	for i, it := range p.Items {
		event := strings.TrimSpace(events[it.Date])
		switch {
		case event != "":
			it.Folder = folderFor(it, event, starts, cfg)
		case home[it.Date] != "":
			it.Folder = home[it.Date]
			event = eventOf(it.Folder)
		default:
			it.Folder = folderFor(it, "", starts, cfg)
		}
		eventDir := filepath.Join(cfg.WorkDir, it.Folder)
		dir := subDir(eventDir, cfg.PhotoFolder)
		if it.Kind == meta.KindVideo && cfg.VideoFolder != "" {
			dir = subDir(eventDir, cfg.VideoFolder)
		}
		dest := filepath.Join(dir, it.Name)

		if m := found[i]; m.ok {
			// Schon importiert: bleibt, wo es liegt.
			it.Status = StatusDuplicate
			it.Folder, it.Event, it.FolderExists = m.kf.folder, eventOf(m.kf.folder), true
			it.Dest = m.kf.path
			if !m.sure {
				// Nur Name + Größe passen – der Import prüft per Hash und kopiert sonst hierhin.
				it.Verify, it.Fallback = true, dest
			}
			p.Dupes++
			p.Items[i] = it
			continue
		}

		it.Event = event
		exists, ok := folderExists[it.Folder]
		if !ok {
			_, err := os.Stat(eventDir)
			exists = err == nil
			folderExists[it.Folder] = exists
		}
		it.FolderExists = exists
		if cfg.ExportFolder != "" {
			exportDirs[subDir(eventDir, cfg.ExportFolder)] = true
		}
		it.Status = StatusNew
		if _, err := os.Stat(dest); err == nil || taken[dest] {
			// gleicher Name, anderer Inhalt – oder zwei gleichnamige Dateien auf der Karte
			it.Status = StatusConflict
			dest = uniqueName(dest, taken)
		}
		taken[dest] = true
		it.Dest = dest
		p.New++
		p.Bytes += it.Size
		p.Items[i] = it
	}
	for d := range exportDirs {
		p.ExportDirs = append(p.ExportDirs, d)
	}
	sort.Strings(p.ExportDirs)
	p.Suggest = suggestEvents(p.Items, parentOf, p.Existing, events, home)
	return p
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
