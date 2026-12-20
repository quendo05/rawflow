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

// ErrNoThumbnail: the file has no embedded thumbnail (e.g. videos).
var ErrNoThumbnail = errors.New("kein Vorschaubild in der Datei")

const (
	maxThumb   = 4 << 20   // we never read more than this – protection against broken length fields
	smallThumb = 256 << 10 // up to this size a JPEG counts as "small enough" for a tile
)

// Thumbnail returns an embedded preview JPEG. Almost every camera puts one
// in the file (usually 160×120 pixels, ~10 KB) – so we don't have to shrink
// anything ourselves and read only a few kilobytes instead of the whole file.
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
			// As a last resort the embedded preview JPEG itself (larger, but always there).
			refs = append(refs, jpegRef{off, n})
		}
	case ".cr3":
		refs = cr3Thumbs(f)
	default: // TIFF-based RAWs: CR2, NEF, ARW, DNG, RW2, ORF
		if res, err := parseTIFF(f, 0); err == nil {
			refs = res.thumbs
		}
	}
	return pickThumb(f, refs)
}

// jpegThumbs looks for the EXIF thumbnail in an (embedded) JPEG.
func jpegThumbs(r io.ReaderAt, start int64) []jpegRef {
	base, err := findExif(r, start)
	if err != nil {
		return nil
	}
	res, _ := parseTIFF(r, base)
	return res.thumbs
}

// cr3Thumbs: Canon stores a 160×120 JPEG in the CR3 box "THMB".
// Layout: type "THMB" | version+flags (4) | width (2) | height (2) | length (4) | 4 bytes | JPEG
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

// pickThumb takes the smallest valid JPEG that is enough for a tile.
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
		if b[0] != 0xFF || b[1] != 0xD8 { // every JPEG starts with FF D8
			continue
		}
		// Large preview JPEG (e.g. RW2, NEF)? Then it usually contains
		// another small one – that's better for tiles.
		if ref.n > smallThumb {
			if small, err := pickThumb(bytes.NewReader(b), jpegThumbs(bytes.NewReader(b), 0)); err == nil {
				return small, nil
			}
		}
		return b, nil
	}
	return nil, ErrNoThumbnail
}
