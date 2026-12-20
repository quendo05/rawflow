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

// HistoryFile is the file name of the import history. It always lies next to the
// config and, like it, is excluded from the repo via .gitignore.
const HistoryFile = "rawflow.history.json"

// historyMaxAge: an entry that hasn't been seen on any scanned card for this long
// is dropped – e.g. because the card was formatted and
// rawflow can't link its new serial number to the old one.
const historyMaxAge = 183 * 24 * time.Hour // ~6 months

// HistoryEntry is a file that rawflow has imported before.
// Only the bare minimum for recognition is stored – no paths or event names.
type HistoryEntry struct {
	Name string    `json:"name"`
	Size int64     `json:"size"`
	Time time.Time `json:"time"` // modification date on the card
	// Card: serial number + path of the source the file last came from (empty = unknown).
	Card string    `json:"card,omitempty"`
	Seen time.Time `json:"seen"` // last seen on a scanned card
	// WorkDir: ID of the working folder (FolderIDFile) the file went into.
	// Empty for entries from before this ID existed – see AdoptLegacy.
	WorkDir string `json:"workDir,omitempty"`
}

// History remembers all imported files. With it rawflow recognizes photos that
// were deleted locally (rejects) but are still on the card – otherwise they would
// count as new again on the next scan.
//
// The mutex protects the list because the import (goroutine) adds entries while
// HTTP handlers read.
type History struct {
	mu      sync.Mutex
	saveMu  sync.Mutex // only one Save at a time, otherwise two write to the same temp file
	path    string
	entries map[string][]HistoryEntry // fileKey → entries (name + size can occur multiple times)
}

// LoadHistory reads the history. If the file is missing, it starts empty. If it
// is broken, it is moved aside (*.kaputt) instead of overwritten, and there is
// an error to display – rawflow keeps running with an empty history anyway.
func LoadHistory(path string) (*History, error) {
	h := &History{path: path, entries: map[string][]HistoryEntry{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		// Not readable (e.g. locked): don't save, otherwise the empty history
		// would overwrite the real one.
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

// find returns the index of the matching entry or -1.
// Matches if name + size are equal, the time matches (sameTime) and the
// file was imported into the working folder workDir.
func (h *History) find(k string, t time.Time, workDir string) int {
	for i, e := range h.entries[k] {
		if sameTime(e.Time, t) && e.WorkDir == workDir {
			return i
		}
	}
	return -1
}

// Has reports whether the file was ever imported into the working folder with
// the ID workDir. Without an ID (new folder) nothing counts as
// imported. A nil History is empty.
func (h *History) Has(it Item, workDir string) bool {
	if h == nil || workDir == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.find(fileKey(it.Name, it.Size), it.ModTime, workDir) >= 0
}

// AdoptLegacy assigns entries without a working folder ID (from before it was
// introduced) to the working folder workDir and creates its ID for that.
// One-time after the update: the old imports went into the folder configured
// at the time. Only if something is already there and it has no ID yet – if
// the drive is missing, the folder is empty (so probably not the old one) or it
// already has an ID (so newly created by this version), the old entries are
// not adopted. They then count nowhere (deleted files would at most come back
// as new – the safe direction) until Add assigns them one by one to a folder in
// which the file is found, or they expire (Sync).
// Returns how many entries were assigned.
func (h *History) AdoptLegacy(workDir string) (int, error) {
	if h == nil || workDir == "" {
		return 0, nil
	}
	// Without old entries do nothing – otherwise every folder would get an ID
	// unasked at startup.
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

// adopt sets id on all entries without an ID and returns how many there
// were. With id "" it only counts.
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

// Add records files (or refreshes them) that are currently on the card identified by card
// and in the working folder identified by workDir.
func (h *History) Add(workDir, card string, now time.Time, items ...Item) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries == nil { // an empty History{} is usable too
		h.entries = map[string][]HistoryEntry{}
	}
	for _, it := range items {
		k := fileKey(it.Name, it.Size)
		i := h.find(k, it.ModTime, workDir)
		if i < 0 && workDir != "" {
			// Old entry without an ID: the file demonstrably lies in this
			// folder, so it belongs here – instead of creating a second one.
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

// Sync reconciles the history with the contents of the scanned card:
//   - Entries that are on the card count as seen (the 6 months restart).
//   - Entries from exactly this card that are no longer on it are dropped immediately:
//     the photos were deleted in the camera, there's nothing left to prevent.
//     Entries from other cards stay untouched.
//   - Entries not seen anywhere for historyMaxAge are dropped too.
//
// If card is empty (unknown card, e.g. on macOS), the second rule doesn't apply.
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
		kept := list[:0] // filters in place, without a new list
		for _, e := range list {
			switch {
			case onThisCard(k, e):
				e.Card, e.Seen = card, now
			case card != "" && e.Card == card, now.Sub(e.Seen) > historyMaxAge:
				continue // gone from this card or not seen for too long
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

// Len returns the number of entries.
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

// Save writes the history safely (WriteFileAtomic).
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
	// Save sorted so the file stays stable and is easy to compare.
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

// WriteFileAtomic writes to a temp file first and then renames it.
// If writing is aborted midway, the old file stays intact.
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
