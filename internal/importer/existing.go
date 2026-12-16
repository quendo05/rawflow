package importer

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/meta"
)

// ExistingEvent ist ein Event-Ordner, der im Arbeitsordner schon existiert –
// z. B. von einem früheren Import. Die UI zeigt ihn im Baum als Ziel an,
// damit man neue Tage nachträglich in ein bestehendes Event legen kann.
type ExistingEvent struct {
	Folder string `json:"folder"` // relativ zum Arbeitsordner
	// Event ist der volle Ordnername ("2024-07-13 Japan - Tokyo"). Er dient in
	// der events-Map als Schlüssel: Tage mit diesem Wert landen genau in diesem Ordner.
	Event string `json:"event"`
	First string `json:"first"` // ältestes Foto im Ordner (YYYY-MM-DD), leer wenn leer
	Last  string `json:"last"`  // neuestes Foto im Ordner
	Files int    `json:"files"` // Anzahl Fotos/Videos im Ordner
	// NAS: Der Ordner liegt nur auf dem NAS, nicht im Arbeitsordner. Ein Import
	// legt ihn lokal unter demselben Pfad an – so passt er später beim Sync.
	NAS bool `json:"nas,omitempty"`
}

// ScanEvents liest die Event-Ordner unter den Elternordnern in root – etwa dem
// NAS-Ordner, der wie der Arbeitsordner aufgebaut ist. Gelesen werden nur
// Ordner- und Dateinamen, Größen und Datum, keine Fotos. Fehlende Ordner zählen
// als leer; ob root überhaupt erreichbar ist, prüft der Aufrufer.
//
// Nur Event-Ordner werden gelesen, Monatsordner ("2024-07") nicht: Übers Netz
// kostet jede Datei eine Anfrage, und Monatsordner sind keine Ziele im Baum.
func ScanEvents(root string, parents []string, exportFolder string) []ExistingEvent {
	var out []ExistingEvent
	discard := map[string][]knownFile{} // indexFolder füllt ihn; vom NAS brauchen wir nur den Zeitraum
	for _, parent := range parents {
		entries, err := os.ReadDir(filepath.Join(root, parent))
		if err != nil {
			continue // Ordner gibt es (noch) nicht
		}
		for _, e := range entries {
			if !e.IsDir() || !isEventFolderName(e.Name()) {
				continue
			}
			folder := filepath.Join(parent, e.Name())
			first, last, n := indexFolder(filepath.Join(root, folder), folder, exportFolder, discard)
			clear(discard)
			out = append(out, ExistingEvent{Folder: folder, Event: e.Name(), First: first, Last: last, Files: n})
		}
	}
	slices.SortFunc(out, func(a, b ExistingEvent) int { return strings.Compare(a.Folder, b.Folder) })
	return out
}

// mergeEvents nimmt Event-Ordner vom NAS zu den lokalen dazu. Gibt es einen
// Ordner auf beiden Seiten, bleibt er ein Eintrag, nur sein Zeitraum wächst:
// Lokal liegt manchmal nur ein Teil (der Rest schon freigegeben).
func mergeEvents(local, nas []ExistingEvent) []ExistingEvent {
	out := slices.Clone(local)
	for _, n := range nas {
		i := slices.IndexFunc(out, func(l ExistingEvent) bool { return strings.EqualFold(l.Folder, n.Folder) })
		if i < 0 {
			n.NAS = true
			out = append(out, n)
			continue
		}
		l := &out[i]
		if n.First != "" && (l.First == "" || n.First < l.First) {
			l.First = n.First
		}
		if n.Last > l.Last {
			l.Last = n.Last
		}
	}
	slices.SortFunc(out, func(a, b ExistingEvent) int { return strings.Compare(a.Folder, b.Folder) })
	return out
}

// Event-Ordner beginnen immer mit dem Starttag: "2024-07-13 Japan - Tokyo".
// Auch ältere Ordner mit Zeitraum ("2024-07-13 bis 07-15 Italien") passen.
var reEventFolder = regexp.MustCompile(`^(\d{4})-\d{2}-\d{2} \S`)

// isEventFolderName meldet, ob ein Name schon wie ein fertiger Event-Ordner aussieht.
// So ein Name wird unverändert übernommen, statt noch ein Datum davorzusetzen.
func isEventFolderName(name string) bool {
	return reEventFolder.MatchString(name)
}

