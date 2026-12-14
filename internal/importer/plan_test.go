package importer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

// Tabellengetriebene Tests sind in Go üblich: eine Liste von Fällen, eine Schleife.
func TestFolderFor(t *testing.T) {
	it := Item{Camera: "Fujifilm X-T2", Date: "2024-07-15"}
	starts := map[string]string{"Hochzeit": "2024-07-13", "Was? AC/DC:": "2024-07-14"}
	cases := []struct {
		event, grouping string
		want            []string
	}{
		{"", config.GroupByMonth, []string{"2024-07"}},
		{"", config.GroupByDay, []string{"2024-07-15"}},
		{"Hochzeit", config.GroupByMonth, []string{"2024-07-13 Hochzeit"}},
		{"2023-12-30 Silvester", config.GroupByMonth, []string{"2023-12-30 Silvester"}}, // bestehender Ordner, eigenes Jahr
		{"Was? AC/DC:", config.GroupByMonth, []string{"2024-07-14 Was_ AC_DC"}},         // kein Unterordner durch "/"
	}
	for _, c := range cases {
		cfg := config.Default()
		cfg.NoEventGrouping = c.grouping
		year := c.want[0][:4]
		want := filepath.Join(append([]string{"Fujifilm X-T2", year}, c.want...)...)
		if got := folderFor(it, c.event, starts, cfg); got != want {
			t.Errorf("%q/%s: got %q, want %q", c.event, c.grouping, got, want)
		}
	}
}

// Mehrere Tage mit gleichem Event → ein Ordner; Tage ohne Event → Monatsordner.
func TestBuildPlanGrouping(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	items := []Item{
		{Name: "a.RAF", Model: "X-T2", Date: "2024-07-13"},
		{Name: "b.RAF", Model: "X-T2", Date: "2024-07-15"},
		{Name: "c.RAF", Model: "X-T2", Date: "2024-07-02"},
		{Name: "d.RAF", Model: "X-T2", Date: "2024-07-28"},
	}
	events := map[string]string{"2024-07-13": "Italien", "2024-07-15": "Italien"}
	p := BuildPlan(items, cfg, Options{Events: events})

	base := filepath.Join(cfg.WorkDir, "Fujifilm X-T2", "2024")
	want := []string{
		filepath.Join(base, "2024-07-13 Italien", "RAW", "a.RAF"),
		filepath.Join(base, "2024-07-13 Italien", "RAW", "b.RAF"),
		filepath.Join(base, "2024-07", "RAW", "c.RAF"),
		filepath.Join(base, "2024-07", "RAW", "d.RAF"),
	}
	for i, w := range want {
		if p.Items[i].Dest != w {
			t.Errorf("item %d: got %q, want %q", i, p.Items[i].Dest, w)
		}
	}

	cfg.NoEventGrouping = config.GroupByDay
	p = BuildPlan(items, cfg, Options{Events: events})
	if w := filepath.Join(base, "2024-07-02", "RAW", "c.RAF"); p.Items[2].Dest != w {
		t.Errorf("day mode: got %q, want %q", p.Items[2].Dest, w)
	}
}

func TestValidateEvents(t *testing.T) {
	items := []Item{{Date: "2024-12-30"}, {Date: "2025-01-02"}, {Date: "2024-11-03"}}
	if err := ValidateEvents(items, map[string]string{"2024-11-03": "Herbst", "2024-12-30": "Herbst"}); err != nil {
		t.Errorf("monatsübergreifend sollte erlaubt sein: %v", err)
	}
	if err := ValidateEvents(items, map[string]string{"2024-12-30": "Silvester", "2025-01-02": "Silvester"}); err == nil {
		t.Error("jahresübergreifend sollte abgelehnt werden")
	}
}

