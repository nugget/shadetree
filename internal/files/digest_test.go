package files_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/files"
)

// abcHex is the SHA-256 of "abc", from FIPS 180-2.
const abcHex = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func TestParseDigest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text string
		ok         bool
	}{
		{name: "lowercase hex", text: abcHex, ok: true},
		{name: "all zeros", text: strings.Repeat("0", 64), ok: true},
		{name: "upper case", text: strings.ToUpper(abcHex)},
		{name: "one upper-case digit", text: "B" + abcHex[1:]},
		{name: "63 digits", text: abcHex[:63]},
		{name: "65 digits", text: abcHex + "0"},
		{name: "empty", text: ""},
		{name: "a non-hex character", text: "g" + abcHex[1:]},
		{name: "a path", text: "../" + abcHex[3:]},
		{name: "a prefix", text: "sha256:" + abcHex[7:]},
		{name: "surrounding space", text: " " + abcHex[1:]},
		{name: "a NUL byte", text: "\x00" + abcHex[1:]},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			d, err := files.ParseDigest(test.text)
			if !test.ok {
				if err == nil {
					t.Fatalf("ParseDigest(%q) = %s, want an error", test.text, d)
				}
				if test.text != "" && strings.Contains(err.Error(), test.text) {
					t.Errorf("ParseDigest(%q) error %q repeats the text", test.text, err)
				}
				return
			}
			if err != nil || d.String() != test.text {
				t.Fatalf("ParseDigest(%q) = %s, %v; want the same digits back", test.text, d, err)
			}
		})
	}
}

func TestDigestIsZero(t *testing.T) {
	t.Parallel()
	if !(files.Digest{}).IsZero() {
		t.Error("the zero Digest is not zero")
	}
	if files.Digest(sha256.Sum256(nil)).IsZero() {
		t.Error("the digest of no bytes is zero")
	}
}

func TestDigestJSON(t *testing.T) {
	t.Parallel()
	d := files.Digest(sha256.Sum256([]byte("abc")))
	type record struct {
		File *files.Digest `json:"file"`
		Text *files.Digest `json:"text"`
	}
	encoded, err := json.Marshal(record{File: &d})
	if want := `{"file":"` + abcHex + `","text":null}`; err != nil || string(encoded) != want {
		t.Fatalf("Marshal() = %s, %v; want %s", encoded, err, want)
	}
	var decoded record
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.File == nil || *decoded.File != d || decoded.Text != nil {
		t.Fatalf("Unmarshal(%s) = %+v, %v; want the digest and nil", encoded, decoded, err)
	}
	text, err := d.MarshalText()
	if err != nil || string(text) != abcHex {
		t.Fatalf("MarshalText() = %s, %v", text, err)
	}
	var fromText files.Digest
	if err := fromText.UnmarshalText(text); err != nil || fromText != d {
		t.Fatalf("UnmarshalText(%s) = %s, %v", text, fromText, err)
	}
	for _, raw := range []string{`"` + strings.ToUpper(abcHex) + `"`, `"abc"`, `""`, `42`, `{}`} {
		kept := d
		if err := json.Unmarshal([]byte(raw), &kept); err == nil {
			t.Errorf("Unmarshal(%s) succeeded, want an error", raw)
		}
		if kept != d {
			t.Errorf("Unmarshal(%s) changed the digest to %s", raw, kept)
		}
	}
}

func TestDigestValue(t *testing.T) {
	t.Parallel()
	d := files.Digest(sha256.Sum256([]byte("abc")))
	value, err := d.Value()
	b, ok := value.([]byte)
	if err != nil || !ok || !bytes.Equal(b, d[:]) {
		t.Fatalf("Value() = %#v, %v; want the 32 bytes", value, err)
	}
}

func TestDigestScan(t *testing.T) {
	t.Parallel()
	want := sha256.Sum256([]byte("abc"))
	tests := []struct {
		name string
		src  any
		ok   bool
	}{
		{name: "32 bytes", src: want[:], ok: true},
		{name: "31 bytes", src: want[:31]},
		{name: "33 bytes", src: append(want[:], 0)},
		{name: "no bytes", src: []byte{}},
		{name: "NULL", src: nil},
		{name: "hex text", src: abcHex},
		{name: "a number", src: int64(1)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var d files.Digest
			err := d.Scan(test.src)
			if !test.ok {
				if err == nil || !d.IsZero() {
					t.Fatalf("Scan(%#v) = %s, %v; want an error and no digest", test.src, d, err)
				}
				return
			}
			if err != nil || d != want {
				t.Fatalf("Scan() = %s, %v; want %x", d, err, want)
			}
		})
	}
}

// TestDigestScanCopies checks that a scanned Digest keeps its own bytes,
// since a driver may reuse the buffer it scanned from.
func TestDigestScanCopies(t *testing.T) {
	t.Parallel()
	buffer := sha256.Sum256([]byte("abc"))
	var d files.Digest
	if err := d.Scan(buffer[:]); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	clear(buffer[:])
	if d.String() != abcHex {
		t.Fatalf("after the driver reused its buffer, the digest is %s, want %s", d, abcHex)
	}
}
