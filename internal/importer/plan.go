// Package importer scans a source (SD card), plans the destination paths and
// copies the files with checksum verification.
//
// The process is deliberately two-stage: Scan+Plan is read-only and provides
// the preview for the UI; only Start writes anything. This way the user can
// see beforehand what goes where.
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

// Status of a planned file.
type Status string

const (
	StatusNew       Status = "neu"
	StatusDuplicate Status = "vorhanden"    // same name + same size at the destination
	StatusConflict  Status = "konflikt"     // same name, different size → gets a suffix
	StatusSkipped   Status = "übersprungen" // day deliberately left out, stays only on the card
	// StatusDeleted: imported before, deleted locally since then (rejects).
	// Only imported again on explicit request (Options.Restore).
	StatusDeleted Status = "gelöscht"
)

// copied reports whether the import touches a file with this status. A list
// of what is touched – so a new status is never copied by accident.
// Existing files are only re-checked by the import if merely name + size match (Item.Verify).
func (s Status) copied() bool {
	switch s {
	case StatusNew, StatusConflict, StatusDuplicate:
		return true
	}
	return false
}

// Item is a file on the card together with its planned destination.
type Item struct {
	Src          string    `json:"src"`
	Name         string    `json:"name"`
	Size         int64     `json:"size"`
	Kind         meta.Kind `json:"kind"`
	Model        string    `json:"model"`
	Camera       string    `json:"camera"`
	Date         string    `json:"date"` // YYYY-MM-DD, grouping key
	DateFromFile bool      `json:"dateFromFile"`
	Orientation  int       `json:"orientation,omitempty"` // EXIF rotation for the preview
	Dest         string    `json:"dest"`
	Status       Status    `json:"status"`
	// Folder is the event/month folder relative to the working folder, i.e. the
	// folder above RAW/Video/Export (e.g. "Fujifilm X-T2\2024\2024-07-13 Italien").
	// The UI builds the explorer tree from it.
	Folder       string `json:"folder"`
	FolderExists bool   `json:"folderExists"` // folder already exists at the destination
	Event        string `json:"event"`
	// Reimport: according to the history imported before and deleted locally, but
	// copied again on request (Options.Restore/RestoreFiles).
	Reimport bool `json:"reimport,omitempty"`

	// Edited: already imported, but modified since then (e.g. in Lightroom). Left untouched.
	Edited bool `json:"edited,omitempty"`

	ModTime  time.Time `json:"-"` // modification date on the card, for recognition
	Taken    time.Time `json:"-"` // capture time (EXIF), for recognizing edited photos
	Verify   bool      `json:"-"` // duplicate recognized only by name + size → import checks via hash
	Fallback string    `json:"-"` // destination in case the hash check finds a difference
}

