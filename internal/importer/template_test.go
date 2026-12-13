package importer

import (
	"path/filepath"
	"testing"
)

// Tabellengetriebene Tests sind in Go üblich: eine Liste von Fällen, eine Schleife.
func TestRenderTemplate(t *testing.T) {
	tpl := `{Kamera}\{Jahr}\{Datum} {Event}\RAW`
	cases := []struct {
		event string
		want  string
	}{
		{"Hochzeit", filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 Hochzeit", "RAW")},
		{"", filepath.Join("Fujifilm X-T2", "2024", "2024-07-13", "RAW")},
		{"Was? Wo:", filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 Was_ Wo", "RAW")},
	}
	for _, c := range cases {
		got := RenderTemplate(tpl, "Fujifilm X-T2", "2024-07-13", c.event)
		if got != c.want {
			t.Errorf("event %q: got %q, want %q", c.event, got, c.want)
		}
	}
}

func TestRenderTemplateMonthName(t *testing.T) {
	got := RenderTemplate(`{Jahr}\{MonatName}\{Datum} {Event}`, "X", "2024-03-02", "")
	want := filepath.Join("2024", "März", "2024-03-02")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
