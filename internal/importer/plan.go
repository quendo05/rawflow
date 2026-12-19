// Package importer scannt eine Quelle (SD-Karte), plant die Zielpfade und
// kopiert die Dateien mit Prüfsummen-Verifikation.
//
// Der Ablauf ist bewusst zweistufig: Scan+Plan ist rein lesend und liefert
// die Vorschau für die UI; erst Start schreibt etwas. So kann der Nutzer
// vorher sehen, was wohin geht.
package importer

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/meta"
)

// Status einer geplanten Datei.
type Status string

const (
	StatusNew       Status = "neu"
	StatusDuplicate Status = "vorhanden"    // gleicher Name + gleiche Größe am Ziel
	StatusConflict  Status = "konflikt"     // gleicher Name, andere Größe → bekommt Suffix
	StatusSkipped   Status = "übersprungen" // Tag bewusst ausgelassen, bleibt nur auf der Karte
	// StatusDeleted: schon einmal importiert, inzwischen lokal gelöscht (Ausschuss).
	// Wird nur auf ausdrücklichen Wunsch (Options.Restore) nochmal importiert.
	StatusDeleted Status = "gelöscht"
)

// copied meldet, ob der Import eine Datei mit diesem Status anfasst. Eine Liste
// dessen, was angefasst wird – so wird ein neuer Status nie aus Versehen kopiert.
// Vorhandene prüft der Import nur nach, wenn bloß Name + Größe passen (Item.Verify).
func (s Status) copied() bool {
	switch s {
	case StatusNew, StatusConflict, StatusDuplicate:
		return true
	}
	return false
}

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
	// Reimport: laut Historie schon einmal importiert und lokal gelöscht, wird
	// aber auf Wunsch (Options.Restore/RestoreFiles) nochmal kopiert.
	Reimport bool `json:"reimport,omitempty"`

	// Edited: schon importiert, aber seitdem verändert (z. B. in Lightroom). Bleibt unangetastet.
	Edited bool `json:"edited,omitempty"`

	ModTime  time.Time `json:"-"` // Änderungsdatum auf der Karte, zum Wiedererkennen
	Taken    time.Time `json:"-"` // Aufnahmezeit (EXIF), zum Wiedererkennen bearbeiteter Fotos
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
			return i18n.Errorf("Der %s passt nicht in %q – das Event liegt in %s", fmtDate(it.Date), name, name[:4])
		}
		if prev, ok := years[name]; ok && prev != y {
			return i18n.Errorf("Event %q geht über den Jahreswechsel (%s/%s) – bitte pro Jahr ein eigenes Event", name, prev, y)
		}
		years[name] = y
	}
	return nil
}

