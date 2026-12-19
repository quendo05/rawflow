// Package i18n übersetzt die Texte von rawflow ins Englische. Geschrieben wird
// weiter auf Deutsch: Der deutsche Text ist zugleich der Schlüssel in der
// englischen Tabelle (en.go). Fehlt dort ein Eintrag, bleibt es Deutsch – das
// fängt TestCatalogComplete ab.
//
// Die Sprache gilt für den ganzen Prozess: rawflow hat genau einen Nutzer, und
// der Server stellt sie bei jeder Anfrage aus Einstellung und Browser ein (Set).
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

// Die Sprachen der Oberfläche. Alles außer Deutsch ist Englisch.
const (
	German  = "de"
	English = "en"
)

var english atomic.Bool

// Set stellt die Sprache ein, in der T übersetzt.
func Set(lang string) { english.Store(lang == English) }

// Current ist die eingestellte Sprache.
func Current() string {
	if english.Load() {
		return English
	}
	return German
}

// Resolve bestimmt die Sprache: die Einstellung ("de" oder "en"), bei "" (wie
// das System) die erste Sprache aus dem Accept-Language-Header des Browsers,
// ohne den die des Betriebssystems.
func Resolve(setting, acceptLanguage string) string {
	switch setting {
	case German, English:
		return setting
	}
	first, _, _ := strings.Cut(acceptLanguage, ",")
	if first = strings.TrimSpace(first); first == "" || first == "*" {
		// RAWFLOW_LANG legt die Systemsprache fest, z. B. für Tests, die deutsche Meldungen prüfen.
		if first = os.Getenv("RAWFLOW_LANG"); first == "" {
			first = systemLanguage()
		}
	}
	return of(first)
}

// of macht aus einem Sprach-Tag ("de-AT", "en_US.UTF-8", "fr") eine der beiden Sprachen.
func of(tag string) string {
	tag = strings.ToLower(tag)
	if tag == "de" || strings.HasPrefix(tag, "de-") || strings.HasPrefix(tag, "de_") || strings.HasPrefix(tag, "de;") {
		return German
	}
	return English
}

// envLanguage: die Sprache aus den Umgebungsvariablen (Linux, macOS im Terminal).
func envLanguage() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" && v != "C" && v != "POSIX" {
			return v
		}
	}
	return ""
}

// T übersetzt einen deutschen Text in die eingestellte Sprache.
func T(de string) string {
	if english.Load() {
		if s, ok := en[de]; ok {
			return s
		}
	}
	return de
}

// Errorf ist fmt.Errorf mit übersetztem Format.
func Errorf(format string, a ...any) error { return fmt.Errorf(T(format), a...) }

// Sprintf ist fmt.Sprintf mit übersetztem Format.
func Sprintf(format string, a ...any) string { return fmt.Sprintf(T(format), a...) }

// Error ist ein fester Fehler (wie errors.New), dessen Text erst beim Ausgeben
// übersetzt wird – Paketvariablen entstehen, bevor die Sprache feststeht.
// errors.Is funktioniert wie gewohnt: Gleicher Text ist derselbe Fehler.
type Error string

func (e Error) Error() string { return T(string(e)) }

// Catalog liefert die englische Tabelle für die Oberfläche (app.js übersetzt damit).
func Catalog() map[string]string { return en }
