package meta

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"time"
)

// A minimal TIFF/EXIF reader. Almost all RAW formats (CR2, RW2, ORF, NEF, DNG)
// are TIFF files internally, just with a slightly different "magic number".
// JPEGs and RAF/CR3 contain TIFF blocks at certain positions.
//
// TIFF structure in short:
//   Header (8 bytes): "II" (little endian) or "MM" (big endian), magic, offset to IFD0
//   IFD  = Image File Directory: count (2 bytes) + n entries of 12 bytes each
//   Entry: tag (2) | type (2) | count (4) | value or offset (4)
// All offsets are relative to the start of the TIFF header (base).

const (
	tagModel            = 0x0110
	tagDateTime         = 0x0132
	tagOrientation      = 0x0112 // 1 = normal, 3 = 180°, 6 = 90° clockwise, 8 = 90° counterclockwise
	tagExifIFD          = 0x8769
	tagDateTimeOriginal = 0x9003
	tagSubIFDs          = 0x014A // further IFDs, e.g. thumbnails in NEF/DNG
	tagThumbOffset      = 0x0201 // JPEGInterchangeFormat: offset of an embedded JPEG
	tagThumbLength      = 0x0202 // JPEGInterchangeFormatLength
	tagJpgFromRaw       = 0x002E // Panasonic RW2: embedded JPEG (offset + length)
	typeASCII           = 2
	typeLong            = 4
	exifDateLayout      = "2006:01:02 15:04:05"
)

var errNotTIFF = errors.New("kein TIFF-Header")

type tiffResult struct {
	model    string
	original time.Time // DateTimeOriginal (capture time, preferred)
	modified time.Time // DateTime (Fallback)
	thumbs   []jpegRef // embedded JPEGs (thumbnails), absolute offsets
	// orientation says how the image must be rotated for display. Cameras
	// always store pixels (and thumbnail) in landscape and only remember the rotation.
	orientation int
}

// jpegRef points to an embedded JPEG in the file.
type jpegRef struct{ off, n int64 }

// parseTIFF reads model and date from a TIFF block starting at base.
func parseTIFF(r io.ReaderAt, base int64) (tiffResult, error) {
	var res tiffResult
	hdr := make([]byte, 8)
	if _, err := r.ReadAt(hdr, base); err != nil {
		return res, err
	}
	// binary.ByteOrder is an interface – LittleEndian and BigEndian
	// both implement it. So we only need the rest of the code once.
	var bo binary.ByteOrder
	switch string(hdr[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return res, errNotTIFF
	}
	// Magic is deliberately ignored: 42 = TIFF, 0x55 = Panasonic RW2,
	// "RO"/"RS" = Olympus ORF. The IFD structure is the same for all.
	ifd := int64(bo.Uint32(hdr[4:8]))

	visited := map[int64]bool{} // protection against broken files with endless loops
	queue := []int64{ifd}
	for len(queue) > 0 && len(visited) < 16 {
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
	if res.model == "" && res.original.IsZero() && res.modified.IsZero() && len(res.thumbs) == 0 {
		return res, errors.New("keine EXIF-Daten gefunden")
	}
	return res, nil
}

// readIFD reads an IFD, fills res and returns offsets of sub-IFDs –
// including the next IFD in the chain (IFD1 usually carries the thumbnail).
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
	var thumbOff, thumbLen int64
	for i := range n {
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
		case tagOrientation:
			if o := int(bo.Uint16(e[8:10])); o >= 1 && o <= 8 && res.orientation == 0 {
				res.orientation = o
			}
		case tagExifIFD:
			sub = append(sub, int64(bo.Uint32(e[8:12])))
		case tagSubIFDs:
			sub = append(sub, readLongs(r, base, e, bo, typ, count)...)
		case tagThumbOffset:
			thumbOff = int64(bo.Uint32(e[8:12]))
		case tagThumbLength:
			thumbLen = int64(bo.Uint32(e[8:12]))
		case tagJpgFromRaw:
			if count > 4 {
				res.thumbs = append(res.thumbs, jpegRef{base + int64(bo.Uint32(e[8:12])), int64(count)})
			}
		}
	}
	if thumbOff > 0 && thumbLen > 0 {
		res.thumbs = append(res.thumbs, jpegRef{base + thumbOff, thumbLen})
	}
	// After the entries comes the offset of the next IFD (0 = end of the chain).
	next := make([]byte, 4)
	if _, err := r.ReadAt(next, base+off+2+int64(n)*12); err == nil {
		sub = append(sub, int64(bo.Uint32(next)))
	}
	return sub, nil
}

// readLongs reads a list of 32-bit values (e.g. SubIFD offsets).
func readLongs(r io.ReaderAt, base int64, e []byte, bo binary.ByteOrder, typ uint16, count uint32) []int64 {
	if typ != typeLong || count == 0 || count > 16 {
		return nil
	}
	if count == 1 {
		return []int64{int64(bo.Uint32(e[8:12]))}
	}
	raw := make([]byte, count*4)
	if _, err := r.ReadAt(raw, base+int64(bo.Uint32(e[8:12]))); err != nil {
		return nil
	}
	out := make([]int64, count)
	for i := range out {
		out[i] = int64(bo.Uint32(raw[i*4:]))
	}
	return out
}

// readASCII reads a text value. Up to 4 bytes it is stored directly in the entry,
// otherwise the entry holds an offset.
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

// parseExifDate parses "2024:07:13 18:22:01". EXIF (usually) has no time zone,
// so we interpret the time as local time – just as the camera displays it.
func parseExifDate(s string) (time.Time, error) {
	if len(s) > 19 {
		s = s[:19]
	}
	return time.ParseInLocation(exifDateLayout, s, time.Local)
}