// fmtDate: "2024-07-13" → "13.07.2024" für Fehlermeldungen.
func fmtDate(d string) string {
	if len(d) != 10 || i18n.Current() == i18n.English {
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
	// Skipped: neue Dateien auf übersprungenen Tagen – sie werden nicht kopiert.
	Skipped int `json:"skipped"`
	// Deleted: früher importierte, lokal gelöschte Dateien – werden nicht kopiert.
	Deleted int    `json:"deleted"`
	Root    string `json:"root"` // Arbeitsordner (Wurzel des Baums)
	// ExportDirs werden nach dem Import leer angelegt (falls in den Einstellungen aktiviert).
	ExportDirs []string `json:"exportDirs"`
	// Existing sind die Event-Ordner, die im Arbeitsordner schon liegen (Ziele im Baum).
	Existing []ExistingEvent `json:"existing"`
	// Suggest: Datum → bestehendes Event, in dessen Zeitraum ein Tag ohne Event fällt.
	Suggest map[string]string `json:"suggest"`
	// ScanID setzt der Server: gehört zu den Vorschaubild-Adressen (/api/thumb?scan=…).
	ScanID int `json:"scanId"`
	// Unreadable setzt er nach dem Scan: so viele Dateien/Ordner der Karte waren nicht lesbar.
	Unreadable int `json:"unreadable,omitempty"`
	// UnknownCameras: Modelle mit neuen Dateien, die nicht in den Einstellungen
	// stehen. Solange es welche gibt, wird nicht importiert – erst hinzufügen.
	UnknownCameras []UnknownCamera `json:"unknownCameras,omitempty"`
	// NASError setzt der Server, wenn der NAS-Ordner nicht lesbar war: Dann fehlen
	// dessen Event-Ordner als Ziele.
	NASError string `json:"nasError,omitempty"`
	// NASDir setzt der Server, wenn er die Event-Ordner im NAS-Ordner lesen konnte:
	// Die Oberfläche zeigt dann schwarz auf weiß, mit welchem Ordner abgeglichen wird.
	NASDir string `json:"nasDir,omitempty"`
}

// UnknownCamera ist ein Kameramodell auf der Karte, das der Nutzer noch nicht hinzugefügt hat.
type UnknownCamera struct {
	Model string `json:"model"` // EXIF-Modell
	Name  string `json:"name"`  // Vorschlag für den Ordnernamen
	Files int    `json:"files"` // neue Dateien dieses Modells
}

// Scan liest alle unterstützten Dateien unter source samt Metadaten.
// Das ist der langsame Teil (jede Datei wird geöffnet), daher getrennt von BuildPlan.
// Unlesbare Ordner und Dateien bremsen den Scan nicht, werden aber in unreadable
// gezählt: Dann ist das Bild der Karte unvollständig (siehe History.Sync).
func Scan(source string, cfg config.Config) (items []Item, unreadable int, err error) {
	// filepath.WalkDir ruft die übergebene Funktion für jeden Eintrag auf.
	// Funktionen sind in Go "first-class": man kann sie als Wert übergeben.
	err = filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			unreadable++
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
			unreadable++
			return nil
		}
		m, err := meta.Read(path)
		if err != nil {
			unreadable++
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
			Taken:        m.Taken,
			Orientation:  m.Orientation,
		})
		return nil
	})
	fillMissingModels(items)
	slices.SortFunc(items, func(a, b Item) int { return strings.Compare(a.Src, b.Src) })
	return items, unreadable, err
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
// Übersprungene Tage zählen nicht – sonst trüge der Ordner ein Datum, an dem
// er gar keine Fotos hat. Nur wenn alle Tage eines Events übersprungen sind,
// zählen sie doch (damit der Ordner in der Vorschau trotzdem einen Namen hat).
func eventStarts(items []Item, events map[string]string, skip map[string]bool) map[string]string {
	r := earliest(items, events, skip)
	for name, d := range earliest(items, events, nil) {
		if _, ok := r[name]; !ok {
			r[name] = d
		}
	}
	return r
}

// earliest: erster Tag je Eventname, ohne die Tage in skip.
func earliest(items []Item, events map[string]string, skip map[string]bool) map[string]string {
	r := map[string]string{}
	for _, it := range items {
		name := strings.TrimSpace(events[it.Date])
		if name == "" || skip[it.Date] {
			continue
		}
		// Datumsstrings im Format YYYY-MM-DD lassen sich direkt als Text vergleichen.
		if cur, ok := r[name]; !ok || it.Date < cur {
			r[name] = it.Date
		}
	}
	return r
}

// Options sind die Wünsche aus der Oberfläche für einen Plan. Ein Struct statt
// immer mehr Einzelparametern: Neue Felder brechen keine bestehenden Aufrufe,
// und der Nullwert (Options{}) bedeutet "alles normal".
type Options struct {
	Events  map[string]string // Datum → Eventname
	Skip    map[string]bool   // Tage, die diesmal nicht importiert werden
	Restore map[string]bool   // Tage, deren gelöschte Fotos trotzdem importiert werden
	// RestoreFiles: einzelne gelöschte Dateien (Pfad auf der Karte), die trotzdem kommen.
	RestoreFiles map[string]bool
	History      *History   // nil = keine Historie, nichts gilt als gelöscht
	Meta         *MetaCache // nil = Dateiköpfe im Arbeitsordner ohne Cache lesen
	// NASEvents: Event-Ordner im NAS-Ordner (siehe ScanEvents). Sie werden Ziele
	// im Baum und Vorschläge wie lokale; nil = kein NAS.
	NASEvents []ExistingEvent
}

