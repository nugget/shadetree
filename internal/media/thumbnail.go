package media

import (
	"bytes"
	"image"
	_ "image/jpeg" // Register the two supported thumbnail decoders.
	_ "image/png"

	"github.com/nugget/shadetree/internal/validation"
)

// MaxThumbnailBytes limits the original a client downloads for one icon.
// Larger photos can still be attached as evidence.
const MaxThumbnailBytes = 2 << 20

// ValidateThumbnail accepts a complete JPEG or PNG up to [MaxThumbnailBytes]
// and 1024 pixels on each side. Check dimensions before allocating pixels.
// Clients can crop a rectangular image to suit the view.
func ValidateThumbnail(data []byte) error {
	if len(data) > MaxThumbnailBytes {
		return validation.Error("thumbnail must be at most 2 MiB")
	}
	const invalid = validation.Error("thumbnail must be a decodable JPEG or PNG image")
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return invalid
	}
	if config.Width > 1024 || config.Height > 1024 {
		return validation.Error("thumbnail width and height must each be at most 1024 pixels")
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return invalid
	}
	return nil
}
