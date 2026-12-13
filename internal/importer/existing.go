package importer

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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

// scanExisting liest die Event-Ordner unter den angegebenen Elternordnern
// (z. B. "Fujifilm X-T2\2024"). Nur die Ebenen, die für die aktuelle Karte
// relevant sind, damit das auch bei großen Archiven schnell bleibt.
func scanExisting(workDir string, parents []string, exportFolder string) []ExistingEvent {
	var out []ExistingEvent
	for _, parent := range parents {
		entries, err := os.ReadDir(filepath.Join(workDir, parent))
		if err != nil {
			continue // Ordner gibt es noch nicht – nichts zu erkennen
		}
		for _, e := range entries {
			if !e.IsDir() || !isEventFolderName(e.Name()) {
				continue
			}
			ex := ExistingEvent{Folder: filepath.Join(parent, e.Name()), Event: e.Name()}
			ex.First, ex.Last, ex.Files = folderDates(filepath.Join(workDir, ex.Folder), exportFolder)
			out = append(out, ex)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Folder < out[j].Folder })
	return out
}

// folderDates ermittelt ältestes und neuestes Foto im Ordner. Statt jede Datei
// per EXIF zu öffnen, nehmen wir das Änderungsdatum: rawflow setzt es beim
// Kopieren auf das Original, es entspricht also der Aufnahmezeit. Der
// Export-Ordner zählt nicht mit – Exporte entstehen ja erst später.
func folderDates(dir, exportFolder string) (first, last string, n int) {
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

// suggestEvents schlägt für Tage ohne Event ein bestehendes Event vor, wenn
// der Tag im Zeitraum dieses Events liegt (erstes bis letztes Foto) – z. B.
// weil die Karte noch nicht formatiert war oder ein Tag vergessen wurde.
func suggestEvents(items []Item, parentOf map[string][]string, existing []ExistingEvent, events map[string]string) map[string]string {
	out := map[string]string{}
	for _, it := range items {
		if strings.TrimSpace(events[it.Date]) != "" || out[it.Date] != "" {
			continue
		}
		for _, ex := range existing {
			if ex.First == "" || it.Date < ex.First || it.Date > ex.Last {
				continue
			}
			// nur Events im passenden Elternordner (gleiche Kamera/gleiches Jahr)
			if contains(parentOf[it.Date], filepath.Dir(ex.Folder)) {
				out[it.Date] = ex.Event
				break
			}
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
