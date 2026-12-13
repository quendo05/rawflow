package meta

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"time"
)

// Ein minimaler TIFF/EXIF-Leser. Fast alle RAW-Formate (CR2, RW2, ORF, NEF, DNG)
// sind intern TIFF-Dateien, nur mit leicht abweichender "Magic Number".
// JPEGs und RAF/CR3 enthalten TIFF-Blöcke an bestimmten Stellen.
//
// TIFF-Aufbau in Kurzform:
//   Header (8 Byte): "II" (little endian) oder "MM" (big endian), Magic, Offset zum IFD0
//   IFD  = Image File Directory: Anzahl (2 Byte) + n Einträge à 12 Byte
//   Eintrag: Tag (2) | Typ (2) | Anzahl (4) | Wert oder Offset (4)
// Alle Offsets sind relativ zum Anfang des TIFF-Headers (base).

const (
	tagModel            = 0x0110
	tagDateTime         = 0x0132
	tagExifIFD          = 0x8769
	tagDateTimeOriginal = 0x9003
	typeASCII           = 2
	exifDateLayout      = "2006:01:02 15:04:05"
)

var errNotTIFF = errors.New("kein TIFF-Header")

type tiffResult struct {
	model    string
	original time.Time // DateTimeOriginal (Aufnahmezeit, bevorzugt)
	modified time.Time // DateTime (Fallback)
}

// parseTIFF liest Modell und Datum aus einem TIFF-Block, der bei base beginnt.
func parseTIFF(r io.ReaderAt, base int64) (tiffResult, error) {
	var res tiffResult
	hdr := make([]byte, 8)
	if _, err := r.ReadAt(hdr, base); err != nil {
		return res, err
	}
	// binary.ByteOrder ist ein Interface – LittleEndian und BigEndian
	// implementieren es beide. So brauchen wir den Rest des Codes nur einmal.
	var bo binary.ByteOrder
	switch string(hdr[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return res, errNotTIFF
	}
	// Magic wird bewusst ignoriert: 42 = TIFF, 0x55 = Panasonic RW2,
	// "RO"/"RS" = Olympus ORF. Die IFD-Struktur ist bei allen gleich.
	ifd := int64(bo.Uint32(hdr[4:8]))

	visited := map[int64]bool{} // Schutz gegen kaputte Dateien mit Endlosschleifen
	queue := []int64{ifd}
	for len(queue) > 0 && len(visited) < 8 {
		off := queue[0]
		queue = queue[1:]
		if off == 0 || visited[off] {
			continue
		}
		visited[off] = true
		sub, err := readIFD(r, base, off, bo, &res)
		if err != nil {
			continue
		}
		queue = append(queue, sub...)
	}
	if res.model == "" && res.original.IsZero() && res.modified.IsZero() {
		return res, errors.New("keine EXIF-Daten gefunden")
	}
	return res, nil
}

// readIFD liest ein IFD, füllt res und gibt Offsets von Unter-IFDs zurück.
func readIFD(r io.ReaderAt, base, off int64, bo binary.ByteOrder, res *tiffResult) ([]int64, error) {
	cnt := make([]byte, 2)
	if _, err := r.ReadAt(cnt, base+off); err != nil {
		return nil, err
	}
	n := int(bo.Uint16(cnt))
	if n == 0 || n > 1000 {
		return nil, errors.New("unplausible IFD-Größe")
	}
	buf := make([]byte, n*12)
	if _, err := r.ReadAt(buf, base+off+2); err != nil {
		return nil, err
	}
	var sub []int64
	for i := 0; i < n; i++ {
		e := buf[i*12 : i*12+12]
		tag := bo.Uint16(e[0:2])
		typ := bo.Uint16(e[2:4])
		count := bo.Uint32(e[4:8])
		switch tag {
		case tagModel:
			if s, ok := readASCII(r, base, e, bo, typ, count); ok && res.model == "" {
				res.model = s
			}
		case tagDateTime:
			if s, ok := readASCII(r, base, e, bo, typ, count); ok {
				if t, err := parseExifDate(s); err == nil && res.modified.IsZero() {
					res.modified = t
				}
			}
		case tagDateTimeOriginal:
			if s, ok := readASCII(r, base, e, bo, typ, count); ok {
				if t, err := parseExifDate(s); err == nil && res.original.IsZero() {
					res.original = t
				}
			}
		case tagExifIFD:
			sub = append(sub, int64(bo.Uint32(e[8:12])))
		}
	}
	return sub, nil
}

// readASCII liest einen Text-Wert. Bis 4 Byte steht er direkt im Eintrag,
// sonst steht dort ein Offset.
func readASCII(r io.ReaderAt, base int64, e []byte, bo binary.ByteOrder, typ uint16, count uint32) (string, bool) {
	if typ != typeASCII || count == 0 || count > 256 {
		return "", false
	}
	var raw []byte
	if count <= 4 {
		raw = e[8 : 8+count]
	} else {
		raw = make([]byte, count)
		if _, err := r.ReadAt(raw, base+int64(bo.Uint32(e[8:12]))); err != nil {
			return "", false
		}
	}
	s := strings.TrimRight(string(raw), "\x00 ")
	return strings.TrimSpace(s), s != ""
}

// parseExifDate parst "2024:07:13 18:22:01". EXIF kennt (meist) keine Zeitzone,
// also interpretieren wir die Zeit als Ortszeit – so wie die Kamera sie anzeigt.
func parseExifDate(s string) (time.Time, error) {
	if len(s) > 19 {
		s = s[:19]
	}
	return time.ParseInLocation(exifDateLayout, s, time.Local)
}
