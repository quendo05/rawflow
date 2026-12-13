// Package meta liest Kameramodell und Aufnahmedatum aus Foto- und Videodateien –
// in reinem Go, ohne exiftool. Unterstützt: JPG, RAF (Fujifilm), CR2/CR3 (Canon),
// RW2 (Panasonic), ORF (Olympus), NEF/ARW/DNG (TIFF-basiert), MP4/MOV.
package meta

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Kind unterscheidet Dateiarten.
type Kind string

const (
	KindRAW   Kind = "raw"
	KindJPEG  Kind = "jpeg"
	KindVideo Kind = "video"
	KindOther Kind = ""
)

// Info ist das Ergebnis für eine Datei.
type Info struct {
	Model string    // EXIF-Modell, z. B. "X-T2" (leer, falls unbekannt)
	Taken time.Time // Aufnahmezeitpunkt
	// DateFromFile ist true, wenn kein Datum in der Datei stand und wir
	// auf das Änderungsdatum des Dateisystems ausweichen mussten.
	DateFromFile bool
	Kind         Kind
	Orientation  int // EXIF-Drehung (0/1 = normal, 3, 6, 8), für die Vorschau
}

var extKinds = map[string]Kind{
	".jpg": KindJPEG, ".jpeg": KindJPEG, ".hif": KindJPEG, ".heic": KindJPEG,
	".raf": KindRAW, ".cr2": KindRAW, ".cr3": KindRAW, ".rw2": KindRAW,
	".orf": KindRAW, ".nef": KindRAW, ".arw": KindRAW, ".dng": KindRAW,
	".mp4": KindVideo, ".mov": KindVideo, ".mts": KindVideo, ".m2ts": KindVideo,
}

// KindOf ordnet eine Datei anhand der Endung ein.
func KindOf(path string) Kind {
	return extKinds[strings.ToLower(filepath.Ext(path))]
}

// Read liest die Metadaten. Schlägt das Parsen fehl, gibt es trotzdem
// ein brauchbares Ergebnis (Datum aus dem Dateisystem) und keinen Fehler –
// ein Import soll an einer exotischen Datei nicht scheitern.
func Read(path string) (Info, error) {
	info := Info{Kind: KindOf(path)}
	f, err := os.Open(path)
	if err != nil {
		return info, err
	}
	// defer führt Close aus, wenn die Funktion endet – egal über welchen return.
	defer f.Close()

	var res tiffResult
	var perr error
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		res, perr = parseJPEG(f, 0)
	case ".raf":
		res, perr = parseRAF(f)
	case ".cr3":
		res, perr = parseCR3(f)
	case ".mp4", ".mov":
		var t time.Time
		t, perr = parseMP4(f)
		res.original = t
	default:
		res, perr = parseTIFF(f, 0)
	}
	_ = perr // Fehler bewusst geschluckt, siehe oben

	info.Model = res.model
	info.Orientation = res.orientation
	info.Taken = res.original
	if info.Taken.IsZero() {
		info.Taken = res.modified
	}
	if info.Taken.IsZero() {
		st, err := f.Stat()
		if err != nil {
			return info, err
		}
		info.Taken = st.ModTime()
		info.DateFromFile = true
	}
	return info, nil
}

// parseJPEG sucht das APP1-Segment mit "Exif\0\0" und liest den TIFF-Block darin.
func parseJPEG(r io.ReaderAt, start int64) (tiffResult, error) {
	base, err := findExif(r, start)
	if err != nil {
		return tiffResult{}, err
	}
	return parseTIFF(r, base)
}

// findExif liefert den Anfang des TIFF-Blocks im EXIF-Segment eines JPEGs.
func findExif(r io.ReaderAt, start int64) (int64, error) {
	b := make([]byte, 4)
	if _, err := r.ReadAt(b[:2], start); err != nil || b[0] != 0xFF || b[1] != 0xD8 {
		return 0, errors.New("kein JPEG")
	}
	pos := start + 2
	for i := 0; i < 64; i++ {
		if _, err := r.ReadAt(b, pos); err != nil {
			return 0, err
		}
		if b[0] != 0xFF {
			return 0, errors.New("ungültiger JPEG-Marker")
		}
		marker := b[1]
		size := int64(binary.BigEndian.Uint16(b[2:4]))
		if marker == 0xDA || marker == 0xD9 { // Start of Scan / End: danach kommen Bilddaten
			break
		}
		if marker == 0xE1 {
			hdr := make([]byte, 6)
			if _, err := r.ReadAt(hdr, pos+4); err == nil && string(hdr) == "Exif\x00\x00" {
				return pos + 10, nil
			}
		}
		pos += 2 + size
	}
	return 0, errors.New("kein EXIF im JPEG")
}

