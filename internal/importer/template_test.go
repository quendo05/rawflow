package importer

import (
	"path/filepath"
	"testing"

	"github.com/quendo05/rawflow/internal/config"
)

// Tabellengetriebene Tests sind in Go üblich: eine Liste von Fällen, eine Schleife.
func TestRenderTemplate(t *testing.T) {
	tpl := `{Kamera}\{Jahr}\{Datum} {Event}\RAW`
	cases := []struct {
		date  FolderDate
		event string
		want  string
	}{
		{DayDate("2024-07-13"), "Hochzeit", filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 Hochzeit", "RAW")},
		{DayDate("2024-07-13"), "", filepath.Join("Fujifilm X-T2", "2024", "2024-07-13", "RAW")},
		{DayDate("2024-07-13"), "Was? Wo:", filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 Was_ Wo", "RAW")},
		{MonthDate("2024-07-13"), "", filepath.Join("Fujifilm X-T2", "2024", "2024-07", "RAW")},
		{RangeDate("2024-07-13", "2024-07-20"), "Italien", filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 bis 07-20 Italien", "RAW")},
		{RangeDate("2024-12-30", "2025-01-02"), "Silvester", filepath.Join("Fujifilm X-T2", "2024", "2024-12-30 bis 2025-01-02 Silvester", "RAW")},
	}
	for _, c := range cases {
		got := RenderTemplate(tpl, "Fujifilm X-T2", c.date, c.event)
		if got != c.want {
			t.Errorf("%+v %q: got %q, want %q", c.date, c.event, got, c.want)
		}
	}
}

func TestRenderTemplateMonthName(t *testing.T) {
	got := RenderTemplate(`{Jahr}\{MonatName}\{Datum} {Event}`, "X", DayDate("2024-03-02"), "")
	want := filepath.Join("2024", "März", "2024-03-02")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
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
	p := BuildPlan(items, cfg, events)

	base := filepath.Join(cfg.WorkDir, "Fujifilm X-T2", "2024")
	want := []string{
		filepath.Join(base, "2024-07-13 bis 07-15 Italien", "RAW", "a.RAF"),
		filepath.Join(base, "2024-07-13 bis 07-15 Italien", "RAW", "b.RAF"),
		filepath.Join(base, "2024-07", "RAW", "c.RAF"),
		filepath.Join(base, "2024-07", "RAW", "d.RAF"),
	}
	for i, w := range want {
		if p.Items[i].Dest != w {
			t.Errorf("item %d: got %q, want %q", i, p.Items[i].Dest, w)
		}
	}

	cfg.NoEventGrouping = config.GroupByDay
	p = BuildPlan(items, cfg, events)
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
