package meta

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// Ein Querformat 40×20, links oben rot, sonst blau: Nach dem Drehen muss das
// Rot in der richtigen Ecke liegen und das Bild hochkant sein.
func TestUpright(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			c := color.RGBA{0, 0, 255, 255}
			if x < 10 && y < 10 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	red := func(c color.Color) bool { r, _, b, _ := c.RGBA(); return r > 0xc000 && b < 0x4000 }
	tests := []struct {
		orientation int
		w, h        int
		x, y        int // wo das Rot danach liegt (Mitte des roten Felds)
	}{
		{1, 40, 20, 5, 5},
		{3, 40, 20, 34, 14},
		{6, 20, 40, 14, 5},
		{8, 20, 40, 5, 34},
	}
	for _, tt := range tests {
		b, err := Upright(buf.Bytes(), tt.orientation)
		if err != nil {
			t.Fatalf("%d: %v", tt.orientation, err)
		}
		got, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%d: %v", tt.orientation, err)
		}
		if r := got.Bounds(); r.Dx() != tt.w || r.Dy() != tt.h {
			t.Errorf("%d: %dx%d, erwartet %dx%d", tt.orientation, r.Dx(), r.Dy(), tt.w, tt.h)
		}
		if !red(got.At(tt.x, tt.y)) {
			t.Errorf("%d: bei (%d,%d) kein Rot", tt.orientation, tt.x, tt.y)
		}
	}
	if _, err := Upright([]byte("kein jpeg"), 6); err == nil {
		t.Error("kaputtes JPEG: kein Fehler")
	}
	buf.Reset()
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 2000, 1100)), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Upright(buf.Bytes(), 6); !errors.Is(err, ErrTooLarge) {
		t.Errorf("großes Bild: %v, erwartet ErrTooLarge", err)
	}
}
