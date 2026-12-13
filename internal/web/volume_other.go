//go:build !windows

package web

import (
	"path/filepath"
	"syscall"
)

// volumeInfo: auf macOS/Linux ist der Name einfach der Ordnername unter /Volumes.
// Das Dateisystem lassen wir hier leer – das ist nur eine Zusatzinfo.
func volumeInfo(root string) (label, fs string, size, free int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err == nil {
		size = int64(st.Blocks) * int64(st.Bsize)
		free = int64(st.Bavail) * int64(st.Bsize)
	}
	return filepath.Base(root), "", size, free
}

// cardID: Eine Seriennummer wie unter Windows gibt es hier nicht ohne Weiteres.
// Leer heißt: Die Historie räumt nur nach Alter auf, nicht pro Karte.
func cardID(src string) string { return "" }
