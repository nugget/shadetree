package files

import (
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
)

// Digest is a file's SHA-256, and so its name in a [Store]: 64 lowercase hex
// digits as text and in JSON, and 32 bytes in a bytea column. Digests compare
// with ==. No file can be found that hashes to the zero Digest, so it stands
// for none; [Digest.IsZero] tells a caller that forgot to set one.
type Digest [sha256.Size]byte

// errDigestText is every refusal of a digest's text. It never repeats the
// text, which may come from another system or a client.
var errDigestText = errors.New("a digest must be 64 lowercase hex digits")

// ParseDigest reads text as exactly 64 lowercase hex digits, the form that
// [Digest.String] writes. Upper case is refused too, so each digest has one
// spelling, and a name built from a parsed digest can never be a path such
// as ../x. Its error never repeats text.
func ParseDigest(text string) (Digest, error) {
	var d Digest
	if len(text) != hex.EncodedLen(len(d)) {
		return Digest{}, errDigestText
	}
	for i := range len(text) {
		if c := text[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return Digest{}, errDigestText
		}
	}
	if _, err := hex.Decode(d[:], []byte(text)); err != nil {
		return Digest{}, errDigestText
	}
	return d, nil
}

// String returns d as 64 lowercase hex digits.
func (d Digest) String() string { return hex.EncodeToString(d[:]) }

// IsZero reports whether d is the zero Digest, which names no file.
func (d Digest) IsZero() bool { return d == Digest{} }

// MarshalText writes d as [Digest.String] does, so JSON holds it as a
// string. A nil *Digest is JSON null.
func (d Digest) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText reads text as [ParseDigest] does, and leaves d unchanged
// when it refuses it.
func (d *Digest) UnmarshalText(text []byte) error {
	parsed, err := ParseDigest(string(text))
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Value writes d as its 32 bytes, for a bytea column. A nil *Digest is
// written as NULL.
func (d Digest) Value() (driver.Value, error) { return d[:], nil }

// Scan reads a bytea column, which the driver hands over as bytes. Anything
// but exactly 32 bytes is an error, so a malformed hash is never read as a
// file's name. So is NULL: scan a nullable column into a *Digest, whose nil
// stands for NULL.
func (d *Digest) Scan(src any) error {
	if src == nil {
		return errors.New("files: can't scan NULL into a digest; scan a nullable column into a *Digest")
	}
	b, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("files: can't scan a digest from %T; a digest is stored as bytea", src)
	}
	if len(b) != len(d) {
		return fmt.Errorf("files: the database holds a %d-byte digest, not %d bytes", len(b), len(d))
	}
	copy(d[:], b)
	return nil
}
