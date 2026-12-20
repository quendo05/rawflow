package web

import (
	"html"
	"regexp"
	"strings"

	"github.com/quendo05/rawflow/internal/i18n"
)

// Translating index.html: text between tags and the attributes that are shown
// or read aloud. index.html is our own simple file (no scripts in it, comments
// without < and >) – a regular expression is enough for that.
var (
	pageText = regexp.MustCompile(`>([^<]+)<`)
	pageAttr = regexp.MustCompile(`(\s)(title|placeholder|aria-label)="([^"]*)"`) // not data-title=…
)

// pageKey: the text as it appears in the table – without line breaks and indentation.
func pageKey(s []byte) string {
	return strings.Join(strings.Fields(html.UnescapeString(string(s))), " ")
}

// translatePage replaces every text on the page that the English table knows.
// Leading and trailing whitespace stays as it is.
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

// pageTexts: all texts on the page containing letters – the ones that need translating.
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
