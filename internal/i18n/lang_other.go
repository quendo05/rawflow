//go:build !windows

package i18n

// systemLanguage: the language from the environment variables, e.g. "de_DE.UTF-8".
func systemLanguage() string { return envLanguage() }
