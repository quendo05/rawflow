package importer

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/meta"
)

// writeFile creates a file with content and modification date.
func writeFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper() // errors are attributed to the calling line, not this one
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func runJob(t *testing.T, plan Plan) Progress {
	t.Helper()
	return runJobWith(t, plan, nil, "")
}

// runJobWith imports like runJob, but records into the history h.
func runJobWith(t *testing.T, plan Plan, h *History, card string) Progress {
	t.Helper()
	job := Start(plan, h, card)
	for job.Snapshot().Running {
		time.Sleep(10 * time.Millisecond)
	}
	p := job.Snapshot()
	// The duration is fixed after the end and doesn't keep running (20 ms: longer than
	// a clock tick on Windows, otherwise the continued running wouldn't show).
	time.Sleep(20 * time.Millisecond)
	if p.Seconds < 0 || job.Snapshot().Seconds != p.Seconds {
		t.Errorf("Dauer %v, danach %v – soll nach dem Ende stehen bleiben", p.Seconds, job.Snapshot().Seconds)
	}
	return p
}

// Imported photos are recognized regardless of folder and never copied twice –
// not even after switching to day folders or assigning to an event.
func TestImportedFilesStayWhereTheyAre(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	day := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	month := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07", "RAW")

	// a.JPG was already imported (monthly), b.JPG is new from the same day.
	writeFile(t, filepath.Join(card, "a.JPG"), "aaa", day)
	writeFile(t, filepath.Join(card, "b.JPG"), "bbb", day.Add(time.Hour))
	writeFile(t, filepath.Join(month, "a.JPG"), "aaa", day)
	items, _, err := Scan(card, cfg)
	if err != nil || len(items) != 2 {
		t.Fatalf("scan: %v, %d items", err, len(items))
	}

	cfg.NoEventGrouping = config.GroupByDay
	for _, events := range []map[string]string{nil, {"2024-07-13": "Japan"}} {
		p := BuildPlan(items, cfg, Options{Events: events})
		a, b := p.Items[0], p.Items[1]
		if a.Status != StatusDuplicate || a.Verify || a.Dest != filepath.Join(month, "a.JPG") {
			t.Errorf("events %v: a.JPG sollte im Monatsordner erkannt werden, got %+v", events, a)
		}
		want := filepath.Join(month, "b.JPG") // without event: to the rest of the day
		if events != nil {
			want = filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07-13 Japan", "RAW", "b.JPG")
		}
		if b.Status != StatusNew || b.Dest != want {
			t.Errorf("events %v: b.JPG got %q (%s), want %q", events, b.Dest, b.Status, want)
		}
		if p.New != 1 || p.Dupes != 1 {
			t.Errorf("events %v: new %d, dupes %d", events, p.New, p.Dupes)
		}
	}

	// The import only touches the new file.
	pr := runJob(t, BuildPlan(items, cfg, Options{}))
	if pr.Total != 1 || pr.Copied != 1 || pr.Skipped != 1 || len(pr.Errors) > 0 {
		t.Errorf("progress %+v", pr)
	}
}

// Same name + same size, but different date (counter rolled over):
// check via hash and copy as a separate photo with a suffix.
func TestSameNameDifferentPhoto(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	month := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07", "RAW")
	writeFile(t, filepath.Join(month, "DSCF0001.JPG"), "alt", time.Date(2024, 7, 2, 12, 0, 0, 0, time.Local))
	writeFile(t, filepath.Join(card, "DSCF0001.JPG"), "neu", time.Date(2024, 7, 28, 12, 0, 0, 0, time.Local))

	items, _, _ := Scan(card, cfg)
	p := BuildPlan(items, cfg, Options{})
	if it := p.Items[0]; it.Status != StatusDuplicate || !it.Verify {
		t.Fatalf("sollte als unsicheres Duplikat markiert sein: %+v", it)
	}
	pr := runJob(t, p)
	// Hash check (3 bytes) + copy (3 bytes): the bar ends exactly at 100 %.
	if pr.Copied != 1 || pr.Skipped != 0 || len(pr.Errors) > 0 || pr.Bytes != 6 || pr.TotalBytes != 6 {
		t.Errorf("progress %+v", pr)
	}
	if b, err := os.ReadFile(filepath.Join(month, "DSCF0001_1.JPG")); err != nil || string(b) != "neu" {
		t.Errorf("neues Foto sollte als DSCF0001_1.JPG landen: %q, %v", b, err)
	}

	// The same card again: the copy with _1 is recognized, nothing is copied.
	p = BuildPlan(items, cfg, Options{})
	if it := p.Items[0]; it.Status != StatusDuplicate || it.Verify || it.Dest != filepath.Join(month, "DSCF0001_1.JPG") {
		t.Fatalf("DSCF0001_1.JPG nicht wiedererkannt: %+v", it)
	}
	if pr := runJob(t, p); pr.Copied != 0 || pr.Skipped != 1 {
		t.Errorf("zweiter Import: %+v", pr)
	}
}

