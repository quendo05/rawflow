// Package i18n translates rawflow's texts into English. The texts are still
// written in German in the code: the German text doubles as the key in the
// English table (en.go). If an entry is missing there, it stays German – that
// is caught by TestCatalogComplete.
//
// The language applies to the whole process: rawflow has exactly one user, and
// the server sets it on every request from the setting and the browser (Set).
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

// The UI languages. Everything other than German is English.
const (
	German  = "de"
	English = "en"
)

var english atomic.Bool

// Set sets the language T translates into.
func Set(lang string) { english.Store(lang == English) }

// Current is the selected language.
func Current() string {
	if english.Load() {
		return English
	}
	return German
}

// Resolve determines the language: the setting ("de" or "en"), for "" (follow
// the system) the first language from the browser's Accept-Language header,
// without it the operating system's.
func Resolve(setting, acceptLanguage string) string {
	switch setting {
	case German, English:
		return setting
	}
	first, _, _ := strings.Cut(acceptLanguage, ",")
	if first = strings.TrimSpace(first); first == "" || first == "*" {
		// RAWFLOW_LANG sets the system language, e.g. for tests that check German messages.
		if first = os.Getenv("RAWFLOW_LANG"); first == "" {
			first = systemLanguage()
		}
	}
	return of(first)
}

// of turns a language tag ("de-AT", "en_US.UTF-8", "fr") into one of the two languages.
func of(tag string) string {
	tag = strings.ToLower(tag)
	if tag == "de" || strings.HasPrefix(tag, "de-") || strings.HasPrefix(tag, "de_") || strings.HasPrefix(tag, "de;") {
		return German
	}
	return English
}

// envLanguage: the language from the environment variables (Linux, macOS in the terminal).
func envLanguage() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" && v != "C" && v != "POSIX" {
			return v
		}
	}
	return ""
}

// T translates a German text into the selected language.
func T(de string) string {
	if english.Load() {
		if s, ok := en[de]; ok {
			return s
		}
	}
	return de
}

// Errorf is fmt.Errorf with a translated format.
func Errorf(format string, a ...any) error { return fmt.Errorf(T(format), a...) }

// Sprintf is fmt.Sprintf with a translated format.
func Sprintf(format string, a ...any) string { return fmt.Sprintf(T(format), a...) }

// Error is a fixed error (like errors.New) whose text is only translated when
// it is output – package variables are created before the language is known.
// errors.Is works as usual: the same text is the same error.
type Error string

func (e Error) Error() string { return T(string(e)) }

// Catalog returns the English table for the UI (app.js translates with it).
func Catalog() map[string]string { return en }
