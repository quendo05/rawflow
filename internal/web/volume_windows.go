//go:build windows

package web

import (
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Windows-Funktionen direkt aus kernel32.dll – so braucht rawflow kein Zusatzpaket.
var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procVolumeInfo    = kernel32.NewProc("GetVolumeInformationW")
	procDiskFreeSpace = kernel32.NewProc("GetDiskFreeSpaceExW")
	procVolumePath    = kernel32.NewProc("GetVolumePathNameW")
)

// cardID erkennt eine Karte wieder, egal unter welchem Laufwerksbuchstaben sie
// steckt: Seriennummer des Dateisystems + Pfad der Quelle darauf, z. B. "1A2B-3C4D:\"
// für die ganze Karte. Formatieren erzeugt eine neue Seriennummer – für rawflow ist
// es dann eine neue Karte. Der Pfad unterscheidet zwei Quellordner auf derselben Platte.
// Leer, wenn Windows die Angaben nicht liefert.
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
	r := syscall.UTF16ToString(root[:]) // z. B. "D:\"
	rp, err := syscall.UTF16PtrFromString(r)
	if err != nil {
		return ""
	}
	var serial uint32
	if ok, _, _ := procVolumeInfo.Call(uintptr(unsafe.Pointer(rp)), 0, 0, uintptr(unsafe.Pointer(&serial)), 0, 0, 0, 0); ok == 0 {
		return ""
	}
	// Manche Kameras (z. B. die Fujifilm X-T2) schreiben beim Formatieren gar keine
	// Seriennummer: Jede Karte hat dann 0000-0000. Das unterscheidet keine Karten –
	// rawflow würde beim Einlesen von Karte A die Einträge von Karte B löschen.
	// Also lieber "unbekannt": Dann räumt die Historie nur nach Alter auf.
	if serial == 0 {
		return ""
	}
	rel := strings.TrimRight(strings.ToLower(abs[min(len(r), len(abs)):]), "\\/")
	return fmt.Sprintf("%04X-%04X:\\%s", serial>>16, serial&0xFFFF, rel)
}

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
