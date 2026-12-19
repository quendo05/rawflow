package archive

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
)

// ProtocolFile ist das Sync-Protokoll. Es liegt wie die Import-Historie neben
// der Config und ist per .gitignore aus dem Repo ausgeschlossen.
const ProtocolFile = "rawflow.sync.json"

// Synced ist eine Datei, die der Sync aufs NAS gebracht (oder dort als gleich
// vorgefunden) hat – so, wie sie lokal war.
type Synced struct {
	Path string    `json:"path"` // relativ zum NAS-Ordner, wie lokal geschrieben
	Size int64     `json:"size"`
	Time time.Time `json:"time"`
	Hash string    `json:"sha256"`
	// Freed: Lokal freigegeben ("Lokal Platz schaffen") – liegt nur noch auf dem
	// NAS. Solche Dateien schlägt der Abgleich nie zum Löschen vor und verschiebt
	// sie nie, auch wenn ihr Ordner lokal wieder auftaucht (neuer Import in dasselbe
	// Event, ein paar Fotos zurückgeholt). Ein neuer Eintrag (Sync) setzt es zurück.
	Freed bool `json:"freed,omitempty"`
}

// protocolPair: alles, was zwischen einem Arbeitsordner (Kennung, siehe
// importer.FolderIDFile) und einem NAS-Ordner gesynct wurde. Wechselt einer der
// beiden, gilt ein anderes Paar – das alte sagt über die neuen Ordner nichts.
type protocolPair struct {
	WorkDir string `json:"workDir"`
	NAS     string `json:"nas"`
	// WorkPath: Pfad des Arbeitsordners beim letzten Sync. Die Kennung reist mit,
	// wenn jemand den Ordner kopiert – ein alter Klon sähe sonst alles Neuere als
	// "lokal gelöscht". Leer bei Protokollen von vor Phase 5.
	WorkPath string `json:"workPath,omitempty"`
	// Renamed: NAS-Fotoordner, die der Sync wegen einer lokalen Umbenennung
	// verschoben hat (alter Name klein → neuer Name). Damit bleiben Reste im
	// alten Ordner Lösch-Vorschläge, auch wenn nichts mehr zu verschieben ist.
	Renamed map[string]string `json:"renamed,omitempty"`
	Files   []Synced          `json:"files"` // nur in der Datei; im Speicher steht alles in byPath
	byPath  map[string]Synced // Pfad klein → Eintrag (schnell bei vielen Dateien)
}

// Protocol merkt sich, was der Sync aufs NAS gebracht hat. Damit darf er dort
// verschieben (Phase 4) und später löschen (Phase 5) – aber nur, was er selbst
// gebracht hat. Was sonst auf dem NAS liegt, fasst er nie an.
//
// Der Mutex schützt die Liste: Der Sync (Goroutine) trägt ein, während
// HTTP-Handler für die Vorschau lesen.
type Protocol struct {
	mu     sync.Mutex
	saveMu sync.Mutex
	path   string
	pairs  []*protocolPair
}

type protocolData struct {
	Version int             `json:"version"`
	Pairs   []*protocolPair `json:"pairs"`
}

// LoadProtocol liest das Protokoll. Fehlt die Datei, startet es leer. Ist sie
// kaputt, wird sie zur Seite gelegt (*.kaputt) – wie bei der Historie. Dann
// verschiebt der Sync nichts, bis er die Dateien neu eingetragen hat.
func LoadProtocol(path string) (*Protocol, error) {
	p := &Protocol{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		// Nicht lesbar (z. B. gesperrt): nicht speichern, sonst überschriebe das
		// leere Protokoll das echte. Bis zum Neustart wird nichts eingetragen.
		p.path = ""
		return p, i18n.Errorf("Sync-Protokoll lesen: %w", err)
	}
	var d protocolData
	if err := json.Unmarshal(data, &d); err != nil {
		bad := path + ".kaputt"
		_ = os.Rename(path, bad)
		return p, i18n.Errorf("Sync-Protokoll war beschädigt, beiseitegelegt als %s: %w", bad, err)
	}
	for _, pr := range d.Pairs {
		pr.byPath = make(map[string]Synced, len(pr.Files))
		for _, f := range pr.Files {
			pr.byPath[strings.ToLower(f.Path)] = f
		}
		pr.Files = nil
	}
	p.pairs = d.Pairs
	return p, nil
}

// pair liefert das Paar für Arbeitsordner-Kennung + NAS-Ordner, mit create auch
// neu angelegt (sonst nil). Der NAS-Ordner zählt ohne Groß/Klein, wie unter Windows.
func (p *Protocol) pair(workID, nasDir string, create bool) *protocolPair {
	nasDir = filepath.Clean(nasDir)
	for _, pr := range p.pairs {
		if pr.WorkDir == workID && strings.EqualFold(pr.NAS, nasDir) {
			return pr
		}
	}
	if !create {
		return nil
	}
	pr := &protocolPair{WorkDir: workID, NAS: nasDir, byPath: map[string]Synced{}}
	p.pairs = append(p.pairs, pr)
	return pr
}