// ValidateEvents checks that no event crosses a year boundary –
// otherwise it would be unclear which year folder it belongs in.
func ValidateEvents(items []Item, events map[string]string) error {
	years := map[string]string{} // event → year
	for _, it := range items {
		name := strings.TrimSpace(events[it.Date])
		if name == "" || len(it.Date) < 4 {
			continue
		}
		y := it.Date[:4]
		// An existing event folder belongs firmly to its year.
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

// fmtDate: "2024-07-13" → "13.07.2024" for error messages.
func fmtDate(d string) string {
	if len(d) != 10 || i18n.Current() == i18n.English {
		return d
	}
	return d[8:10] + "." + d[5:7] + "." + d[:4]
}

// Plan is the result of scan + destination computation.
type Plan struct {
	Items []Item `json:"items"`
	New   int    `json:"new"`
	Dupes int    `json:"dupes"`
	Bytes int64  `json:"bytes"` // bytes actually copied
	// Skipped: new files on skipped days – they are not copied.
	Skipped int `json:"skipped"`
	// Deleted: previously imported, locally deleted files – not copied.
	Deleted int    `json:"deleted"`
	Root    string `json:"root"` // working folder (root of the tree)
	// ExportDirs are created empty after the import (if enabled in the settings).
	ExportDirs []string `json:"exportDirs"`
	// Existing are the event folders already in the working folder (destinations in the tree).
	Existing []ExistingEvent `json:"existing"`
	// Suggest: date → existing event whose time span contains a day without an event.
	Suggest map[string]string `json:"suggest"`
	// ScanID is set by the server: part of the thumbnail URLs (/api/thumb?scan=…).
	ScanID int `json:"scanId"`
	// Unreadable is set by it after the scan: how many files/folders on the card were unreadable.
	Unreadable int `json:"unreadable,omitempty"`
	// UnknownCameras: models with new files that aren't in the settings.
	// As long as there are any, nothing is imported – add them first.
	UnknownCameras []UnknownCamera `json:"unknownCameras,omitempty"`
	// NASError is set by the server if the NAS folder wasn't readable: then its
	// event folders are missing as destinations.
	NASError string `json:"nasError,omitempty"`
	// NASDir is set by the server if it could read the event folders in the NAS folder:
	// the UI then shows in black and white which folder is being compared against.
	NASDir string `json:"nasDir,omitempty"`
}

// UnknownCamera is a camera model on the card that the user hasn't added yet.
type UnknownCamera struct {
	Model string `json:"model"` // EXIF model
	Name  string `json:"name"`  // suggestion for the folder name
	Files int    `json:"files"` // new files of this model
}

// Scan reads all supported files under source along with their metadata.
// This is the slow part (every file is opened), hence separate from BuildPlan.
// Unreadable folders and files don't stop the scan, but are counted in unreadable:
// then the picture of the card is incomplete (see History.Sync).
func Scan(source string, cfg config.Config) (items []Item, unreadable int, err error) {
	// filepath.WalkDir calls the given function for every entry.
	// Functions are "first-class" in Go: you can pass them as values.
	err = filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			unreadable++
			return nil // skip unreadable folders instead of aborting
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

// fillMissingModels: videos often have no readable camera model. We take
// the most common model from the same day, otherwise the most common on the whole card.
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
	for i := range items { // by index, so we change the original, not a copy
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

// eventStarts determines the first day on the card for each event name.
// Only the start day goes into the folder name: it stays correct even if
// more photos are added later, and the folder never has to be renamed.
// Skipped days don't count – otherwise the folder would carry a date on which
// it has no photos at all. Only if all days of an event are skipped
// do they count after all (so the folder still has a name in the preview).
func eventStarts(items []Item, events map[string]string, skip map[string]bool) map[string]string {
	r := earliest(items, events, skip)
	for name, d := range earliest(items, events, nil) {
		if _, ok := r[name]; !ok {
			r[name] = d
		}
	}
	return r
}

// earliest: first day per event name, excluding the days in skip.
func earliest(items []Item, events map[string]string, skip map[string]bool) map[string]string {
	r := map[string]string{}
	for _, it := range items {
		name := strings.TrimSpace(events[it.Date])
		if name == "" || skip[it.Date] {
			continue
		}
		// Date strings in YYYY-MM-DD format can be compared directly as text.
		if cur, ok := r[name]; !ok || it.Date < cur {
			r[name] = it.Date
		}
	}
	return r
}

// Options are the UI's wishes for a plan. A struct instead of
// ever more individual parameters: new fields don't break existing calls,
// and the zero value (Options{}) means "everything normal".
type Options struct {
	Events  map[string]string // date → event name
	Skip    map[string]bool   // days not imported this time
	Restore map[string]bool   // days whose deleted photos are imported anyway
	// RestoreFiles: individual deleted files (path on the card) that are imported anyway.
	RestoreFiles map[string]bool
	History      *History   // nil = no history, nothing counts as deleted
	Meta         *MetaCache // nil = read file headers in the working folder without a cache
	// NASEvents: event folders in the NAS folder (see ScanEvents). They become
	// destinations in the tree and suggestions like local ones; nil = no NAS.
	NASEvents []ExistingEvent
}

// BuildPlan computes the destination path for each item.
//
//   - Already imported photos are recognized by name (details in
//     findImported), regardless of which folder they're in – even after editing.
//     They stay where they are: no second copy, no moving (that would
//     break Lightroom catalogs).
//   - New photos of a day that is already partially imported go into
//     the same folder as the old ones – unless the day gets an event.
//   - Several days with the same event name end up in a shared folder.
//     A name that already looks like a folder ("2024-07-13 Japan") points
//     to an existing event folder.
//   - Previously imported, locally deleted photos (per the history) are not
//     copied again – unless their day is in Restore or the file in RestoreFiles.
//   - New files on skipped days get their folder as usual
//     (so the preview stays the same), but are not copied.
func BuildPlan(items []Item, cfg config.Config, opt Options) Plan {
	events, skip := opt.Events, opt.Skip
	p := Plan{Items: make([]Item, len(items)), Root: cfg.WorkDir}

	// 1. Camera and parent folders of each item, so we know which parts
	//    of the working folder we need to read.
	parentOf := map[string][]string{} // date → parent folders where this day would end up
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
	folderID := ReadFolderID(cfg.WorkDir) // empty = new folder, nothing in it counts as deleted
	p.Existing = mergeEvents(idx.events, opt.NASEvents)

	// 2. What is already imported? This yields a fixed folder per day.
	found := make([]match, len(items))
	// Per day and camera: two cameras on the same day lie in separate camera folders.
	dayCam := func(it Item) string { return it.Date + "|" + it.Model }
	votes := map[string]map[string]int{} // day+camera → folder → number of imported photos
	for i, it := range p.Items {
		m := findImported(it, idx.files, opt.Meta)
		found[i] = m
		// Only sure matches determine the day's folder: a merely identical name
		// (counter rolled over) would otherwise pull new photos into an old folder.
		if m.sure {
			if votes[dayCam(it)] == nil {
				votes[dayCam(it)] = map[string]int{}
			}
			votes[dayCam(it)][m.kf.folder]++
		}
	}
	home := map[string]string{}     // day+camera → folder it already lies in
	homeDays := map[string]bool{}   // days already (partially) imported – for suggestEvents
	dayEvent := map[string]string{} // date → event folder in which another camera already has the day
	for k, v := range votes {
		home[k] = mostCommon(v)
		day := k[:strings.IndexByte(k, '|')]
		homeDays[day] = true
		// With several events on the same day (rare) the name decides – otherwise
		// the result would depend on the map's order.
		if ev := eventOf(home[k]); ev != "" && (dayEvent[day] == "" || ev < dayEvent[day]) {
			dayEvent[day] = ev
		}
	}

	// 3. Destination for each item.
	starts := eventStarts(items, events, skip)
	taken := map[string]bool{}        // destination paths assigned within this import
	folderExists := map[string]bool{} // cache so not every file triggers an os.Stat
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
			// Another camera already has the day in an event: same event,
			// but in its own camera folder (with the "Year" layout that's the same folder).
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
			// Already imported: stays where it is.
			it.Status = StatusDuplicate
			it.Folder, it.Event, it.FolderExists = m.kf.folder, eventOf(m.kf.folder), true
			it.Dest, it.Edited = m.kf.path, m.edited
			if !m.sure {
				// Only name + size match – the import checks via hash and otherwise copies here.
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
			// same name, different content – or two files with the same name on the card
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
	newDays := map[string]bool{} // days on which something may be copied
	for _, it := range p.Items {
		// Verify: only name + size equal – if the content differs, it is copied.
		if it.Status == StatusNew || it.Status == StatusConflict || it.Status == StatusDuplicate && it.Verify {
			newDays[it.Date] = true
		}
	}
	p.Suggest = suggestEvents(p.Items, parentOf, p.Existing, events, homeDays, newDays)
	return p
}

// unknownCameras collects the models with new files that are not in the
// settings. As folder name it suggests where the camera already has
// photos, otherwise the name from the built-in list. Files without any model (no EXIF on the whole
// card) don't block – there's nothing to add for them.
func unknownCameras(items []Item, cfg config.Config) []UnknownCamera {
	count := map[string]int{}
	where := map[string]map[string]int{} // model → camera folder in which its photos already lie
	for _, it := range items {
		if it.Status == StatusDuplicate && !it.Verify && it.Model != "" {
			if f := cameraFolderOf(it.Folder, cfg); f != "" {
				if where[it.Model] == nil {
					where[it.Model] = map[string]int{}
				}
				where[it.Model][f]++
			}
		}
		// Existing files only count if the import re-checks them (Verify) – if it finds
		// a difference, it copies after all.
		mayCopy := it.Status.copied() && (it.Status != StatusDuplicate || it.Verify)
		if mayCopy && it.Model != "" && !cfg.HasCamera(it.Model) {
			count[it.Model]++
		}
	}
	var r []UnknownCamera
	for _, m := range slices.Sorted(maps.Keys(count)) {
		name := config.SuggestName(m)
		if f := mostCommon(where[m]); f != "" {
			name = f // folder in which this camera's photos already lie – then everything stays together
		}
		r = append(r, UnknownCamera{Model: m, Name: name, Files: count[m]})
	}
	return r
}

// uniqueName appends _1, _2, … until the name neither exists nor is taken.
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