// parseRAF: Fujifilm-RAW. Der Header beginnt mit "FUJIFILMCCD-RAW"; an Byte 84
// steht (big endian) der Offset eines eingebetteten JPEGs, das die EXIF-Daten trägt.
func parseRAF(r io.ReaderAt) (tiffResult, error) {
	hdr := make([]byte, 92)
	if _, err := r.ReadAt(hdr, 0); err != nil {
		return tiffResult{}, err
	}
	if !bytes.HasPrefix(hdr, []byte("FUJIFILMCCD-RAW")) {
		return tiffResult{}, errors.New("kein RAF")
	}
	jpegOff := int64(binary.BigEndian.Uint32(hdr[84:88]))
	return parseJPEG(r, jpegOff)
}

// parseCR3: Canon CR3 ist ein ISO-Media-Container (wie MP4). Die EXIF-Daten
// liegen in den Boxen "CMT1" (IFD0, Modell) und "CMT2" (Exif-IFD, Datum),
// jeweils als vollständiger TIFF-Block. Die Boxen stehen weit vorne in der Datei,
// daher reicht es, das erste MiB zu durchsuchen.
func parseCR3(r io.ReaderAt) (tiffResult, error) {
	buf := make([]byte, 1<<20)
	n, err := r.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return tiffResult{}, err
	}
	buf = buf[:n]
	var res tiffResult
	for _, box := range []string{"CMT1", "CMT2"} {
		i := bytes.Index(buf, []byte(box))
		if i < 0 {
			continue
		}
		part, err := parseTIFF(r, int64(i+4))
		if err != nil {
			continue
		}
		if res.model == "" {
			res.model = part.model
		}
		if res.original.IsZero() {
			res.original = part.original
		}
		if res.modified.IsZero() {
			res.modified = part.modified
		}
	}
	if res.model == "" && res.original.IsZero() {
		return res, errors.New("keine CR3-Metadaten")
	}
	return res, nil
}

// parseMP4 liest die Erstellungszeit aus moov/mvhd (Sekunden seit 1904-01-01 UTC).
func parseMP4(r io.ReaderAt) (time.Time, error) {
	moov, moovSize, err := findBox(r, 0, -1, "moov")
	if err != nil {
		return time.Time{}, err
	}
	mvhd, _, err := findBox(r, moov, moov+moovSize, "mvhd")
	if err != nil {
		return time.Time{}, err
	}
	b := make([]byte, 12)
	if _, err := r.ReadAt(b, mvhd); err != nil {
		return time.Time{}, err
	}
	var secs uint64
	if b[0] == 1 { // Version 1: 64-Bit-Zeitstempel
		secs = binary.BigEndian.Uint64(b[4:12])
	} else {
		secs = uint64(binary.BigEndian.Uint32(b[4:8]))
	}
	if secs == 0 {
		return time.Time{}, errors.New("mvhd ohne Zeit")
	}
	epoch := time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	return epoch.Add(time.Duration(secs) * time.Second).Local(), nil
}

// findBox sucht zwischen start und end (end<0 = Dateiende) nach einer Box
// und gibt den Offset ihres Inhalts und dessen Größe zurück.
func findBox(r io.ReaderAt, start, end int64, name string) (int64, int64, error) {
	pos := start
	h := make([]byte, 16)
	for i := 0; i < 1000 && (end < 0 || pos < end); i++ {
		if _, err := r.ReadAt(h[:8], pos); err != nil {
			return 0, 0, err
		}
		size := int64(binary.BigEndian.Uint32(h[:4]))
		typ := string(h[4:8])
		hdrLen := int64(8)
		if size == 1 { // 64-Bit-Größe folgt
			if _, err := r.ReadAt(h[8:16], pos+8); err != nil {
				return 0, 0, err
			}
			size = int64(binary.BigEndian.Uint64(h[8:16]))
			hdrLen = 16
		}
		if typ == name {
			return pos + hdrLen, size - hdrLen, nil
		}
		if size < hdrLen {
			break // size 0 = "bis Dateiende" oder kaputt
		}
		pos += size
	}
	return 0, 0, errors.New("Box " + name + " nicht gefunden")
}
