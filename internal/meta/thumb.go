package meta

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ErrNoThumbnail: Die Datei hat kein eingebettetes Vorschaubild (z. B. Videos).
var ErrNoThumbnail = errors.New("kein Vorschaubild in der Datei")

const (
	maxThumb   = 4 << 20   // größer lesen wir nie – Schutz gegen kaputte Längenangaben
	smallThumb = 256 << 10 // bis hierhin gilt ein JPEG als "klein genug" für eine Kachel
)

// Thumbnail liefert ein eingebettetes Vorschau-JPEG. Fast jede Kamera legt eins
// in die Datei (meist 160×120 Pixel, ~10 KB) – wir müssen also nichts selbst
// verkleinern und lesen nur wenige Kilobyte statt der ganzen Datei.
func Thumbnail(path string) ([]byte, error) {
	if KindOf(path) == KindVideo {
		return nil, ErrNoThumbnail
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var refs []jpegRef
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		refs = jpegThumbs(f, 0)
	case ".raf":
		hdr := make([]byte, 92)
		if _, err := f.ReadAt(hdr, 0); err == nil && bytes.HasPrefix(hdr, []byte("FUJIFILMCCD-RAW")) {
			off := int64(binary.BigEndian.Uint32(hdr[84:88]))
			n := int64(binary.BigEndian.Uint32(hdr[88:92]))
			refs = jpegThumbs(f, off)
			// Notfalls das eingebettete Vorschau-JPEG selbst (größer, aber immer da).
			refs = append(refs, jpegRef{off, n})
		}
	case ".cr3":
		refs = cr3Thumbs(f)
	default: // TIFF-basierte RAWs: CR2, NEF, ARW, DNG, RW2, ORF
		if res, err := parseTIFF(f, 0); err == nil {
			refs = res.thumbs
		}
	}
	return pickThumb(f, refs)
}

// jpegThumbs sucht in einem (eingebetteten) JPEG nach dem EXIF-Vorschaubild.
func jpegThumbs(r io.ReaderAt, start int64) []jpegRef {
	base, err := findExif(r, start)
	if err != nil {
		return nil
	}
	res, _ := parseTIFF(r, base)
	return res.thumbs
}

// cr3Thumbs: Canon legt in der CR3-Box "THMB" ein 160×120-JPEG ab.
// Aufbau: Typ "THMB" | Version+Flags (4) | Breite (2) | Höhe (2) | Länge (4) | 4 Byte | JPEG
func cr3Thumbs(r io.ReaderAt) []jpegRef {
	buf := make([]byte, 1<<20)
	n, err := r.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	buf = buf[:n]
	i := bytes.Index(buf, []byte("THMB"))
	if i < 0 || i+20 > len(buf) {
		return nil
	}
	size := int64(binary.BigEndian.Uint32(buf[i+12 : i+16]))
	return []jpegRef{{int64(i + 20), size}}
}

// pickThumb nimmt das kleinste gültige JPEG, das für eine Kachel reicht.
func pickThumb(r io.ReaderAt, refs []jpegRef) ([]byte, error) {
	slices.SortFunc(refs, func(a, b jpegRef) int { return cmp.Compare(a.n, b.n) })
	for _, ref := range refs {
		if ref.n < 128 || ref.n > maxThumb || ref.off <= 0 {
			continue
		}
		b := make([]byte, ref.n)
		if _, err := r.ReadAt(b, ref.off); err != nil {
			continue
		}
		if b[0] != 0xFF || b[1] != 0xD8 { // jedes JPEG beginnt mit FF D8
			continue
		}
		// Großes Vorschau-JPEG (z. B. RW2, NEF)? Dann steckt darin meist
		// nochmal ein kleines – das ist für Kacheln besser.
		if ref.n > smallThumb {
			if small, err := pickThumb(bytes.NewReader(b), jpegThumbs(bytes.NewReader(b), 0)); err == nil {
				return small, nil
			}
		}
		return b, nil
	}
	return nil, ErrNoThumbnail
}
