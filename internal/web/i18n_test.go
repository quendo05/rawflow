package web

import (
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/quendo05/rawflow/internal/i18n"
)

// Texte von app.js: t('…'), tn(n, '…', '…') und plural(n, '…', '…') als Paar "…|…".
var (
	jsStr    = `'((?:[^'\\]|\\.)*)'`
	jsT      = regexp.MustCompile(`\bt\(` + jsStr)
	jsTn     = regexp.MustCompile(`\btn\([^']*?, ` + jsStr + `,\s*` + jsStr)
	jsPlural = regexp.MustCompile(`\bplural\([^']*?, ` + jsStr + `, ` + jsStr + `\)`)
)

// jsUnquote: '…' aus app.js als Go-Text (\\ → \, \' → ').
func jsUnquote(s string) string {
	s = strings.ReplaceAll(s, `\'`, `'`)
	u, err := strconv.Unquote(`"` + strings.ReplaceAll(s, `"`, `\"`) + `"`)
	if err != nil {
		return s
	}
	return u
}

func jsKeys(t *testing.T) []string {
	t.Helper()
	src, err := staticFS.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range jsT.FindAllSubmatch(src, -1) {
		keys = append(keys, jsUnquote(string(m[1])))
	}
	for _, m := range jsTn.FindAllSubmatch(src, -1) {
		keys = append(keys, jsUnquote(string(m[1])), jsUnquote(string(m[2])))
	}
	for _, m := range jsPlural.FindAllSubmatch(src, -1) {
		keys = append(keys, jsUnquote(string(m[1]))+"|"+jsUnquote(string(m[2])))
	}
	if len(keys) < 200 {
		t.Fatalf("nur %d Texte in app.js gefunden – stimmen die Muster noch?", len(keys))
	}
	// Jeder Aufruf muss zu einem Muster passen – sonst fehlt er hier still, z. B.
	// t(`…`), t("…") oder t(name). Ausgenommen: die Definitionen oben in app.js.
	calls := map[string]struct {
		all   *regexp.Regexp
		found int
	}{
		"t":      {regexp.MustCompile(`\bt\(`), len(jsT.FindAll(src, -1))},
		"tn":     {regexp.MustCompile(`\btn\(`), len(jsTn.FindAll(src, -1))},
		"plural": {regexp.MustCompile(`\bplural\(`), len(jsPlural.FindAll(src, -1))},
	}
	defs := map[string]int{"t": 2, "tn": 0, "plural": 0} // "// … t() übersetzt" und t(…) in tn
	for name, c := range calls {
		if all := len(c.all.FindAll(src, -1)) - defs[name]; all != c.found {
			t.Errorf("app.js: %d Aufrufe von %s(, aber nur %d mit festem Text – Übersetzung nicht prüfbar", all, name, c.found)
		}
	}
	return keys
}

// Texte der Seite, die auf Englisch gleich bleiben.
var sameInEnglish = map[string]bool{
	"rawflow": true, "NAS": true, "Import": true, "Normal": true, "System": true,
	"Deutsch": true, "English": true, "Shift": true, "F:\\": true,
}

// TestUICatalogComplete: Jeder Text der Oberfläche steht in der englischen Tabelle.
func TestUICatalogComplete(t *testing.T) {
	en := i18n.Catalog()
	for _, k := range jsKeys(t) {
		if _, ok := en[k]; !ok {
			t.Errorf("app.js: keine Übersetzung für %q", k)
		}
	}
	page, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range pageTexts(page) {
		if _, ok := en[k]; !ok && !sameInEnglish[k] {
			t.Errorf("index.html: keine Übersetzung für %q", k)
		}
	}
}

// TestIndexEnglish: Auf Englisch kommt die Seite übersetzt, mit lang="en" und
// der Tabelle für app.js; auf Deutsch unverändert.
func TestIndexEnglish(t *testing.T) {
	defer i18n.Set(i18n.German) // die übrigen Tests erwarten Deutsch
	s := newServer(t, Options{})
	get := func(lang string) string {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Accept-Language", lang)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	en := get("en-US,en;q=0.9")
	for _, want := range []string{`<html lang="en"`, ">Settings<", `placeholder="Event name, e.g. Japan - Tokyo"`, "window.EN = {"} {
		if !strings.Contains(en, want) {
			t.Errorf("englische Seite ohne %q", want)
		}
	}
	de := get("de-DE")
	for _, want := range []string{`<html lang="de"`, ">Einstellungen<"} {
		if !strings.Contains(de, want) {
			t.Errorf("deutsche Seite ohne %q", want)
		}
	}
	if strings.Contains(de, "window.EN") {
		t.Error("deutsche Seite mit Übersetzungstabelle")
	}
}
