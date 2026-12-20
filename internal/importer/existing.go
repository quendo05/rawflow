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

// ExistingEvent is an event folder that already exists in the working folder –
// e.g. from an earlier import. The UI shows it in the tree as a destination,
// so new days can later be added to an existing event.
type ExistingEvent struct {
	Folder string `json:"folder"` // relative to the working folder
	// Event is the full folder name ("2024-07-13 Japan - Tokyo"). It serves as the
	// key in the events map: days with this value end up in exactly this folder.
	Event string `json:"event"`
	First string `json:"first"` // oldest photo in the folder (YYYY-MM-DD), empty if the folder is empty
	Last  string `json:"last"`  // newest photo in the folder
	Files int    `json:"files"` // number of photos/videos in the folder
	// NAS: the folder exists only on the NAS, not in the working folder. An import
	// creates it locally under the same path – so it matches later during sync.
	NAS bool `json:"nas,omitempty"`
}

// ScanEvents reads the event folders under the parent folders in root – such as
// the NAS folder, which is structured like the working folder. Only folder and
// file names, sizes and dates are read, no photos. Missing folders count
// as empty; whether root is reachable at all is up to the caller.
//
// Only event folders are read, month folders ("2024-07") are not: over the
// network each file costs a request, and month folders are not destinations in the tree.
func ScanEvents(root string, parents []string, exportFolder string) []ExistingEvent {
	var out []ExistingEvent
	discard := map[string][]knownFile{} // indexFolder fills it; from the NAS we only need the time span
	for _, parent := range parents {
		entries, err := os.ReadDir(filepath.Join(root, parent))
		if err != nil {
			continue // folder doesn't exist (yet)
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

// mergeEvents adds event folders from the NAS to the local ones. If a folder
// exists on both sides, it stays a single entry, only its time span grows:
// locally sometimes only part of it remains (the rest already freed up).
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

// Event folders always start with the start day: "2024-07-13 Japan - Tokyo".
// Older folders with a date range ("2024-07-13 bis 07-15 Italien") match too.
var reEventFolder = regexp.MustCompile(`^(\d{4})-\d{2}-\d{2} \S`)

// isEventFolderName reports whether a name already looks like a finished event folder.
// Such a name is taken over unchanged instead of prefixing another date.
func isEventFolderName(name string) bool {
	return reEventFolder.MatchString(name)
}

// knownFile is a file that already lies in the working folder.
type knownFile struct {
	path    string // absolute path
	folder  string // event/month folder relative to the working folder
	size    int64
	modTime time.Time // rawflow sets it to the original's when copying
}

// fileKey: file name (case-insensitive) + size – the key of the import history.
func fileKey(name string, size int64) string {
	return strings.ToLower(name) + "|" + strconv.FormatInt(size, 10)
}

// reCopySuffix: "_1", "_2", … – the names of copies rawflow creates on a
// name conflict (uniqueName).
var reCopySuffix = regexp.MustCompile(`.+(_\d+)$`)

// nameKeys returns the names under which a file is indexed: its own
// and – for "DSCF0001_1.RAF" – additionally the name on the card ("dscf0001.raf").
// A wrong second name ("IMG_1234.CR3" → "img.cr3") does no harm: whether it
// really is the same photo is decided by findImported.
func nameKeys(name string) []string {
	name = strings.ToLower(name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if m := reCopySuffix.FindStringSubmatchIndex(base); m != nil {
		return []string{name, base[:m[2]] + ext}
	}
	return []string{name}
}

// workDirIndex is what rawflow knows about the working folder.
type workDirIndex struct {
	events []ExistingEvent
	files  map[string][]knownFile // file name (lowercase) → locations, see nameKeys
}

// scanWorkDir reads the folders under the given parent folders
// (e.g. "Fujifilm X-T2\2024"): which event folders exist and which files
// are already imported. Only names, sizes and dates are read, no
// contents – that's why this is fast even with thousands of photos.
//
// parents are the folders this card imports into: their event folders
// become destinations in the tree. others are only searched for already
// imported files – such as the folder of a camera that has since been renamed.
func scanWorkDir(workDir string, parents, others []string, exportFolder string) workDirIndex {
	idx := workDirIndex{files: map[string][]knownFile{}}
	for _, parent := range slices.Concat(parents, others) {
		entries, err := os.ReadDir(filepath.Join(workDir, parent))
		if err != nil {
			continue // folder doesn't exist yet – nothing to recognize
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

// allParents returns all parent folders of the given years, regardless of the
// camera name: "*\2024" or "2024\*". This way an already imported photo stays
// "present" even if its camera was renamed or removed. Folders that
// already appear in parents are left out (Windows: case-insensitive).
func allParents(cfg config.Config, years, parents []string) []string {
	var r []string
	add := func(p string) {
		if !slices.ContainsFunc(parents, func(q string) bool { return strings.EqualFold(p, q) }) {
			r = append(r, p)
		}
	}
	dirs := func(dir string) []string {
		var names []string
		entries, _ := os.ReadDir(dir) // if the folder is missing, there's nothing to recognize there either
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		return names
	}
	switch cfg.Layout {
	case config.LayoutYear:
		// no camera level – parents already contains all years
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

// cameraFolderOf returns the camera folder from a folder like
// "Fujifilm X-T2\2024\2024-07" (empty for the layout without a camera level).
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

// indexFolder adds all photos/videos of an event/month folder to the index
// and returns the oldest and newest date. The export folder doesn't
// count – exports are created later and are not originals from the card.
// The time span comes from RAWs and videos: Lightroom writes into JPGs, so their
// date would be the day of editing. Only without RAWs and videos do the JPGs count.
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
			// only one level deep (RAW\, Video\) and never into the export folder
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

// span is a time range from lo to hi; the zero value is empty.
type span struct{ lo, hi time.Time }

func (s *span) add(t time.Time) {
	if s.lo.IsZero() || t.Before(s.lo) {
		s.lo = t
	}
	if t.After(s.hi) {
		s.hi = t
	}
}

// sameTime compares modification times to within 2 s: FAT/exFAT cards store
// only even seconds, the copy on NTFS is more precise.
func sameTime(a, b time.Time) bool { return a.Sub(b).Abs() < 2*time.Second }

// match is the result of findImported.
type match struct {
	kf     knownFile
	ok     bool // already imported (or at least same name + same size)
	sure   bool // definitely the same photo; otherwise the import checks via hash
	edited bool // same photo, but modified since the import (e.g. Lightroom)
}

// findImported looks for a file from the card in the working folder. Candidates are
// all files with the same name, then the following decides, in this order:
//
//  1. Same size and modification date (see sameTime): the same photo.
//  2. Same capture time (EXIF, to the second) and camera: the same photo,
//     just edited – Lightroom writes metadata into JPGs, which changes
//     size and date. Different capture time: a different photo, because after DSCF9999
//     the camera starts again at DSCF0001.
//  3. Without EXIF (e.g. HEIF, MTS) only the same size remains: the import checks via hash.
//     An edited photo without EXIF is not recognized – we accept that.
//
// The EXIF headers are only read if step 1 finds nothing (mc caches them).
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
				decided = false // without EXIF, step 3 decides
				continue
			}
			if m.Taken.Equal(it.Taken) && sameModel(m.Model, it.Model) {
				return match{kf: c, ok: true, sure: true, edited: true}
			}
		}
		if decided {
			return match{} // all candidates are different photos
		}
	}
	for _, c := range cands {
		if c.size == it.Size {
			return match{kf: c, ok: true}
		}
	}
	return match{}
}

// sameModel: videos often have no model (Scan fills it in from the same day) – then it doesn't count.
func sameModel(a, b string) bool { return a == "" || b == "" || a == b }

// suggestEvents suggests an existing event for days without an event if
// the day lies within that event's time span (first to last photo) – e.g.
// because the card wasn't formatted yet or a day was forgotten.
// Days that are already (partially) imported already have their folder (home).
//
// A folder that exists only on the NAS is only considered for days with new photos
// (newDays): if only locally deleted photos ended up there, it would look as if
// they had been deleted on the NAS – they stay in the month folder.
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
			// only events in the matching parent folder (same camera/same year)
			if slices.Contains(parentOf[it.Date], filepath.Dir(ex.Folder)) {
				out[it.Date] = ex.Event
				break
			}
		}
	}
	return out
}

// MetaCache remembers capture time and camera of files in the working folder.
// BuildPlan runs again on every drag in the UI; without a cache the
// file headers would be re-read every time (later also over the network from the NAS).
// An entry is valid as long as size and modification date stay the same. Reading
// only happens on a name match (findImported), so the cache stays small.
// The zero value is usable; nil reads without a cache.
type MetaCache struct {
	mu sync.Mutex
	m  map[string]cachedMeta
	// readFile reads the metadata; nil = meta.Read. Tests set it.
	readFile func(path string) (meta.Info, error)
}

type cachedMeta struct {
	size int64
	mod  time.Time
	info meta.Info
	ok   bool
}

// read returns the metadata of f; ok is false if the file contains no
// capture time (or is not readable).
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
