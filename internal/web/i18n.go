package web

import (
	"html"
	"regexp"
	"strings"

	"github.com/quendo05/rawflow/internal/i18n"
)

// index.html übersetzen: Text zwischen Tags und die Attribute, die man sieht
// oder vorgelesen bekommt. index.html ist unsere eigene, schlichte Datei (keine
// Skripte darin, Kommentare ohne < und >) – dafür reicht ein regulärer Ausdruck.
var (
	pageText = regexp.MustCompile(`>([^<]+)<`)
	pageAttr = regexp.MustCompile(`(\s)(title|placeholder|aria-label)="([^"]*)"`) // nicht data-title=…
)

// pageKey: der Text so, wie er in der Tabelle steht – ohne Zeilenumbrüche und Einrückung.
func pageKey(s []byte) string {
	return strings.Join(strings.Fields(html.UnescapeString(string(s))), " ")
}

// translatePage ersetzt jeden Text der Seite, den die englische Tabelle kennt.
// Leerraum davor und dahinter bleibt, wie er ist.
func translatePage(page []byte) []byte {
	page = pageText.ReplaceAllFunc(page, func(m []byte) []byte {
		inner := m[1 : len(m)-1]
		en, ok := i18n.Catalog()[pageKey(inner)]
		if !ok {
			return m
		}
		lead := inner[:len(inner)-len(strings.TrimLeft(string(inner), " \t\r\n"))]
		trail := inner[len(strings.TrimRight(string(inner), " \t\r\n")):]
		return []byte(">" + string(lead) + html.EscapeString(en) + string(trail) + "<")
	})
	return pageAttr.ReplaceAllFunc(page, func(m []byte) []byte {
		sub := pageAttr.FindSubmatch(m)
		en, ok := i18n.Catalog()[pageKey(sub[3])]
		if !ok {
			return m
		}
		return []byte(string(sub[1]) + string(sub[2]) + `="` + html.EscapeString(en) + `"`)
	})
}

// pageTexts: alle Texte der Seite mit Buchstaben – die, die übersetzt werden müssen.
func pageTexts(page []byte) []string {
	var out []string
	add := func(s []byte) {
		if k := pageKey(s); strings.ContainsFunc(k, isLetter) {
			out = append(out, k)
		}
	}
	for _, m := range pageText.FindAllSubmatch(page, -1) {
		add(m[1])
	}
	for _, m := range pageAttr.FindAllSubmatch(page, -1) {
		add(m[3])
	}
	return out
}

func isLetter(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || strings.ContainsRune("äöüÄÖÜß", r)
}
