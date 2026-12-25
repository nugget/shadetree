package site

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"github.com/nugget/shadetree/internal/validation"
)

// PrepareIndicator converts a square PNG up to 64 pixels wide to a white
// silhouette that the dashboard can tint. Transparent artwork supplies its
// own alpha channel. For opaque images dark ink on white becomes opaque ink
// on clear. Only the new pixels survive, including on a second conversion.
func PrepareIndicator(data []byte) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != cfg.Height || cfg.Width > 64 {
		return nil, validation.Error("use a square PNG up to 64 pixels wide")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, validation.Error("expected a complete indicator PNG")
	}
	mask := image.NewNRGBA(img.Bounds())
	draw.Draw(mask, mask.Bounds(), img, image.Point{}, draw.Src)
	opaque := mask.Opaque()
	var clear, ink bool
	for y := range cfg.Height {
		for x := range cfg.Width {
			pixel := mask.NRGBAAt(x, y)
			alpha := pixel.A
			if opaque {
				gray, _ := color.GrayModel.Convert(pixel).(color.Gray)
				alpha = 255 - gray.Y
			}
			clear = clear || alpha < 64
			ink = ink || alpha > 191
			mask.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: alpha})
		}
	}
	if !clear || !ink {
		return nil, validation.Error("use a distinct shape on a transparent background or dark ink on white")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, mask); err != nil {
		return nil, fmt.Errorf("encode indicator PNG: %w", err)
	}
	if buf.Len() > 8192 {
		return nil, validation.Error("the re-encoded indicator must fit in 8 KiB")
	}
	return buf.Bytes(), nil
}
