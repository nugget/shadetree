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
	// MaxImageBytes bounds both uploaded and published PNGs.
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
	if a.Default() == nil || len(data) > MaxImageBytes {
		return nil, validation.Error("expected a supported site image up to 2 MiB")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, validation.Error("expected a PNG image")
	}
	if cfg.Width > 2048 || cfg.Height > 2048 {
		return nil, validation.Error("site images may be at most 2048 pixels on each side")
	}
	if a != Logo && cfg.Width != cfg.Height {
		return nil, validation.Error("the logomark, favicon and application icon must be square")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, validation.Error("expected a complete PNG image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode public image: %w", err)
	}
	if buf.Len() > MaxImageBytes {
		return nil, validation.Error("the published PNG must fit in 2 MiB")
	}
	return buf.Bytes(), nil
}
