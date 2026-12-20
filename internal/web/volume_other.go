//go:build !windows

package web

import (
	"path/filepath"
	"syscall"
)

// volumeInfo: on macOS/Linux the name is simply the folder name under /Volumes.
// We leave the file system empty here – it's only extra information.
func volumeInfo(root string) (label, fs string, size, free int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err == nil {
		size = int64(st.Blocks) * int64(st.Bsize)
		free = int64(st.Bavail) * int64(st.Bsize)
	}
	return filepath.Base(root), "", size, free
}

// cardID: a serial number like on Windows isn't readily available here.
// Empty means: the history is cleaned up by age only, not per card.
func cardID(src string) string { return "" }
