package importer

import "syscall"

// hide markiert die Datei unter Windows als versteckt – wie desktop.ini. Klappt
// es nicht, ist das kein Fehler: Die Datei funktioniert auch sichtbar.
func hide(path string) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	attrs, err := syscall.GetFileAttributes(p)
	if err != nil {
		return
	}
	_ = syscall.SetFileAttributes(p, attrs|syscall.FILE_ATTRIBUTE_HIDDEN)
}
