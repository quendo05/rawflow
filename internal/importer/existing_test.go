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

// writeFile legt eine Datei mit Inhalt und Änderungsdatum an.
func writeFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper() // Fehler werden der aufrufenden Zeile zugeordnet, nicht dieser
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

// runJobWith importiert wie runJob, trägt dabei aber in die Historie h ein.
func runJobWith(t *testing.T, plan Plan, h *History, card string) Progress {
	t.Helper()
	job := Start(plan, h, card)
	for job.Snapshot().Running {
		time.Sleep(10 * time.Millisecond)
	}
	p := job.Snapshot()
	// Die Dauer steht nach dem Ende fest und läuft nicht weiter (20 ms: länger als
	// ein Uhr-Tick unter Windows, sonst sähe man das Weiterlaufen nicht).
	time.Sleep(20 * time.Millisecond)
	if p.Seconds < 0 || job.Snapshot().Seconds != p.Seconds {
		t.Errorf("Dauer %v, danach %v – soll nach dem Ende stehen bleiben", p.Seconds, job.Snapshot().Seconds)
	}
	return p
}

// Importierte Fotos werden ordnerunabhängig erkannt und nie doppelt kopiert –
// auch nicht nach Umstellen auf Tagesordner oder Zuordnen zu einem Event.
func TestImportedFilesStayWhereTheyAre(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	day := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	month := filepath.Join(cfg.WorkDir, "Unbekannt", "2024", "2024-07", "RAW")

	// a.JPG wurde schon (monatlich) importiert, b.JPG ist neu vom selben Tag.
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
		want := filepath.Join(month, "b.JPG") // ohne Event: zum Rest des Tages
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

	// Import fasst nur die neue Datei an.
	pr := runJob(t, BuildPlan(items, cfg, Options{}))
	if pr.Total != 1 || pr.Copied != 1 || pr.Skipped != 1 || len(pr.Errors) > 0 {
		t.Errorf("progress %+v", pr)
	}
}

// Gleicher Name + gleiche Größe, aber anderes Datum (Zähler übergelaufen):
// per Hash prüfen und als eigenes Foto mit Suffix kopieren.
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
	// Hash-Prüfung (3 Byte) + Kopie (3 Byte): Der Balken endet genau bei 100 %.
	if pr.Copied != 1 || pr.Skipped != 0 || len(pr.Errors) > 0 || pr.Bytes != 6 || pr.TotalBytes != 6 {
		t.Errorf("progress %+v", pr)
	}
	if b, err := os.ReadFile(filepath.Join(month, "DSCF0001_1.JPG")); err != nil || string(b) != "neu" {
		t.Errorf("neues Foto sollte als DSCF0001_1.JPG landen: %q, %v", b, err)
	}

	// Dieselbe Karte nochmal: Die Kopie mit _1 wird wiedererkannt, nichts wird kopiert.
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
		"IMG_1234.CR3":   {"img_1234.cr3", "img.cr3"}, // harmloser Zweitname
		"_1.JPG":         {"_1.jpg"},
	}
	for name, want := range cases {
		if got := nameKeys(name); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

// In Lightroom bearbeitete Fotos (andere Größe, neues Datum) werden über die
// EXIF-Aufnahmezeit erkannt; gleicher Name mit anderer Aufnahmezeit ist ein anderes Foto.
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
			taken = shot.AddDate(-1, 0, 0) // Zähler übergelaufen: anderes Foto
		}
		return meta.Info{Model: "X-T2", Taken: taken}, nil
	}}
	items := []Item{
		{Name: "DSCF0005.JPG", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot, ModTime: shot},
		{Name: "DSCF0006.JPG", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot.Add(time.Second), ModTime: shot},
	}
	h := &History{}
	h.Add(mustFolderID(t, cfg.WorkDir), "", time.Now(), items[0]) // stand schon in der Historie – darf trotzdem nicht "gelöscht" sein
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

// Übersprungene Tage werden nicht kopiert, und das Event heißt nach dem
// ersten Tag, der wirklich importiert wird.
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
	// Der Monatsordner von c.JPG entsteht nicht, also auch kein Export-Ordner darin.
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

	// Alle Tage des Events übersprungen: Der Ordner braucht trotzdem einen Namen.
	cfg.WorkDir = t.TempDir() // frisch, sonst ist b.JPG vom Import oben schon da
	p = BuildPlan(items, cfg, Options{Events: events, Skip: map[string]bool{"2024-07-13": true, "2024-07-14": true}})
	if got := filepath.Base(p.Items[1].Folder); got != "2024-07-13 Urlaub" {
		t.Errorf("alles übersprungen: Ordner %q", got)
	}
}

