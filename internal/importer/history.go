package importer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/i18n"
)

// HistoryFile ist der Dateiname der Import-Historie. Sie liegt immer neben der
// Config und ist wie diese per .gitignore aus dem Repo ausgeschlossen.
const HistoryFile = "rawflow.history.json"

// historyMaxAge: Ein Eintrag, der so lange auf keiner eingelesenen Karte mehr
// gesehen wurde, fliegt raus – z. B. weil die Karte formatiert wurde und
// rawflow ihre neue Seriennummer nicht mit der alten verbinden kann.
const historyMaxAge = 183 * 24 * time.Hour // ~6 Monate

// HistoryEntry ist eine Datei, die rawflow schon einmal importiert hat.
// Gespeichert wird nur das Nötigste zum Wiedererkennen – keine Pfade oder Eventnamen.
type HistoryEntry struct {
	Name string    `json:"name"`
	Size int64     `json:"size"`
	Time time.Time `json:"time"` // Änderungsdatum auf der Karte
	// Card: Seriennummer + Pfad der Quelle, von der die Datei zuletzt kam (leer = unbekannt).
	Card string    `json:"card,omitempty"`
	Seen time.Time `json:"seen"` // zuletzt auf einer eingelesenen Karte gesehen
	// WorkDir: Kennung des Arbeitsordners (FolderIDFile), in den die Datei kam.
	// Leer bei Einträgen von vor dieser Kennung – siehe AdoptLegacy.
	WorkDir string `json:"workDir,omitempty"`
}

// History merkt sich alle importierten Dateien. Damit erkennt rawflow Fotos, die
// lokal gelöscht wurden (Ausschuss), aber noch auf der Karte liegen – sie würden
// sonst beim nächsten Einlesen wieder als neu gelten.
//
// Der Mutex schützt die Liste, weil der Import (Goroutine) einträgt, während
// HTTP-Handler lesen.
type History struct {
	mu      sync.Mutex
	saveMu  sync.Mutex // nur ein Save zur Zeit, sonst schreiben zwei in dieselbe Temp-Datei
	path    string
	entries map[string][]HistoryEntry // fileKey → Einträge (Name + Größe können mehrfach vorkommen)
}

// LoadHistory liest die Historie. Fehlt die Datei, startet sie leer. Ist sie
// kaputt, wird sie zur Seite gelegt (*.kaputt) statt überschrieben, und es gibt
// einen Fehler zum Anzeigen – rawflow läuft trotzdem mit leerer Historie weiter.
func LoadHistory(path string) (*History, error) {
	h := &History{path: path, entries: map[string][]HistoryEntry{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		// Nicht lesbar (z. B. gesperrt): nicht speichern, sonst überschriebe die
		// leere Historie die echte.
		h.path = ""
		return h, i18n.Errorf("Import-Historie lesen: %w", err)
	}
	var list []HistoryEntry
	if err := json.Unmarshal(data, &list); err != nil {
		bad := path + ".kaputt"
		_ = os.Rename(path, bad)
		return h, i18n.Errorf("Import-Historie war beschädigt, beiseitegelegt als %s: %w", bad, err)
	}
	for _, e := range list {
		k := fileKey(e.Name, e.Size)
		h.entries[k] = append(h.entries[k], e)
	}
	return h, nil
}

// find liefert den Index des passenden Eintrags oder -1.
// Passt, wenn Name + Größe gleich sind, die Zeit stimmt (sameTime) und die
// Datei in den Arbeitsordner workDir importiert wurde.
func (h *History) find(k string, t time.Time, workDir string) int {
	for i, e := range h.entries[k] {
		if sameTime(e.Time, t) && e.WorkDir == workDir {
			return i
		}
	}
	return -1
}

// Has meldet, ob die Datei schon einmal in den Arbeitsordner mit der Kennung
// workDir importiert wurde. Ohne Kennung (neuer Ordner) gilt nichts als
// importiert. Eine nil-History ist leer.
func (h *History) Has(it Item, workDir string) bool {
	if h == nil || workDir == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.find(fileKey(it.Name, it.Size), it.ModTime, workDir) >= 0
}

// AdoptLegacy ordnet Einträge ohne Arbeitsordner-Kennung (von vor ihrer
// Einführung) dem Arbeitsordner workDir zu und legt dessen Kennung dafür an.
// Einmalig nach dem Update: Die alten Imports gingen in den damals eingestellten
// Ordner. Nur wenn dort schon etwas liegt und er noch keine Kennung hat – fehlt
// die Platte, ist der Ordner leer (also wohl nicht der alte) oder hat er schon
// eine Kennung (also von dieser Version neu angelegt), werden die alten Einträge
// nicht übernommen. Sie zählen dann nirgends (Gelöschtes käme höchstens wieder
// als neu – die sichere Richtung), bis Add sie einzeln einem Ordner zuordnet, in
// dem die Datei gefunden wird, oder sie verfallen (Sync).
// Liefert, wie viele Einträge zugeordnet wurden.
func (h *History) AdoptLegacy(workDir string) (int, error) {
	if h == nil || workDir == "" {
		return 0, nil
	}
	// Ohne alte Einträge nichts tun – sonst bekäme jeder Ordner beim Start
	// ungefragt eine Kennung.
	if h.adopt("") == 0 {
		return 0, nil
	}
	entries, err := os.ReadDir(workDir)
	if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.IsDir() }) {
		return 0, nil
	}
	if _, err := os.Lstat(filepath.Join(workDir, FolderIDFile)); err == nil {
		return 0, nil
	}
	id, err := EnsureFolderID(workDir)
	if err != nil {
		return 0, err
	}
	return h.adopt(id), h.Save()
}