// knownFile ist eine Datei, die schon im Arbeitsordner liegt.
type knownFile struct {
	path    string // absoluter Pfad
	folder  string // Event-/Monatsordner relativ zum Arbeitsordner
	size    int64
	modTime time.Time // rawflow setzt es beim Kopieren auf das Original
}

// fileKey: Dateiname (ohne Groß/Klein) + Größe – der Schlüssel der Import-Historie.
func fileKey(name string, size int64) string {
	return strings.ToLower(name) + "|" + strconv.FormatInt(size, 10)
}

// reCopySuffix: "_1", "_2", … – so heißen Kopien, die rawflow bei einem
// Namenskonflikt anlegt (uniqueName).
var reCopySuffix = regexp.MustCompile(`.+(_\d+)$`)

// nameKeys liefert die Namen, unter denen eine Datei im Index steht: ihr eigener
// und – bei "DSCF0001_1.RAF" – zusätzlich der Name auf der Karte ("dscf0001.raf").
// Ein falscher Zweitname ("IMG_1234.CR3" → "img.cr3") schadet nicht: Ob es
// wirklich dasselbe Foto ist, entscheidet findImported.
func nameKeys(name string) []string {
	name = strings.ToLower(name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if m := reCopySuffix.FindStringSubmatchIndex(base); m != nil {
		return []string{name, base[:m[2]] + ext}
	}
	return []string{name}
}

// workDirIndex ist das, was rawflow über den Arbeitsordner weiß.
type workDirIndex struct {
	events []ExistingEvent
	files  map[string][]knownFile // Dateiname (klein) → Fundstellen, siehe nameKeys
}

// scanWorkDir liest die Ordner unter den angegebenen Elternordnern
// (z. B. "Fujifilm X-T2\2024"): welche Event-Ordner es gibt und welche Dateien
// schon importiert sind. Gelesen werden nur Namen, Größen und Datum, keine
// Inhalte – deshalb ist das auch bei tausenden Fotos schnell.
//
// parents sind die Ordner, in die diese Karte importiert: Ihre Event-Ordner
// werden Ziele im Baum. others werden nur nach schon importierten Dateien
// durchsucht – etwa der Ordner einer Kamera, die inzwischen anders heißt.
func scanWorkDir(workDir string, parents, others []string, exportFolder string) workDirIndex {
	idx := workDirIndex{files: map[string][]knownFile{}}
	for _, parent := range slices.Concat(parents, others) {
		entries, err := os.ReadDir(filepath.Join(workDir, parent))
		if err != nil {
			continue // Ordner gibt es noch nicht – nichts zu erkennen
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			folder := filepath.Join(parent, e.Name())
			first, last, n := indexFolder(filepath.Join(workDir, folder), folder, exportFolder, idx.files)
			if isEventFolderName(e.Name()) && slices.Contains(parents, parent) {
				idx.events = append(idx.events, ExistingEvent{Folder: folder, Event: e.Name(), First: first, Last: last, Files: n})
			}
		}
	}
	slices.SortFunc(idx.events, func(a, b ExistingEvent) int { return strings.Compare(a.Folder, b.Folder) })
	return idx
}

// allParents liefert alle Elternordner der angegebenen Jahre, egal unter welchem
// Kameranamen: "*\2024" bzw. "2024\*". So bleibt ein schon importiertes Foto
// "vorhanden", auch wenn seine Kamera umbenannt oder entfernt wurde. Ordner, die
// in parents schon vorkommen, fehlen (Windows: ohne Groß-/Kleinschreibung).
func allParents(cfg config.Config, years, parents []string) []string {
	var r []string
	add := func(p string) {
		if !slices.ContainsFunc(parents, func(q string) bool { return strings.EqualFold(p, q) }) {
			r = append(r, p)
		}
	}
	dirs := func(dir string) []string {
		var names []string
		entries, _ := os.ReadDir(dir) // fehlt der Ordner, gibt es dort auch nichts wiederzuerkennen
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		return names
	}
	switch cfg.Layout {
	case config.LayoutYear:
		// keine Kameraebene – parents enthält schon alle Jahre
	case config.LayoutYearMonth:
		for _, y := range years {
			for _, m := range dirs(filepath.Join(cfg.WorkDir, y)) {
				add(filepath.Join(y, m))
			}
		}
	case config.LayoutYearCamera:
		for _, y := range years {
			for _, cam := range dirs(filepath.Join(cfg.WorkDir, y)) {
				add(filepath.Join(y, cam))
			}
		}
	default:
		cams := dirs(cfg.WorkDir)
		for _, y := range years {
			for _, cam := range cams {
				add(filepath.Join(cam, y))
			}
		}
	}
	return r
}

// cameraFolderOf liefert den Kameraordner aus einem Ordner wie
// "Fujifilm X-T2\2024\2024-07" (leer beim Layout ohne Kameraebene).
func cameraFolderOf(folder string, cfg config.Config) string {
	parts := strings.Split(folder, string(filepath.Separator))
	switch {
	case cfg.Layout == config.LayoutYear, cfg.Layout == config.LayoutYearMonth:
		return ""
	case cfg.Layout == config.LayoutYearCamera:
		if len(parts) > 1 {
			return parts[1]
		}
		return ""
	default:
		return parts[0]
	}
}

// indexFolder nimmt alle Fotos/Videos eines Event-/Monatsordners in den Index
// auf und liefert ältestes und neuestes Datum. Der Export-Ordner zählt nicht
// mit – Exporte entstehen erst später und sind keine Originale von der Karte.
// Der Zeitraum kommt aus RAWs und Videos: In JPGs schreibt Lightroom, dann wäre
// ihr Datum der Tag der Bearbeitung. Nur ohne RAWs und Videos zählen die JPGs.
func indexFolder(dir, folder, exportFolder string, files map[string][]knownFile) (first, last string, n int) {
	var originals, all span
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path == dir {
				return nil
			}
			// nur eine Ebene tief (RAW\, Video\) und nie in den Export-Ordner
			rel, _ := filepath.Rel(dir, path)
			if strings.ContainsRune(rel, filepath.Separator) || (exportFolder != "" && strings.EqualFold(d.Name(), exportFolder)) {
				return filepath.SkipDir
			}
			return nil
		}
		if meta.KindOf(path) == meta.KindOther {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		t := info.ModTime()
		kf := knownFile{path: path, folder: folder, size: info.Size(), modTime: t}
		for _, k := range nameKeys(d.Name()) {
			files[k] = append(files[k], kf)
		}
		all.add(t)
		if k := meta.KindOf(path); k == meta.KindRAW || k == meta.KindVideo {
			originals.add(t)
		}
		n++
		return nil
	})
	if n == 0 {
		return "", "", 0
	}
	s := originals
	if s.lo.IsZero() {
		s = all
	}
	return s.lo.Format("2006-01-02"), s.hi.Format("2006-01-02"), n
}