func TestNameKeys(t *testing.T) {
	cases := map[string][]string{
		"DSCF0001.RAF":   {"dscf0001.raf"},
		"DSCF0001_1.RAF": {"dscf0001_1.raf", "dscf0001.raf"},
		"IMG_1234.CR3":   {"img_1234.cr3", "img.cr3"}, // harmless second name
		"_1.JPG":         {"_1.jpg"},
	}
	for name, want := range cases {
		if got := nameKeys(name); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

// Photos edited in Lightroom (different size, new date) are recognized by the
// EXIF capture time; the same name with a different capture time is a different photo.
func TestEditedPhotoRecognised(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	month := filepath.Join(cfg.WorkDir, "Fujifilm X-T2", "2024", "2024-07", "RAW")
	shot := time.Date(2024, 7, 13, 18, 22, 1, 0, time.Local)
	edited := filepath.Join(month, "DSCF0005.JPG")
	other := filepath.Join(month, "DSCF0006.JPG")
	writeFile(t, edited, "mit Lightroom-Metadaten", shot.AddDate(0, 4, 0))
	writeFile(t, other, "xyz", shot.AddDate(-1, 0, 0))

	reads := 0
	mc := &MetaCache{readFile: func(path string) (meta.Info, error) {
		reads++
		taken := shot
		if path == other {
			taken = shot.AddDate(-1, 0, 0) // counter rolled over: different photo
		}
		return meta.Info{Model: "X-T2", Taken: taken}, nil
	}}
	items := []Item{
		{Name: "DSCF0005.JPG", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot, ModTime: shot},
		{Name: "DSCF0006.JPG", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot.Add(time.Second), ModTime: shot},
	}
	h := &History{}
	h.Add(mustFolderID(t, cfg.WorkDir), "", time.Now(), items[0]) // was already in the history – must still not be "deleted"
	for range 2 {
		p := BuildPlan(items, cfg, Options{History: h, Meta: mc})
		if a := p.Items[0]; a.Status != StatusDuplicate || a.Verify || !a.Edited || a.Dest != edited {
			t.Errorf("bearbeitetes Foto: %+v", a)
		}
		if b := p.Items[1]; b.Status != StatusConflict || b.Verify || b.Dest != filepath.Join(month, "DSCF0006_1.JPG") {
			t.Errorf("anderes Foto mit gleichem Namen: %+v", b)
		}
	}
	if reads != 2 {
		t.Errorf("%d Dateiköpfe gelesen, der Cache sollte beim zweiten Plan greifen", reads)
	}
}

// Skipped days are not copied, and the event is named after the
// first day that is actually imported.
func TestSkipDays(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	d13 := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	writeFile(t, filepath.Join(card, "a.JPG"), "aaa", d13)
	writeFile(t, filepath.Join(card, "b.JPG"), "bbb", d13.AddDate(0, 0, 1))
	writeFile(t, filepath.Join(card, "c.JPG"), "ccc", d13.AddDate(0, 0, 2))
	items, _, err := Scan(card, cfg)
	if err != nil || len(items) != 3 {
		t.Fatalf("scan: %v, %d items", err, len(items))
	}
	events := map[string]string{"2024-07-13": "Urlaub", "2024-07-14": "Urlaub"}
	skip := map[string]bool{"2024-07-13": true, "2024-07-15": true}

	p := BuildPlan(items, cfg, Options{Events: events, Skip: skip})
	event := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07-14 Urlaub")
	if a := p.Items[0]; a.Status != StatusSkipped || filepath.Dir(filepath.Dir(a.Dest)) != event {
		t.Errorf("a.JPG: %s nach %q, erwartet übersprungen in %q", a.Status, a.Dest, event)
	}
	if p.New != 1 || p.Skipped != 2 || p.Bytes != 3 {
		t.Errorf("new %d, skipped %d, bytes %d", p.New, p.Skipped, p.Bytes)
	}
	// The month folder of c.JPG isn't created, so no export folder in it either.
	if len(p.ExportDirs) != 1 || filepath.Dir(p.ExportDirs[0]) != event {
		t.Errorf("export dirs %v", p.ExportDirs)
	}

	pr := runJob(t, p)
	if pr.Total != 1 || pr.Copied != 1 || pr.Skipped != 0 || len(pr.Errors) > 0 {
		t.Errorf("progress %+v", pr)
	}
	if _, err := os.Stat(p.Items[0].Dest); !os.IsNotExist(err) {
		t.Errorf("übersprungene Datei wurde trotzdem kopiert: %v", err)
	}

	// All days of the event skipped: the folder still needs a name.
	cfg.WorkDir = t.TempDir() // fresh, otherwise b.JPG from the import above is already there
	p = BuildPlan(items, cfg, Options{Events: events, Skip: map[string]bool{"2024-07-13": true, "2024-07-14": true}})
	if got := filepath.Base(p.Items[1].Folder); got != "2024-07-13 Urlaub" {
		t.Errorf("alles übersprungen: Ordner %q", got)
	}
}

// A merely identical name (counter rolled over) doesn't pull the day into the old folder.
func TestUnsureMatchKeepsDayFolder(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	july := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	writeFile(t, filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-03", "RAW", "DSCF0001.RAF"), "alt", july.AddDate(0, -4, 0))
	writeFile(t, filepath.Join(card, "DSCF0001.RAF"), "neu", july)
	writeFile(t, filepath.Join(card, "DSCF0002.RAF"), "neu", july)
	items, _, _ := Scan(card, cfg)
	p := BuildPlan(items, cfg, Options{})
	want := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07", "RAW")
	if a := p.Items[0]; !a.Verify || filepath.Dir(a.Fallback) != want {
		t.Errorf("DSCF0001: verify %v, fallback %q, want in %q", a.Verify, a.Fallback, want)
	}
	if b := p.Items[1]; filepath.Dir(b.Dest) != want {
		t.Errorf("DSCF0002 landet in %q, want %q", b.Dest, want)
	}
}

// If a camera is removed or its folder name changed, its already
// imported photos stay "present" – and new ones land where the day already lies.
// The suggestion for the camera is the folder its photos are in.
func TestRenamedCameraStaysRecognised(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	shot := time.Date(2024, 7, 13, 18, 22, 1, 0, time.Local)
	// "Fuji" instead of "Fujifilm X-T2" from the list: this way the test shows that the
	// suggestion comes from the existing folder.
	old := filepath.Join(cfg.WorkDir, "Fuji", "2024", "2024-07", "RAW", "DSCF0001.RAF")
	writeFile(t, old, "abc", shot)
	items := []Item{
		{Name: "DSCF0001.RAF", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot, ModTime: shot},
		{Name: "DSCF0002.RAF", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot, ModTime: shot},
	}
	h := &History{}
	h.Add(mustFolderID(t, cfg.WorkDir), "", time.Now(), items[0])

	cfg.Cameras = map[string]string{} // camera removed
	p := BuildPlan(items, cfg, Options{History: h})
	if a := p.Items[0]; a.Status != StatusDuplicate || a.Dest != old {
		t.Fatalf("ohne Kamera: %+v, erwartet vorhanden in %s", a, old)
	}
	if want := []UnknownCamera{{Model: "X-T2", Name: "Fuji", Files: 1}}; !slices.Equal(p.UnknownCameras, want) {
		t.Fatalf("Vorschlag: %+v, erwartet %+v", p.UnknownCameras, want)
	}
	if len(p.Existing) != 0 {
		t.Errorf("Ordner unter fremdem Kameranamen sind keine Ziele: %+v", p.Existing)
	}

	cfg.Cameras = map[string]string{"X-T2": "Fuji X-T2"} // renamed
	p = BuildPlan(items, cfg, Options{History: h})
	if a := p.Items[0]; a.Status != StatusDuplicate {
		t.Fatalf("umbenannt: %+v", a)
	}
	if b := p.Items[1]; b.Status != StatusNew || b.Folder != filepath.Join("Fuji", "2024", "2024-07") {
		t.Errorf("neues Foto vom selben Tag: %+v, erwartet im alten Ordner", b)
	}
}

// Two cameras, same file names (two Fujis both count DSCFxxxx): the photo
// of the second camera is new, even with the same capture second. It lands in
// its own camera folder – in the same event as the first camera on that day.
func TestSameNameTwoCameras(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	cfg.Cameras["X-T3"] = "Fujifilm X-T3"
	shot := time.Date(2024, 7, 13, 18, 22, 1, 0, time.Local)
	japan := filepath.Join(cfg.WorkDir, "Fujifilm X-T2", "2024", "2024-07-13 Japan", "RAW")
	writeFile(t, filepath.Join(japan, "DSCF0001.JPG"), "x-t2", shot)
	writeFile(t, filepath.Join(japan, "DSCF0002.RAF"), "x-t2 raw", shot) // definitely imported (size + time)
	mc := &MetaCache{readFile: func(string) (meta.Info, error) { return meta.Info{Model: "X-T2", Taken: shot}, nil }}
	items := []Item{
		{Name: "DSCF0001.JPG", Size: 5, Model: "X-T3", Date: "2024-07-13", Taken: shot, ModTime: shot},
		{Name: "DSCF0002.RAF", Size: 8, Model: "X-T2", Date: "2024-07-13", Taken: shot, ModTime: shot},
	}
	p := BuildPlan(items, cfg, Options{Meta: mc})
	if b := p.Items[1]; b.Status != StatusDuplicate || b.Verify {
		t.Fatalf("X-T2-Foto: %+v, erwartet sicher vorhanden", b)
	}
	want := filepath.Join(cfg.WorkDir, "Fujifilm X-T3", "2024", "2024-07-13 Japan", "RAW", "DSCF0001.JPG")
	if a := p.Items[0]; a.Status != StatusNew || a.Dest != want {
		t.Fatalf("X-T3-Foto: %+v, erwartet neu in %s", a, want)
	}
}

// Event folders from the NAS: if they also exist locally, only the time span grows;
// otherwise they're added as "only on the NAS".
func TestMergeEvents(t *testing.T) {
	local := []ExistingEvent{{Folder: `X\2024\2024-07-13 Japan`, Event: "2024-07-13 Japan", First: "2024-07-14", Last: "2024-07-14", Files: 2}}
	nas := []ExistingEvent{
		{Folder: `X\2024\2024-07-13 japan`, Event: "2024-07-13 japan", First: "2024-07-13", Last: "2024-07-16", Files: 90},
		{Folder: `X\2024\2024-05-01 Rom`, Event: "2024-05-01 Rom", First: "2024-05-01", Last: "2024-05-03", Files: 40},
	}
	got := mergeEvents(local, nas)
	want := []ExistingEvent{
		{Folder: `X\2024\2024-05-01 Rom`, Event: "2024-05-01 Rom", First: "2024-05-01", Last: "2024-05-03", Files: 40, NAS: true},
		{Folder: `X\2024\2024-07-13 Japan`, Event: "2024-07-13 Japan", First: "2024-07-13", Last: "2024-07-16", Files: 2},
	}
	if !slices.Equal(got, want) {
		t.Errorf("mergeEvents:\n got %+v\nwant %+v", got, want)
	}
	if local[0].First != "2024-07-14" {
		t.Error("mergeEvents hat die lokale Liste verändert")
	}
}

// A day that falls into an event that exists only on the NAS is suggested for
// it – and lands locally under exactly the path it has on the NAS.
func TestNASEventSuggested(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	nasDir := t.TempDir()
	shot := time.Date(2024, 7, 14, 10, 0, 0, 0, time.Local)
	japan := filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 Japan")
	writeFile(t, filepath.Join(nasDir, japan, "RAW", "DSCF0100.RAF"), "a", time.Date(2024, 7, 13, 9, 0, 0, 0, time.Local))
	writeFile(t, filepath.Join(nasDir, japan, "RAW", "DSCF0200.RAF"), "b", time.Date(2024, 7, 16, 9, 0, 0, 0, time.Local))
	writeFile(t, filepath.Join(nasDir, "Fujifilm X-T2", "2024", "2024-07", "RAW", "DSCF0001.RAF"), "c", shot) // month folder: no event

	items := []Item{{Name: "DSCF0150.RAF", Size: 5, Model: "X-T2", Date: "2024-07-14", Taken: shot, ModTime: shot}}
	nas := ScanEvents(nasDir, Parents(items, cfg), cfg.ExportFolder)
	if len(nas) != 1 || nas[0].Folder != japan || nas[0].First != "2024-07-13" || nas[0].Last != "2024-07-16" {
		t.Fatalf("ScanEvents: %+v", nas)
	}

	p := BuildPlan(items, cfg, Options{NASEvents: nas})
	if len(p.Existing) != 1 || !p.Existing[0].NAS {
		t.Errorf("Existing: %+v, erwartet das Japan-Event als nur auf dem NAS", p.Existing)
	}
	if got := p.Suggest["2024-07-14"]; got != "2024-07-13 Japan" {
		t.Fatalf("Vorschlag: %q", got)
	}
	p = BuildPlan(items, cfg, Options{NASEvents: nas, Events: map[string]string{"2024-07-14": "2024-07-13 Japan"}})
	if got := p.Items[0].Folder; got != japan {
		t.Errorf("Ordner: %s, erwartet %s (derselbe Pfad wie auf dem NAS)", got, japan)
	}
}

// Days with only locally deleted photos don't get a NAS folder suggested,
// but they do get a local one (there "deleted" is correct).
func TestSuggestSkipsDeletedOnlyForNAS(t *testing.T) {
	parent := filepath.Join("Fujifilm X-T2", "2026")
	items := []Item{
		{Name: "a.RAF", Date: "2026-11-13", Status: StatusDeleted},
		{Name: "b.RAF", Date: "2026-11-14", Status: StatusDeleted},
		{Name: "c.RAF", Date: "2026-11-14", Status: StatusNew},
	}
	parentOf := map[string][]string{"2026-11-13": {parent}, "2026-11-14": {parent}}
	newDays := map[string]bool{"2026-11-14": true}
	nas := []ExistingEvent{{Folder: filepath.Join(parent, "2026-11-12 Herbst"), Event: "2026-11-12 Herbst", First: "2026-11-12", Last: "2026-11-17", NAS: true}}
	got := suggestEvents(items, parentOf, nas, nil, nil, newDays)
	if want := map[string]string{"2026-11-14": "2026-11-12 Herbst"}; !maps.Equal(got, want) {
		t.Errorf("NAS-Ordner: %v, erwartet %v (13.11. hat nur gelöschte Fotos)", got, want)
	}
	local := slices.Clone(nas)
	local[0].NAS = false
	got = suggestEvents(items, parentOf, local, nil, nil, newDays)
	if want := map[string]string{"2026-11-13": "2026-11-12 Herbst", "2026-11-14": "2026-11-12 Herbst"}; !maps.Equal(got, want) {
		t.Errorf("lokaler Ordner: %v, erwartet %v", got, want)
	}
}