// adopt trägt id bei allen Einträgen ohne Kennung ein und liefert, wie viele es
// waren. Mit id "" zählt es nur.
func (h *History) adopt(id string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, l := range h.entries {
		for i := range l {
			if l[i].WorkDir == "" {
				l[i].WorkDir = id
				n++
			}
		}
	}
	return n
}

// Add trägt Dateien ein (oder frischt sie auf), die gerade auf der Karte card
// liegen und im Arbeitsordner mit der Kennung workDir sind.
func (h *History) Add(workDir, card string, now time.Time, items ...Item) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries == nil { // auch eine leere History{} ist benutzbar
		h.entries = map[string][]HistoryEntry{}
	}
	for _, it := range items {
		k := fileKey(it.Name, it.Size)
		i := h.find(k, it.ModTime, workDir)
		if i < 0 && workDir != "" {
			// Alter Eintrag ohne Kennung: Die Datei liegt nachweislich in diesem
			// Ordner, also gehört er hierher – statt einen zweiten anzulegen.
			if i = h.find(k, it.ModTime, ""); i >= 0 {
				h.entries[k][i].WorkDir = workDir
			}
		}
		if i >= 0 {
			h.entries[k][i].Card, h.entries[k][i].Seen = card, now
			continue
		}
		h.entries[k] = append(h.entries[k], HistoryEntry{Name: it.Name, Size: it.Size, Time: it.ModTime.UTC(), Card: card, Seen: now, WorkDir: workDir})
	}
}

// Sync gleicht die Historie mit dem Inhalt der eingelesenen Karte ab:
//   - Einträge, die auf der Karte liegen, gelten als gesehen (die 6 Monate starten neu).
//   - Einträge von genau dieser Karte, die nicht mehr drauf sind, fliegen sofort raus:
//     Die Fotos wurden in der Kamera gelöscht, es gibt nichts mehr zu verhindern.
//     Einträge anderer Karten bleiben unberührt.
//   - Einträge, die seit historyMaxAge nirgends gesehen wurden, fliegen auch raus.
//
// Ist card leer (unbekannte Karte, z. B. unter macOS), entfällt die zweite Regel.
func (h *History) Sync(card string, onCard []Item, now time.Time) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	present := map[string][]time.Time{}
	for _, it := range onCard {
		k := fileKey(it.Name, it.Size)
		present[k] = append(present[k], it.ModTime)
	}
	onThisCard := func(k string, e HistoryEntry) bool {
		return slices.ContainsFunc(present[k], func(t time.Time) bool { return sameTime(e.Time, t) })
	}
	for k, list := range h.entries {
		kept := list[:0] // filtert an Ort und Stelle, ohne neue Liste
		for _, e := range list {
			switch {
			case onThisCard(k, e):
				e.Card, e.Seen = card, now
			case card != "" && e.Card == card, now.Sub(e.Seen) > historyMaxAge:
				continue // von dieser Karte verschwunden oder zu lange nicht gesehen
			}
			kept = append(kept, e)
		}
		if len(kept) == 0 {
			delete(h.entries, k)
		} else {
			h.entries[k] = kept
		}
	}
}

// Len liefert die Anzahl der Einträge.
func (h *History) Len() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, l := range h.entries {
		n += len(l)
	}
	return n
}

// Save schreibt die Historie sicher (WriteFileAtomic).
func (h *History) Save() error {
	if h == nil || h.path == "" {
		return nil
	}
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	h.mu.Lock()
	list := make([]HistoryEntry, 0, len(h.entries))
	for _, l := range h.entries {
		list = append(list, l...)
	}
	h.mu.Unlock()
	// Sortiert speichern, damit die Datei stabil bleibt und sich gut vergleichen lässt.
	slices.SortFunc(list, func(a, b HistoryEntry) int {
		if c := a.Time.Compare(b.Time); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.WorkDir, b.WorkDir)
	})
	data, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(h.path, data)
}

// WriteFileAtomic schreibt erst in eine Temp-Datei und benennt sie dann um.
// Bricht das Schreiben mittendrin ab, bleibt die alte Datei heil.
func WriteFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