// span ist ein Zeitraum von lo bis hi; der Nullwert ist leer.
type span struct{ lo, hi time.Time }

func (s *span) add(t time.Time) {
	if s.lo.IsZero() || t.Before(s.lo) {
		s.lo = t
	}
	if t.After(s.hi) {
		s.hi = t
	}
}

// sameTime vergleicht Änderungszeiten auf 2 s genau: FAT/exFAT-Karten speichern
// nur gerade Sekunden, die Kopie auf NTFS ist genauer.
func sameTime(a, b time.Time) bool { return a.Sub(b).Abs() < 2*time.Second }

// match ist das Ergebnis von findImported.
type match struct {
	kf     knownFile
	ok     bool // schon importiert (oder zumindest gleicher Name + gleiche Größe)
	sure   bool // sicher dasselbe Foto; sonst prüft der Import per Hash nach
	edited bool // dasselbe Foto, aber seit dem Import verändert (z. B. Lightroom)
}

// findImported sucht eine Datei von der Karte im Arbeitsordner. Kandidaten sind
// alle Dateien mit demselben Namen, dann entscheidet in dieser Reihenfolge:
//
//  1. Größe und Änderungsdatum gleich (siehe sameTime): dasselbe Foto.
//  2. Aufnahmezeit (EXIF, auf die Sekunde) und Kamera gleich: dasselbe Foto,
//     nur bearbeitet – Lightroom schreibt Metadaten in JPGs, dann ändern sich
//     Größe und Datum. Andere Aufnahmezeit: ein anderes Foto, denn nach DSCF9999
//     fängt die Kamera wieder bei DSCF0001 an.
//  3. Ohne EXIF (z. B. HEIF, MTS) bleibt nur gleiche Größe: Der Import prüft per Hash.
//     Ein bearbeitetes Foto ohne EXIF wird nicht erkannt – das nehmen wir hin.
//
// Die EXIF-Köpfe werden nur gelesen, wenn Schritt 1 nichts findet (mc cacht sie).
func findImported(it Item, files map[string][]knownFile, mc *MetaCache) match {
	cands := files[strings.ToLower(it.Name)]
	for _, c := range cands {
		if c.size == it.Size && sameTime(c.modTime, it.ModTime) {
			return match{kf: c, ok: true, sure: true}
		}
	}
	if !it.DateFromFile {
		decided := len(cands) > 0
		for _, c := range cands {
			m, ok := mc.read(c)
			if !ok {
				decided = false // ohne EXIF entscheidet Schritt 3
				continue
			}
			if m.Taken.Equal(it.Taken) && sameModel(m.Model, it.Model) {
				return match{kf: c, ok: true, sure: true, edited: true}
			}
		}
		if decided {
			return match{} // alle Kandidaten sind andere Fotos
		}
	}
	for _, c := range cands {
		if c.size == it.Size {
			return match{kf: c, ok: true}
		}
	}
	return match{}
}