// Layout bestimmt die oberen Ebenen, Unterordner sind einzeln abschaltbar.
func TestBuildPlanLayout(t *testing.T) {
	items := []Item{{Name: "a.RAF", Model: "X-T2", Date: "2024-07-13", Kind: "raw"}}
	cases := []struct {
		layout, photo string
		want          []string
	}{
		{config.LayoutCameraYear, "RAW", []string{"Fujifilm X-T2", "2024", "2024-07-13 Italien", "RAW"}},
		{config.LayoutYearCamera, "RAW", []string{"2024", "Fujifilm X-T2", "2024-07-13 Italien", "RAW"}},
		{config.LayoutYear, "", []string{"2024", "2024-07-13 Italien"}},
	}
	for _, c := range cases {
		cfg := config.Default()
		cfg.WorkDir = t.TempDir()
		cfg.Layout, cfg.PhotoFolder = c.layout, c.photo
		p := BuildPlan(items, cfg, Options{Events: map[string]string{"2024-07-13": "Italien"}})
		want := filepath.Join(append([]string{cfg.WorkDir}, append(c.want, "a.RAF")...)...)
		if p.Items[0].Dest != want {
			t.Errorf("%s: got %q, want %q", c.layout, p.Items[0].Dest, want)
		}
	}
}

// Bestehende Event-Ordner werden erkannt, vorgeschlagen und unverändert weiterverwendet.
func TestExistingEvents(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	base := filepath.Join(cfg.WorkDir, "Fujifilm X-T2", "2024")
	event := "2024-07-13 Japan - Tokyo"

	// früherer Import: zwei Fotos vom 13. und 15.07., dazu ein späterer Export
	put := func(rel, date string) {
		p := filepath.Join(base, event, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		tm, _ := time.Parse("2006-01-02 15:04", date+" 12:00")
		if err := os.Chtimes(p, tm, tm); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join("RAW", "DSCF0001.RAF"), "2024-07-13")
	put(filepath.Join("RAW", "DSCF0002.RAF"), "2024-07-15")
	put(filepath.Join("Export", "DSCF0001.jpg"), "2024-09-01") // darf den Zeitraum nicht verlängern
	put(filepath.Join("RAW", "DSCF0002.JPG"), "2024-12-01")    // in Lightroom bearbeitet – auch nicht
	if err := os.MkdirAll(filepath.Join(base, "2024-07"), 0o755); err != nil {
		t.Fatal(err)
	}

	items := []Item{
		{Name: "DSCF0003.RAF", Model: "X-T2", Date: "2024-07-14"}, // im Zeitraum → Vorschlag
		{Name: "DSCF0004.RAF", Model: "X-T2", Date: "2024-07-20"}, // danach → kein Vorschlag
	}
	p := BuildPlan(items, cfg, Options{})
	if len(p.Existing) != 1 {
		t.Fatalf("existing: got %+v, want genau den Event-Ordner", p.Existing)
	}
	ex := p.Existing[0]
	if ex.Event != event || ex.First != "2024-07-13" || ex.Last != "2024-07-15" || ex.Files != 3 {
		t.Errorf("existing: got %+v", ex)
	}
	if p.Suggest["2024-07-14"] != event || p.Suggest["2024-07-20"] != "" {
		t.Errorf("suggest: got %v", p.Suggest)
	}

	// Tag dem bestehenden Event zuordnen: landet im selben Ordner, Name bleibt.
	p = BuildPlan(items, cfg, Options{Events: map[string]string{"2024-07-14": event, "2024-07-20": event}})
	for _, it := range p.Items {
		if want := filepath.Join(base, event, "RAW", it.Name); it.Dest != want || !it.FolderExists {
			t.Errorf("%s: got %q (exists %v), want %q", it.Name, it.Dest, it.FolderExists, want)
		}
	}

	// Bestehendes Event aus 2024 passt nicht zu einem Tag aus 2025.
	if err := ValidateEvents([]Item{{Date: "2025-01-02"}}, map[string]string{"2025-01-02": event}); err == nil {
		t.Error("Tag aus anderem Jahr in bestehendem Event sollte abgelehnt werden")
	}
}
