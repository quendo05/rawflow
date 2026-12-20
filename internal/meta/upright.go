package meta

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
)

// maxUpright: Upright doesn't rotate larger images (≈ 2 megapixels).
const maxUpright = 2_000_000

// ErrTooLarge: Upright doesn't rotate images this large.
var ErrTooLarge = errors.New("Bild zu groß zum Drehen")

// Upright rotates a thumbnail (JPEG) upright according to the EXIF orientation:
// 3 = 180°, 6 = 90° clockwise, 8 = 90° counterclockwise. Embedded
// thumbnails are never stored rotated – without this, portrait photos would lie
// on their side. Other values return b unchanged.
func Upright(b []byte, orientation int) ([]byte, error) {
	if orientation != 3 && orientation != 6 && orientation != 8 {
		return b, nil
	}
	// As a last resort the "thumbnail" is the large embedded preview: rotating
	// it costs a lot of memory – then rather leave it unrotated.
	if c, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil || c.Width*c.Height > maxUpright {
		return nil, ErrTooLarge
	}
	src, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r := src.Bounds()
	w, h := r.Dx(), r.Dy()
	var dst *image.RGBA
	if orientation == 3 {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
	} else {
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			c := src.At(r.Min.X+x, r.Min.Y+y)
			switch orientation {
			case 3:
				dst.Set(w-1-x, h-1-y, c)
			case 6: // top becomes right
				dst.Set(h-1-y, x, c)
			case 8: // top becomes left
				dst.Set(y, w-1-x, c)
			}
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
