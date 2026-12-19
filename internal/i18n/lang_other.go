//go:build !windows

package i18n

// systemLanguage: die Sprache aus den Umgebungsvariablen, z. B. "de_DE.UTF-8".
func systemLanguage() string { return envLanguage() }