// Ein bloß gleicher Name (Zähler übergelaufen) zieht den Tag nicht in den alten Ordner.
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

// Wird eine Kamera entfernt oder ihr Ordnername geändert, bleiben ihre schon
// importierten Fotos "vorhanden" – und neue landen dort, wo der Tag schon liegt.
// Der Vorschlag für die Kamera ist der Ordner, in dem ihre Fotos liegen.
func TestRenamedCameraStaysRecognised(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	shot := time.Date(2024, 7, 13, 18, 22, 1, 0, time.Local)
	// "Fuji" statt "Fujifilm X-T2" aus der Liste: So zeigt der Test, dass der
	// Vorschlag aus dem vorhandenen Ordner kommt.
	old := filepath.Join(cfg.WorkDir, "Fuji", "2024", "2024-07", "RAW", "DSCF0001.RAF")
	writeFile(t, old, "abc", shot)
	items := []Item{
		{Name: "DSCF0001.RAF", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot, ModTime: shot},
		{Name: "DSCF0002.RAF", Size: 3, Model: "X-T2", Date: "2024-07-13", Taken: shot, ModTime: shot},
	}
	h := &History{}
	h.Add(mustFolderID(t, cfg.WorkDir), "", time.Now(), items[0])

	cfg.Cameras = map[string]string{} // Kamera entfernt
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

	cfg.Cameras = map[string]string{"X-T2": "Fuji X-T2"} // umbenannt
	p = BuildPlan(items, cfg, Options{History: h})
	if a := p.Items[0]; a.Status != StatusDuplicate {
		t.Fatalf("umbenannt: %+v", a)
	}
	if b := p.Items[1]; b.Status != StatusNew || b.Folder != filepath.Join("Fuji", "2024", "2024-07") {
		t.Errorf("neues Foto vom selben Tag: %+v, erwartet im alten Ordner", b)
	}
}

// Zwei Kameras, gleiche Dateinamen (zwei Fujis zählen beide DSCFxxxx): Das Foto
// der zweiten Kamera ist neu, selbst bei gleicher Aufnahmesekunde. Es landet im
// eigenen Kameraordner – im selben Event wie die erste Kamera an diesem Tag.
func TestSameNameTwoCameras(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	cfg.Cameras["X-T3"] = "Fujifilm X-T3"
	shot := time.Date(2024, 7, 13, 18, 22, 1, 0, time.Local)
	japan := filepath.Join(cfg.WorkDir, "Fujifilm X-T2", "2024", "2024-07-13 Japan", "RAW")
	writeFile(t, filepath.Join(japan, "DSCF0001.JPG"), "x-t2", shot)
	writeFile(t, filepath.Join(japan, "DSCF0002.RAF"), "x-t2 raw", shot) // sicher importiert (Größe + Zeit)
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

// Event-Ordner vom NAS: Gibt es sie lokal auch, wächst nur der Zeitraum; sonst
// kommen sie als "nur auf dem NAS" dazu.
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

// Ein Tag, der in ein Event fällt, das nur auf dem NAS liegt, wird ihm
// vorgeschlagen – und landet lokal unter genau dem Pfad, den es auf dem NAS hat.
func TestNASEventSuggested(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	nasDir := t.TempDir()
	shot := time.Date(2024, 7, 14, 10, 0, 0, 0, time.Local)
	japan := filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 Japan")
	writeFile(t, filepath.Join(nasDir, japan, "RAW", "DSCF0100.RAF"), "a", time.Date(2024, 7, 13, 9, 0, 0, 0, time.Local))
	writeFile(t, filepath.Join(nasDir, japan, "RAW", "DSCF0200.RAF"), "b", time.Date(2024, 7, 16, 9, 0, 0, 0, time.Local))
	writeFile(t, filepath.Join(nasDir, "Fujifilm X-T2", "2024", "2024-07", "RAW", "DSCF0001.RAF"), "c", shot) // Monatsordner: kein Event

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

// Tage nur mit lokal gelöschten Fotos bekommen keinen NAS-Ordner vorgeschlagen,
// einen lokalen aber schon (dort stimmt "gelöscht").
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