// Files liefert eine Kopie der gesyncten Dateien, Schlüssel ist der Pfad klein
// geschrieben (wie im Abgleich). Ohne Kennung oder ohne Protokoll: leer.
func (p *Protocol) Files(workID, nasDir string) map[string]Synced {
	m := map[string]Synced{}
	if p == nil || workID == "" {
		return m
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if pr := p.pair(workID, nasDir, false); pr != nil {
		maps.Copy(m, pr.byPath)
	}
	return m
}

// Record trägt Dateien ein (oder ersetzt ihren Eintrag), die jetzt so auf dem NAS liegen.
func (p *Protocol) Record(workID, nasDir string, files ...Synced) {
	p.change(workID, nasDir, files, nil)
}

// Forget streicht Pfade, die auf dem NAS nicht mehr so liegen (z. B. die alte
// Stelle nach einer Verschiebung).
func (p *Protocol) Forget(workID, nasDir string, paths ...string) {
	p.change(workID, nasDir, nil, paths)
}

func (p *Protocol) change(workID, nasDir string, add []Synced, drop []string) {
	if p == nil || workID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	pr := p.pair(workID, nasDir, true)
	for _, d := range drop {
		delete(pr.byPath, strings.ToLower(d))
	}
	for _, f := range add {
		pr.byPath[strings.ToLower(f.Path)] = f // ersetzt einen alten Eintrag
	}
}

// Persistent: Das Protokoll wird gespeichert. Ließ es sich beim Start nicht
// lesen, lebt es nur im Speicher (siehe LoadProtocol).
func (p *Protocol) Persistent() bool { return p != nil && p.path != "" }

// SetFreed setzt oder nimmt die Markierung "lokal freigegeben" (Synced.Freed).
func (p *Protocol) SetFreed(workID, nasDir string, freed bool, paths ...string) {
	if p == nil || workID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	pr := p.pair(workID, nasDir, false)
	if pr == nil {
		return
	}
	for _, path := range paths {
		if s, ok := pr.byPath[strings.ToLower(path)]; ok {
			s.Freed = freed
			pr.byPath[strings.ToLower(path)] = s
		}
	}
}

// anyFreed: Wurde aus diesem Paar schon etwas lokal freigegeben?
func (p *Protocol) anyFreed(workID, nasDir string) bool {
	if p == nil || workID == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if pr := p.pair(workID, nasDir, false); pr != nil {
		for _, s := range pr.byPath {
			if s.Freed {
				return true
			}
		}
	}
	return false
}

// WorkPath liefert den Pfad des Arbeitsordners beim letzten Sync ("" = unbekannt).
func (p *Protocol) WorkPath(workID, nasDir string) string {
	if p == nil || workID == "" {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if pr := p.pair(workID, nasDir, false); pr != nil {
		return pr.WorkPath
	}
	return ""
}

// SetWorkPath merkt sich, mit welchem Arbeitsordner gerade gesynct wird.
func (p *Protocol) SetWorkPath(workID, nasDir, path string) {
	if p == nil || workID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pair(workID, nasDir, true).WorkPath = path
}

// Renames liefert eine Kopie der gemerkten Umbenennungen (siehe protocolPair.Renamed).
func (p *Protocol) Renames(workID, nasDir string) map[string]string {
	m := map[string]string{}
	if p == nil || workID == "" {
		return m
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if pr := p.pair(workID, nasDir, false); pr != nil {
		maps.Copy(m, pr.Renamed)
	}
	return m
}

// RecordRename merkt sich, dass der NAS-Ordner from lokal jetzt to heißt.
func (p *Protocol) RecordRename(workID, nasDir, from, to string) {
	if p == nil || workID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	pr := p.pair(workID, nasDir, true)
	if pr.Renamed == nil {
		pr.Renamed = map[string]string{}
	}
	pr.Renamed[strings.ToLower(from)] = to
}

// Save schreibt das Protokoll sicher (importer.WriteFileAtomic).
func (p *Protocol) Save() error {
	if p == nil || p.path == "" {
		return nil
	}
	p.saveMu.Lock()
	defer p.saveMu.Unlock()
	p.mu.Lock()
	// Sortiert speichern, damit die Datei stabil bleibt und sich gut vergleichen lässt.
	out := make([]*protocolPair, len(p.pairs))
	for i, pr := range p.pairs {
		out[i] = &protocolPair{WorkDir: pr.WorkDir, NAS: pr.NAS, WorkPath: pr.WorkPath, Renamed: maps.Clone(pr.Renamed), Files: slices.SortedFunc(maps.Values(pr.byPath),
			func(a, b Synced) int { return strings.Compare(a.Path, b.Path) })}
	}
	p.mu.Unlock()
	data, err := json.MarshalIndent(protocolData{Version: 1, Pairs: out}, "", " ")
	if err != nil {
		return err
	}
	return importer.WriteFileAtomic(p.path, data)
}
