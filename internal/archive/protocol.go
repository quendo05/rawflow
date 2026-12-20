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

// ProtocolFile is the sync log. Like the import history, it sits next to
// the config and is excluded from the repo via .gitignore.
const ProtocolFile = "rawflow.sync.json"

// Synced is a file the sync put on the NAS (or found there as identical)
// – as it was locally.
type Synced struct {
	Path string    `json:"path"` // relative to the NAS folder, spelled as locally
	Size int64     `json:"size"`
	Time time.Time `json:"time"`
	Hash string    `json:"sha256"`
	// Freed: freed locally ("Lokal Platz schaffen") – now only on the
	// NAS. The comparison never suggests such files for deletion and never moves
	// them, even if their folder reappears locally (new import into the same
	// event, a few photos restored). A new entry (sync) resets it.
	Freed bool `json:"freed,omitempty"`
}

// protocolPair: everything synced between a working folder (ID, see
// importer.FolderIDFile) and a NAS folder. If either of the two changes,
// a different pair applies – the old one says nothing about the new folders.
type protocolPair struct {
	WorkDir string `json:"workDir"`
	NAS     string `json:"nas"`
	// WorkPath: path of the working folder at the last sync. The ID travels along
	// when someone copies the folder – otherwise an old clone would see everything newer as
	// "deleted locally". Empty for logs from before phase 5.
	WorkPath string `json:"workPath,omitempty"`
	// Renamed: NAS photo folders the sync moved because of a local rename
	// (old name lowercase → new name). This keeps leftovers in the
	// old folder as deletion suggestions, even when there's nothing left to move.
	Renamed map[string]string `json:"renamed,omitempty"`
	Files   []Synced          `json:"files"` // only in the file; in memory everything is in byPath
	byPath  map[string]Synced // path lowercase → entry (fast with many files)
}

// Protocol remembers what the sync put on the NAS. This allows it to
// move there (phase 4) and later delete (phase 5) – but only what it put there
// itself. It never touches anything else on the NAS.
//
// The mutex protects the list: the sync (goroutine) records entries while
// HTTP handlers read for the preview.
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

// LoadProtocol reads the log. If the file is missing, it starts empty. If it's
// broken, it is set aside (*.kaputt) – as with the history. Then
// the sync moves nothing until it has recorded the files anew.
func LoadProtocol(path string) (*Protocol, error) {
	p := &Protocol{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		// Not readable (e.g. locked): don't save, otherwise the empty log would
		// overwrite the real one. Nothing is recorded until the next restart.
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

// pair returns the pair for working folder ID + NAS folder; if there is none, it
// creates one when create is set, otherwise it returns nil. The NAS folder is compared case-insensitively, as on Windows.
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

// Files returns a copy of the synced files, keyed by the lowercase
// path (as in the comparison). Without an ID or without a log: empty.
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

// Record adds (or replaces) entries for files as they are now on the NAS.
func (p *Protocol) Record(workID, nasDir string, files ...Synced) {
	p.change(workID, nasDir, files, nil)
}

// Forget removes paths that no longer match what is on the NAS (e.g. the old
// location after a move).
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
		pr.byPath[strings.ToLower(f.Path)] = f // replaces an old entry
	}
}

// Persistent: the log is saved. If it couldn't be read at startup,
// it lives only in memory (see LoadProtocol).
func (p *Protocol) Persistent() bool { return p != nil && p.path != "" }

// SetFreed sets or clears the "freed locally" mark (Synced.Freed).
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

// anyFreed: has anything from this pair already been freed locally?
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

// WorkPath returns the path of the working folder at the last sync ("" = unknown).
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

// SetWorkPath remembers which working folder is currently being synced.
func (p *Protocol) SetWorkPath(workID, nasDir, path string) {
	if p == nil || workID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pair(workID, nasDir, true).WorkPath = path
}

// Renames returns a copy of the recorded renames (see protocolPair.Renamed).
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

// RecordRename remembers that the NAS folder from is now called to locally.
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

// Save writes the log safely (importer.WriteFileAtomic).
func (p *Protocol) Save() error {
	if p == nil || p.path == "" {
		return nil
	}
	p.saveMu.Lock()
	defer p.saveMu.Unlock()
	p.mu.Lock()
	// Save sorted so the file stays stable and is easy to compare.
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
