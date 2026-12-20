package i18n

import "golang.org/x/sys/windows"

// systemLanguage: the Windows display language, e.g. "de-DE".
func systemLanguage() string {
	if l, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(l) > 0 {
		return l[0]
	}
	return envLanguage()
}