// BuildPlan berechnet für jedes Item den Zielpfad.
//
//   - Schon importierte Fotos werden über den Namen wiedererkannt (Details in
//     findImported), egal in welchem Ordner sie liegen – auch nach dem Bearbeiten.
//     Sie bleiben, wo sie sind: kein zweites Kopieren, kein Verschieben (das würde
//     Lightroom-Kataloge kaputt machen).
//   - Neue Fotos eines Tages, der schon teilweise importiert ist, kommen in
//     denselben Ordner wie die alten – außer der Tag bekommt ein Event.
//   - Mehrere Tage mit gleichem Eventnamen landen in einem gemeinsamen Ordner.
//     Ein Name, der schon wie ein Ordner aussieht ("2024-07-13 Japan"), zeigt
//     auf einen bestehenden Event-Ordner.
//   - Früher importierte, lokal gelöschte Fotos (laut Historie) werden nicht
//     nochmal kopiert – außer ihr Tag steht in Restore oder die Datei in RestoreFiles.
//   - Neue Dateien auf übersprungenen Tagen bekommen ihren Ordner wie sonst auch
//     (damit die Vorschau gleich bleibt), werden aber nicht kopiert.
func BuildPlan(items []Item, cfg config.Config, opt Options) Plan {
	events, skip := opt.Events, opt.Skip
	p := Plan{Items: make([]Item, len(items)), Root: cfg.WorkDir}

	// 1. Kamera und Elternordner jedes Items, damit wir wissen, welche Teile
	//    des Arbeitsordners wir lesen müssen.
	parentOf := map[string][]string{} // Datum → Elternordner, in denen dieser Tag landen würde
	var parents, years []string
	for i, it := range items {
		it.Camera = cfg.CameraName(it.Model)
		if len(it.Date) == 10 {
			if !slices.Contains(years, it.Date[:4]) {
				years = append(years, it.Date[:4])
			}
			for _, pf := range parentsOf(cfg, it.Camera, it.Date) {
				if !slices.Contains(parentOf[it.Date], pf) {
					parentOf[it.Date] = append(parentOf[it.Date], pf)
				}
				if !slices.Contains(parents, pf) {
					parents = append(parents, pf)
				}
			}
		}
		p.Items[i] = it
	}
	idx := scanWorkDir(cfg.WorkDir, parents, allParents(cfg, years, parents), cfg.ExportFolder)
	folderID := ReadFolderID(cfg.WorkDir) // leer = neuer Ordner, nichts darin gilt als gelöscht
	p.Existing = mergeEvents(idx.events, opt.NASEvents)

	// 2. Was ist schon importiert? Daraus ergibt sich pro Tag ein fester Ordner.
	found := make([]match, len(items))
	// Pro Tag und Kamera: Zwei Kameras am selben Tag liegen in getrennten Kameraordnern.
	dayCam := func(it Item) string { return it.Date + "|" + it.Model }
	votes := map[string]map[string]int{} // Tag+Kamera → Ordner → Anzahl importierter Fotos
	for i, it := range p.Items {
		m := findImported(it, idx.files, opt.Meta)
		found[i] = m
		// Nur sichere Treffer bestimmen den Ordner des Tages: Ein bloß gleicher Name
		// (Zähler übergelaufen) zöge sonst neue Fotos in einen alten Ordner.
		if m.sure {
			if votes[dayCam(it)] == nil {
				votes[dayCam(it)] = map[string]int{}
			}
			votes[dayCam(it)][m.kf.folder]++
		}
	}
	home := map[string]string{}     // Tag+Kamera → Ordner, in dem er schon liegt
	homeDays := map[string]bool{}   // Tage, die schon (teilweise) importiert sind – für suggestEvents
	dayEvent := map[string]string{} // Datum → Event-Ordner, in dem eine andere Kamera den Tag schon hat
	for k, v := range votes {
		home[k] = mostCommon(v)
		day := k[:strings.IndexByte(k, '|')]
		homeDays[day] = true
		// Bei mehreren Events am selben Tag (selten) entscheidet der Name – sonst
		// hinge das Ergebnis von der Reihenfolge der Map ab.
		if ev := eventOf(home[k]); ev != "" && (dayEvent[day] == "" || ev < dayEvent[day]) {
			dayEvent[day] = ev
		}
	}

	// 3. Ziel für jedes Item.
	starts := eventStarts(items, events, skip)
	taken := map[string]bool{}        // innerhalb dieses Imports vergebene Zielpfade
	folderExists := map[string]bool{} // Cache, damit nicht jede Datei ein os.Stat auslöst
	exportDirs := map[string]bool{}
	for i, it := range p.Items {
		event := strings.TrimSpace(events[it.Date])
		switch {
		case event != "":
			it.Folder = folderFor(it, event, starts, cfg)
		case home[dayCam(it)] != "":
			it.Folder = home[dayCam(it)]
			event = eventOf(it.Folder)
		case dayEvent[it.Date] != "":
			// Eine andere Kamera hat den Tag schon in einem Event: dasselbe Event,
			// aber im eigenen Kameraordner (beim Layout "Jahr" ist das derselbe Ordner).
			event = dayEvent[it.Date]
			it.Folder = folderFor(it, event, starts, cfg)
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
			it.Dest, it.Edited = m.kf.path, m.edited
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
		if opt.History.Has(it, folderID) {
			if !opt.Restore[it.Date] && !opt.RestoreFiles[it.Src] {
				it.Status, it.Dest = StatusDeleted, dest
				p.Deleted++
				p.Items[i] = it
				continue
			}
			it.Reimport = true
		}
		if skip[it.Date] {
			it.Status, it.Dest = StatusSkipped, dest
			p.Skipped++
			p.Items[i] = it
			continue
		}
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
	p.ExportDirs = slices.Sorted(maps.Keys(exportDirs))
	p.UnknownCameras = unknownCameras(p.Items, cfg)
	newDays := map[string]bool{} // Tage, an denen (vielleicht) etwas kopiert wird
	for _, it := range p.Items {
		// Verify: nur Name + Größe gleich – ist der Inhalt anders, wird kopiert.
		if it.Status == StatusNew || it.Status == StatusConflict || it.Status == StatusDuplicate && it.Verify {
			newDays[it.Date] = true
		}
	}
	p.Suggest = suggestEvents(p.Items, parentOf, p.Existing, events, homeDays, newDays)
	return p
}

// unknownCameras sammelt die Modelle mit neuen Dateien, die nicht in den
// Einstellungen stehen. Als Ordnername schlägt es vor, wo die Kamera schon
// Fotos hat, sonst den Namen aus der eingebauten Liste. Dateien ganz ohne Modell (kein EXIF auf der ganzen
// Karte) blockieren nicht – für sie gibt es nichts hinzuzufügen.
func unknownCameras(items []Item, cfg config.Config) []UnknownCamera {
	count := map[string]int{}
	where := map[string]map[string]int{} // Modell → Kameraordner, in dem seine Fotos schon liegen
	for _, it := range items {
		if it.Status == StatusDuplicate && !it.Verify && it.Model != "" {
			if f := cameraFolderOf(it.Folder, cfg); f != "" {
				if where[it.Model] == nil {
					where[it.Model] = map[string]int{}
				}
				where[it.Model][f]++
			}
		}
		// Vorhandene zählen nur, wenn der Import sie nachprüft (Verify) – findet er
		// dabei einen Unterschied, kopiert er doch.
		mayCopy := it.Status.copied() && (it.Status != StatusDuplicate || it.Verify)
		if mayCopy && it.Model != "" && !cfg.HasCamera(it.Model) {
			count[it.Model]++
		}
	}
	var r []UnknownCamera
	for _, m := range slices.Sorted(maps.Keys(count)) {
		name := config.SuggestName(m)
		if f := mostCommon(where[m]); f != "" {
			name = f // Ordner, in dem die Fotos dieser Kamera schon liegen – dann bleibt alles beisammen
		}
		r = append(r, UnknownCamera{Model: m, Name: name, Files: count[m]})
	}
	return r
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