// sameModel: Videos haben oft kein Modell (Scan ergänzt es vom selben Tag) – dann zählt es nicht.
func sameModel(a, b string) bool { return a == "" || b == "" || a == b }

// suggestEvents schlägt für Tage ohne Event ein bestehendes Event vor, wenn
// der Tag im Zeitraum dieses Events liegt (erstes bis letztes Foto) – z. B.
// weil die Karte noch nicht formatiert war oder ein Tag vergessen wurde.
// Tage, die schon (teilweise) importiert sind, haben ihren Ordner bereits (home).
//
// Ein Ordner, der nur auf dem NAS liegt, kommt nur für Tage mit neuen Fotos
// (newDays) in Frage: Stünden dort bloß lokal gelöschte Fotos, sähe es aus, als
// wären sie auf dem NAS gelöscht worden – sie bleiben im Monatsordner.
func suggestEvents(items []Item, parentOf map[string][]string, existing []ExistingEvent, events map[string]string, home, newDays map[string]bool) map[string]string {
	out := map[string]string{}
	for _, it := range items {
		if strings.TrimSpace(events[it.Date]) != "" || home[it.Date] || out[it.Date] != "" {
			continue
		}
		for _, ex := range existing {
			if ex.First == "" || it.Date < ex.First || it.Date > ex.Last || (ex.NAS && !newDays[it.Date]) {
				continue
			}
			// nur Events im passenden Elternordner (gleiche Kamera/gleiches Jahr)
			if slices.Contains(parentOf[it.Date], filepath.Dir(ex.Folder)) {
				out[it.Date] = ex.Event
				break
			}
		}
	}
	return out
}

// MetaCache merkt sich Aufnahmezeit und Kamera von Dateien im Arbeitsordner.
// BuildPlan läuft bei jedem Ziehen in der Oberfläche neu; ohne Cache würden die
// Dateiköpfe jedes Mal neu gelesen (später auch übers Netzwerk vom NAS).
// Ein Eintrag gilt, solange Größe und Änderungsdatum gleich bleiben. Gelesen wird
// nur bei Namensgleichheit (findImported), der Cache bleibt also klein.
// Der Nullwert ist benutzbar, nil liest ohne Cache.
type MetaCache struct {
	mu sync.Mutex
	m  map[string]cachedMeta
	// readFile liest die Metadaten; nil = meta.Read. Tests setzen es.
	readFile func(path string) (meta.Info, error)
}

type cachedMeta struct {
	size int64
	mod  time.Time
	info meta.Info
	ok   bool
}

// read liefert die Metadaten von f; ok ist false, wenn die Datei keine
// Aufnahmezeit enthält (oder nicht lesbar ist).
func (c *MetaCache) read(f knownFile) (meta.Info, bool) {
	readFile := meta.Read
	if c != nil && c.readFile != nil {
		readFile = c.readFile
	}
	load := func() (meta.Info, bool) {
		info, err := readFile(f.path)
		return info, err == nil && !info.DateFromFile
	}
	if c == nil {
		return load()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, hit := c.m[f.path]; hit && e.size == f.size && e.mod.Equal(f.modTime) {
		return e.info, e.ok
	}
	info, ok := load()
	if c.m == nil {
		c.m = map[string]cachedMeta{}
	}
	c.m[f.path] = cachedMeta{size: f.size, mod: f.modTime, info: info, ok: ok}
	return info, ok
}
