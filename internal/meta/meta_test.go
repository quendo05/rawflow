package meta

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// buildJPEG erzeugt ein minimales JPEG mit EXIF (Model + DateTimeOriginal),
// damit der Test ohne echte Fotos im Repo auskommt.
func buildJPEG(model, date string) []byte {
	bo := binary.LittleEndian
	var t bytes.Buffer
	t.WriteString("II")
	binary.Write(&t, bo, uint16(42))
	binary.Write(&t, bo, uint32(8)) // IFD0 direkt nach dem Header
	modelB := append([]byte(model), 0)
	dateB := append([]byte(date), 0)
	// IFD0: 2 Einträge (Model, ExifIFD) = 2+24+4 Byte → Daten ab 8+30=38
	ifd0End := uint32(8 + 2 + 2*12 + 4)
	exifIFD := ifd0End + uint32(len(modelB))
	exifEnd := exifIFD + 2 + 12 + 4
	entry := func(tag, typ uint16, count, val uint32) {
		binary.Write(&t, bo, tag)
		binary.Write(&t, bo, typ)
		binary.Write(&t, bo, count)
		binary.Write(&t, bo, val)
	}
	binary.Write(&t, bo, uint16(2))
	entry(tagModel, typeASCII, uint32(len(modelB)), ifd0End)
	entry(tagExifIFD, 4, 1, exifIFD)
	binary.Write(&t, bo, uint32(0))
	t.Write(modelB)
	binary.Write(&t, bo, uint16(1))
	entry(tagDateTimeOriginal, typeASCII, uint32(len(dateB)), exifEnd)
	binary.Write(&t, bo, uint32(0))
	t.Write(dateB)

	var j bytes.Buffer
	j.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	binary.Write(&j, binary.BigEndian, uint16(2+6+t.Len()))
	j.WriteString("Exif\x00\x00")
	j.Write(t.Bytes())
	j.Write([]byte{0xFF, 0xD9})
	return j.Bytes()
}

func TestReadJPEG(t *testing.T) {
	p := filepath.Join(t.TempDir(), "test.jpg")
	if err := os.WriteFile(p, buildJPEG("X-T2", "2024:07:13 18:22:01"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2024, 7, 13, 18, 22, 1, 0, time.Local)
	if info.Model != "X-T2" || !info.Taken.Equal(want) || info.DateFromFile {
		t.Fatalf("got %+v", info)
	}
}

// RAF = Fujifilm-Header mit Offset auf ein eingebettetes JPEG.
func TestReadRAF(t *testing.T) {
	jpg := buildJPEG("X-T2", "2023:01:02 03:04:05")
	hdr := make([]byte, 160)
	copy(hdr, "FUJIFILMCCD-RAW 0201FF383501")
	binary.BigEndian.PutUint32(hdr[84:], uint32(len(hdr)))
	binary.BigEndian.PutUint32(hdr[88:], uint32(len(jpg)))
	p := filepath.Join(t.TempDir(), "test.RAF")
	os.WriteFile(p, append(hdr, jpg...), 0o644)
	info, _ := Read(p)
	if info.Model != "X-T2" || info.Taken.Year() != 2023 {
		t.Fatalf("got %+v", info)
	}
}
