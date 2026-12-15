package meta

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
)

// maxUpright: größere Bilder dreht Upright nicht (≈ 2 Megapixel).
const maxUpright = 2_000_000

// ErrTooLarge: Upright dreht so große Bilder nicht.
var ErrTooLarge = errors.New("Bild zu groß zum Drehen")

// Upright dreht ein Vorschaubild (JPEG) nach der EXIF-Ausrichtung aufrecht:
// 3 = 180°, 6 = 90° im Uhrzeigersinn, 8 = 90° dagegen. Eingebettete
// Vorschaubilder sind nie gedreht gespeichert – ohne das lägen Hochformat-Fotos
// auf der Seite. Andere Werte geben b unverändert zurück.
func Upright(b []byte, orientation int) ([]byte, error) {
	if orientation != 3 && orientation != 6 && orientation != 8 {
		return b, nil
	}
	// Notfalls ist das "Vorschaubild" die große eingebettete Vorschau: Die zu
	// drehen kostet viel Speicher – dann lieber ungedreht.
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
			case 6: // oben wird rechts
				dst.Set(h-1-y, x, c)
			case 8: // oben wird links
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
