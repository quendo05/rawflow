package i18n

import "golang.org/x/sys/windows"

// systemLanguage: die Anzeigesprache von Windows, z. B. "de-DE".
func systemLanguage() string {
	if l, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(l) > 0 {
		return l[0]
	}
	return envLanguage()
}
