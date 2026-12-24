package site

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"

	"github.com/nugget/shadetree/internal/validation"
)

// Asset identifies a public image independently of any private archive upload.
type Asset string

// Supported image slots. Only the header logo can be rectangular.
const (
	Logo     Asset = "logo"
	Logomark Asset = "logomark"
	Favicon  Asset = "favicon"
	AppIcon  Asset = "app-icon"
	// MaxImageBytes bounds both uploaded and re-encoded PNGs.
	MaxImageBytes = 2 << 20
)

//go:embed icon/png/icon-180.png
var mark []byte

//go:embed icon/png/icon-60.png
var favicon []byte

//go:embed icon/png/icon-1024.png
var appIcon []byte

// Default returns shared read-only PNG data, or nil for an unknown slot.
func (a Asset) Default() []byte {
	switch a {
	case Logo, Logomark:
		return mark
	case Favicon:
		return favicon
	case AppIcon:
		return appIcon
	}
	return nil
}

// Prepare decodes a bounded upload and returns a new public PNG containing
// only pixels. Ancillary metadata and trailing bytes never reach clients.
func (a Asset) Prepare(data []byte) ([]byte, error) {
	if a.Default() == nil {
		return nil, validation.Error("expected a supported site image")
	}
	return preparePNG(data, a != Logo)
}

// PrepareProfilePicture returns a new square PNG containing only pixels.
// Both the upload and the result must fit in [MaxImageBytes]. Neither side
// may exceed 2048 pixels. Profile pictures have no public asset slot.
func PrepareProfilePicture(data []byte) ([]byte, error) {
	return preparePNG(data, true)
}

func preparePNG(data []byte, square bool) ([]byte, error) {
	if len(data) > MaxImageBytes {
		return nil, validation.Error("expected a PNG image up to 2 MiB")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, validation.Error("expected a PNG image")
	}
	if cfg.Width > 2048 || cfg.Height > 2048 {
		return nil, validation.Error("images may be at most 2048 pixels on each side")
	}
	if square && cfg.Width != cfg.Height {
		return nil, validation.Error("expected a square PNG image")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, validation.Error("expected a complete PNG image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode PNG image: %w", err)
	}
	if buf.Len() > MaxImageBytes {
		return nil, validation.Error("the re-encoded PNG must fit in 2 MiB")
	}
	return buf.Bytes(), nil
}
