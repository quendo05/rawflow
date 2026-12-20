package meta

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeThumb is a "JPEG" for tests: correct start/end, content doesn't matter.
func fakeThumb() []byte {
	b := append([]byte{0xFF, 0xD8}, bytes.Repeat([]byte{0xAB}, 300)...)
	return append(b, 0xFF, 0xD9)
}

// buildJPEGWithThumb: EXIF with IFD0 (Model) → IFD1 (thumbnail offset/length).
func buildJPEGWithThumb(thumb []byte) []byte {
	bo := binary.LittleEndian
	var t bytes.Buffer
	entry := func(tag, typ uint16, count, val uint32) {
		binary.Write(&t, bo, tag)
		binary.Write(&t, bo, typ)
		binary.Write(&t, bo, count)
		binary.Write(&t, bo, val)
	}
	model := []byte("X-T2\x00")
	ifd1 := uint32(8 + 2 + 2*12 + 4)                     // directly after IFD0
	thumbOff := ifd1 + 2 + 2*12 + 4 + uint32(len(model)) // after IFD1 and the model text
	t.WriteString("II")
	binary.Write(&t, bo, uint16(42))
	binary.Write(&t, bo, uint32(8))
	binary.Write(&t, bo, uint16(2)) // IFD0
	entry(tagModel, typeASCII, 4, binary.LittleEndian.Uint32(model[:4]))
	entry(tagOrientation, 3, 1, 6)  // portrait, 90° clockwise
	binary.Write(&t, bo, ifd1)      // next IFD
	binary.Write(&t, bo, uint16(2)) // IFD1
	entry(tagThumbOffset, typeLong, 1, thumbOff)
	entry(tagThumbLength, typeLong, 1, uint32(len(thumb)))
	binary.Write(&t, bo, uint32(0))
	t.Write(model)
	t.Write(thumb)

	var j bytes.Buffer
	j.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	binary.Write(&j, binary.BigEndian, uint16(2+6+t.Len()))
	j.WriteString("Exif\x00\x00")
	j.Write(t.Bytes())
	j.Write([]byte{0xFF, 0xD9})
	return j.Bytes()
}

func TestThumbnail(t *testing.T) {
	dir := t.TempDir()
	thumb := fakeThumb()
	jpg := buildJPEGWithThumb(thumb)

	// JPEG directly
	p := filepath.Join(dir, "a.JPG")
	os.WriteFile(p, jpg, 0o644)
	if got, err := Thumbnail(p); err != nil || !bytes.Equal(got, thumb) {
		t.Errorf("JPG: err %v, %d Byte", err, len(got))
	}
	if info, _ := Read(p); info.Model != "X-T2" || info.Orientation != 6 {
		t.Errorf("Modell und Drehung sollten gelesen werden, got %q / %d", info.Model, info.Orientation)
	}

	// RAF: JPEG at the offset from byte 84
	hdr := make([]byte, 160)
	copy(hdr, "FUJIFILMCCD-RAW 0201FF383501")
	binary.BigEndian.PutUint32(hdr[84:], uint32(len(hdr)))
	binary.BigEndian.PutUint32(hdr[88:], uint32(len(jpg)))
	p = filepath.Join(dir, "a.RAF")
	os.WriteFile(p, append(hdr, jpg...), 0o644)
	if got, err := Thumbnail(p); err != nil || !bytes.Equal(got, thumb) {
		t.Errorf("RAF: err %v, %d Byte", err, len(got))
	}

	// videos have no embedded thumbnail
	p = filepath.Join(dir, "a.MOV")
	os.WriteFile(p, []byte("x"), 0o644)
	if _, err := Thumbnail(p); !errors.Is(err, ErrNoThumbnail) {
		t.Errorf("MOV: got %v", err)
	}
}
