package importer

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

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
	path    string    // absoluter Pfad
	folder  string    // Event-/Monatsordner relativ zum Arbeitsordner
	modTime time.Time // rawflow setzt es beim Kopieren auf das Original
}

// fileKey: Dateiname (ohne Groß/Klein) + Größe. Darüber werden Fotos
// wiedererkannt – egal, in welchem Ordner sie inzwischen liegen.
func fileKey(name string, size int64) string {
	return strings.ToLower(name) + "|" + strconv.FormatInt(size, 10)
}

// workDirIndex ist das, was rawflow über den Arbeitsordner weiß.
type workDirIndex struct {
	events []ExistingEvent
	files  map[string][]knownFile // fileKey → Fundstellen
}

// scanWorkDir liest die Ordner unter den angegebenen Elternordnern
// (z. B. "Fujifilm X-T2\2024"): welche Event-Ordner es gibt und welche Dateien
// schon importiert sind. Gelesen werden nur Namen, Größen und Datum, keine
// Inhalte – deshalb ist das auch bei tausenden Fotos schnell.
func scanWorkDir(workDir string, parents []string, exportFolder string) workDirIndex {
	idx := workDirIndex{files: map[string][]knownFile{}}
	for _, parent := range parents {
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
			if isEventFolderName(e.Name()) {
				idx.events = append(idx.events, ExistingEvent{Folder: folder, Event: e.Name(), First: first, Last: last, Files: n})
			}
		}
	}
	slices.SortFunc(idx.events, func(a, b ExistingEvent) int { return strings.Compare(a.Folder, b.Folder) })
	return idx
}

// indexFolder nimmt alle Fotos/Videos eines Event-/Monatsordners in den Index
// auf und liefert ältestes und neuestes Datum. Der Export-Ordner zählt nicht
// mit – Exporte entstehen erst später und sind keine Originale von der Karte.
func indexFolder(dir, folder, exportFolder string, files map[string][]knownFile) (first, last string, n int) {
	var lo, hi time.Time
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
		k := fileKey(d.Name(), info.Size())
		files[k] = append(files[k], knownFile{path: path, folder: folder, modTime: t})
		if lo.IsZero() || t.Before(lo) {
			lo = t
		}
		if t.After(hi) {
			hi = t
		}
		n++
		return nil
	})
	if n == 0 {
		return "", "", 0
	}
	return lo.Format("2006-01-02"), hi.Format("2006-01-02"), n
}

// sameTime vergleicht Änderungszeiten auf 2 s genau: FAT/exFAT-Karten speichern
// nur gerade Sekunden, die Kopie auf NTFS ist genauer.
func sameTime(a, b time.Time) bool { return a.Sub(b).Abs() < 2*time.Second }

// findImported sucht eine Datei von der Karte im Index. sure ist true, wenn
// auch das Datum passt (siehe sameTime). Passen nur Name und Größe, muss der Import per Hash nachprüfen:
// Nach DSCF9999 fängt die Kamera wieder bei DSCF0001 an, und unkomprimierte
// RAWs sind immer gleich groß.
func findImported(it Item, files map[string][]knownFile) (kf knownFile, sure, ok bool) {
	cands := files[fileKey(it.Name, it.Size)]
	for _, c := range cands {
		if sameTime(c.modTime, it.ModTime) {
			return c, true, true
		}
	}
	if len(cands) > 0 {
		return cands[0], false, true
	}
	return knownFile{}, false, false
}

// suggestEvents schlägt für Tage ohne Event ein bestehendes Event vor, wenn
// der Tag im Zeitraum dieses Events liegt (erstes bis letztes Foto) – z. B.
// weil die Karte noch nicht formatiert war oder ein Tag vergessen wurde.
// Tage, die schon (teilweise) importiert sind, haben ihren Ordner bereits (home).
func suggestEvents(items []Item, parentOf map[string][]string, existing []ExistingEvent, events, home map[string]string) map[string]string {
	out := map[string]string{}
	for _, it := range items {
		if strings.TrimSpace(events[it.Date]) != "" || home[it.Date] != "" || out[it.Date] != "" {
			continue
		}
		for _, ex := range existing {
			if ex.First == "" || it.Date < ex.First || it.Date > ex.Last {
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
