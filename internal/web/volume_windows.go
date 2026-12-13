//go:build windows

package web

import (
	"syscall"
	"unsafe"
)

// Windows-Funktionen direkt aus kernel32.dll – so braucht rawflow kein Zusatzpaket.
var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procVolumeInfo    = kernel32.NewProc("GetVolumeInformationW")
	procDiskFreeSpace = kernel32.NewProc("GetDiskFreeSpaceExW")
)

// volumeInfo liefert Name, Dateisystem, Größe und freien Platz eines Laufwerks (z. B. `D:\`).
// Felder, die Windows nicht liefert, bleiben leer bzw. 0.
func volumeInfo(root string) (label, fs string, size, free int64) {
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	var name, fsName [261]uint16 // MAX_PATH + 1
	ok, _, _ := procVolumeInfo.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)),
		0, 0, 0, // Seriennummer, max. Namenslänge, Flags: brauchen wir nicht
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
