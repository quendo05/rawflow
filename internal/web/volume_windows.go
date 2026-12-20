//go:build windows

package web

import (
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Windows functions straight from kernel32.dll – so rawflow needs no extra package.
var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procVolumeInfo    = kernel32.NewProc("GetVolumeInformationW")
	procDiskFreeSpace = kernel32.NewProc("GetDiskFreeSpaceExW")
	procVolumePath    = kernel32.NewProc("GetVolumePathNameW")
)

// cardID recognizes a card again, no matter which drive letter it is mounted
// under: file system serial number + path of the source on it, e.g. "1A2B-3C4D:\"
// for the whole card. Formatting creates a new serial number – for rawflow it is
// then a new card. The path distinguishes two source folders on the same disk.
// Empty if Windows doesn't provide the information.
func cardID(src string) string {
	abs, err := filepath.Abs(src)
	if err != nil {
		return ""
	}
	p, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return ""
	}
	var root [261]uint16
	if ok, _, _ := procVolumePath.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&root[0])), uintptr(len(root))); ok == 0 {
		return ""
	}
	r := syscall.UTF16ToString(root[:]) // e.g. "D:\"
	rp, err := syscall.UTF16PtrFromString(r)
	if err != nil {
		return ""
	}
	var serial uint32
	if ok, _, _ := procVolumeInfo.Call(uintptr(unsafe.Pointer(rp)), 0, 0, uintptr(unsafe.Pointer(&serial)), 0, 0, 0, 0); ok == 0 {
		return ""
	}
	// Some cameras (e.g. the Fujifilm X-T2) write no serial number at all when
	// formatting: every card then has 0000-0000. That doesn't tell cards apart –
	// rawflow would delete card B's entries when importing card A.
	// So rather "unknown": then the history is cleaned up by age only.
	if serial == 0 {
		return ""
	}
	rel := strings.TrimRight(strings.ToLower(abs[min(len(r), len(abs)):]), "\\/")
	return fmt.Sprintf("%04X-%04X:\\%s", serial>>16, serial&0xFFFF, rel)
}

// volumeInfo returns the name, file system, size and free space of a drive (e.g. `D:\`).
// Fields that Windows doesn't provide stay empty or 0.
func volumeInfo(root string) (label, fs string, size, free int64) {
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	var name, fsName [261]uint16 // MAX_PATH + 1
	ok, _, _ := procVolumeInfo.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)),
		0, 0, 0, // serial number, max. name length, flags: we don't need them
		uintptr(unsafe.Pointer(&fsName[0])), uintptr(len(fsName)),
	)
	if ok != 0 {
		label, fs = syscall.UTF16ToString(name[:]), syscall.UTF16ToString(fsName[:])
	}
	var avail, total, totalFree uint64
	ok, _, _ = procDiskFreeSpace.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&totalFree)),
	)
	if ok != 0 {
		size, free = int64(total), int64(totalFree)
	}
	return
}
