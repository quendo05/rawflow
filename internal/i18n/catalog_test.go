package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// goKeys: alle Texte, die der Go-Code übersetzen lässt – i18n.T, Errorf,
// Sprintf, Error und die Fehlermeldungen der Jobs (j.fail übersetzt selbst).
var goCall = regexp.MustCompile(`(?:\bi18n\.(?:T|Errorf|Sprintf|Error)|\.fail)\(("(?:[^"\\]|\\.)*")`)

// Texte, die als Variable übergeben werden (archive/check.go: noAnswer, tooSlow;
// web/server.go: pickTitles).
var goConstKeys = []string{
	"keine Antwort nach %s – ist das NAS eingeschaltet und mit dem Netzwerk verbunden?",
	"Event-Ordner nach %s noch nicht gelesen – das NAS antwortet, aber sehr langsam",
	"Arbeitsordner wählen",
	"Standard-Quelle (SD-Karte) wählen",
	"NAS-Ordner wählen",
}

func goKeys(t *testing.T) map[string]string {
	t.Helper()
	keys := map[string]string{}
	for _, k := range goConstKeys {
		keys[k] = "archive/check.go"
	}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "dist" || strings.HasPrefix(d.Name(), ".")) && p != root {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range goCall.FindAllSubmatch(src, -1) {
			s, err := strconv.Unquote(string(m[1]))
			if err != nil {
				t.Errorf("%s: %s: %v", p, m[1], err)
				continue
			}
			if strings.ContainsFunc(goVerb.ReplaceAllString(s, ""), isLetter) {
				keys[s] = p
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func isLetter(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || strings.ContainsRune("äöüÄÖÜß", r)
}

// TestCatalogComplete: Jeder Text, den der Go-Code übersetzen lässt, steht in der Tabelle.
func TestCatalogComplete(t *testing.T) {
	for k, file := range goKeys(t) {
		if _, ok := en[k]; !ok {
			t.Errorf("%s: keine Übersetzung für %q", file, k)
		}
	}
}

var (
	goVerb = regexp.MustCompile(`%[-+#0-9.]*[a-zA-Z%]`) // ohne Leerzeichen-Flag: "{0} % belegt"
	jsArg  = regexp.MustCompile(`\{\d\}`)
)

// TestCatalogPlaceholders: Die Übersetzung hat dieselben Platzhalter wie das Original
// (%s, %w … in derselben Reihenfolge; {0}, {1} … in beliebiger).
func TestCatalogPlaceholders(t *testing.T) {
	for de, s := range en {
		if a, b := strings.Join(goVerb.FindAllString(de, -1), " "), strings.Join(goVerb.FindAllString(s, -1), " "); a != b {
			t.Errorf("%q: Platzhalter %q, Übersetzung %q", de, a, b)
		}
		count := func(s string) map[string]int {
			c := map[string]int{}
			for _, m := range jsArg.FindAllString(s, -1) {
				c[m]++
			}
			return c
		}
		a, b := count(de), count(s)
		for k := range a {
			if b[k] == 0 {
				t.Errorf("%q: %s fehlt in %q", de, k, s)
			}
		}
		for k := range b {
			if a[k] == 0 {
				t.Errorf("%q: %s gibt es im Original nicht", de, k)
			}
		}
		if strings.Count(de, "|") != strings.Count(s, "|") {
			t.Errorf("%q: Einzahl|Mehrzahl passt nicht zu %q", de, s)
		}
	}
}

func TestResolve(t *testing.T) {
	for _, c := range []struct{ setting, accept, want string }{
		{"de", "en-US,en;q=0.9", German},
		{"en", "de-DE", English},
		{"", "de-DE,de;q=0.9,en;q=0.8", German},
		{"", "de", German},
		{"", "en-GB,de;q=0.5", English},
		{"", "fr-FR,fr;q=0.9", English},
		{"", "deu", English}, // kein Sprach-Tag für Deutsch
		{"unbekannt", "de-AT", German},
	} {
		if got := Resolve(c.setting, c.accept); got != c.want {
			t.Errorf("Resolve(%q, %q) = %q, erwartet %q", c.setting, c.accept, got, c.want)
		}
	}
	// RAWFLOW_LANG ersetzt nur die Systemsprache: Einstellung und Browser gehen vor.
	for _, c := range []struct{ env, setting, accept, want string }{
		{"en", "", "", English},
		{"de", "", "", German},
		{"en", "de", "", German},
		{"en", "", "de-DE", German},
	} {
		t.Setenv("RAWFLOW_LANG", c.env)
		if got := Resolve(c.setting, c.accept); got != c.want {
			t.Errorf("RAWFLOW_LANG=%s: Resolve(%q, %q) = %q, erwartet %q", c.env, c.setting, c.accept, got, c.want)
		}
	}
}

func TestTranslate(t *testing.T) {
	defer Set(German)
	const e = Error("NAS-Ordner nicht erreichbar")
	Set(English)
	if got := e.Error(); got != en[string(e)] {
		t.Errorf("Error() auf Englisch: %q", got)
	}
	if got := T("gibt es nicht in der Tabelle"); got != "gibt es nicht in der Tabelle" {
		t.Errorf("unbekannter Text: %q", got)
	}
	Set(German)
	if got := e.Error(); got != string(e) {
		t.Errorf("Error() auf Deutsch: %q", got)
	}
}
