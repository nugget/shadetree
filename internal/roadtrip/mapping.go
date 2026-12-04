package roadtrip

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// skip marks a mapping file entry for a Road Trip vehicle whose fuel stays
// out of Shadetree; [ReadMapping] stores it as 0.
const skip = "skip"

// Mapping says, by Road Trip vehicle name, which Shadetree vehicle receives
// each export's fuel, by its ID, or, for 0, that the export is skipped.
// Vehicles are entered in Shadetree before their fuel is imported, so a
// mapping only ever names vehicles that exist. Keys are compared exactly
// with [Export.Vehicle], which is trimmed, so a key with surrounding
// whitespace never matches; [ReadMapping] trims its keys. [Import] refuses
// an empty Mapping, requires exactly one export per key, and refuses two
// keys with the same nonzero ID.
type Mapping map[string]int64

// ReadMapping reads a vehicle mapping file from r: one JSON object whose keys
// are Road Trip vehicle names and whose values are positive Shadetree vehicle
// IDs or "skip", for example
//
//	{"Test Roadster": 7, "Old Hatch": "skip"}
//
// Keys are trimmed, and "skip" becomes 0 in the [Mapping]. Only whitespace
// may follow the object. ReadMapping fails on input that is not one JSON
// object, a blank key, a key listed twice, whether repeated exactly or
// differing only in surrounding whitespace, any other value (including 0, a
// negative or fractional number, or a numeric string), or an empty object.
// Errors carry context; an error from decoding the object, such as a
// [*json.SyntaxError], and an error from reading r are wrapped, and there are
// no sentinel errors. The caller owns and closes r.
func ReadMapping(r io.Reader) (Mapping, error) {
	decoder := json.NewDecoder(r)
	if err := openObject(decoder); err != nil {
		return nil, fmt.Errorf("read vehicle mapping: %w", err)
	}
	mapping := Mapping{}
	for decoder.More() {
		key, value, err := readMember(decoder)
		if err != nil {
			return nil, fmt.Errorf("read vehicle mapping: %w", err)
		}
		name := strings.TrimSpace(key)
		if _, ok := mapping[name]; ok || name == "" {
			return nil, fmt.Errorf("vehicle mapping: %q is blank or listed twice", key)
		}
		id, err := mappedID(value)
		if err != nil {
			return nil, fmt.Errorf("vehicle mapping: %q %w", key, err)
		}
		mapping[name] = id
	}
	// More is false, so the next token is the object's closing brace or an
	// error, such as a read error or truncated input.
	if _, err := decoder.Token(); err != nil {
		return nil, fmt.Errorf("read vehicle mapping: %w", err)
	}
	if err := checkEnd(decoder); err != nil {
		return nil, err
	}
	if len(mapping) == 0 {
		return nil, errors.New("vehicle mapping lists no vehicles")
	}
	return mapping, nil
}

// openObject reads the opening brace of the mapping's object. The object is
// walked token by token, rather than decoded into a map, so that a key
// repeated exactly is seen instead of keeping only its last value.
func openObject(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') {
		return errors.New("the mapping is not a JSON object")
	}
	return nil
}

// readMember reads one key and its undecoded value. Inside an object, Token
// returns each key as a string.
func readMember(decoder *json.Decoder) (string, json.RawMessage, error) {
	token, err := decoder.Token()
	if err != nil {
		return "", nil, err
	}
	key, ok := token.(string)
	if !ok {
		return "", nil, fmt.Errorf("unexpected %v in the JSON object", token)
	}
	var value json.RawMessage
	if err := decoder.Decode(&value); err != nil {
		return "", nil, err
	}
	return key, value, nil
}

// mappedID returns the Mapping value for one entry: a positive Shadetree
// vehicle ID, or 0 for "skip".
func mappedID(value json.RawMessage) (int64, error) {
	var id int64
	if err := json.Unmarshal(value, &id); err == nil && id > 0 {
		return id, nil
	}
	var word string
	if err := json.Unmarshal(value, &word); err == nil && word == skip {
		return 0, nil
	}
	return 0, fmt.Errorf("must map to a Shadetree vehicle ID or %q", skip)
}

// checkEnd requires nothing but whitespace after the object. Any JSON after
// it, even malformed or truncated, is reported as unexpected data; any other
// error is a failure to read r and is wrapped.
func checkEnd(decoder *json.Decoder) error {
	var extra json.RawMessage
	err := decoder.Decode(&extra)
	var syntaxErr *json.SyntaxError
	switch {
	case errors.Is(err, io.EOF):
		return nil
	case err == nil, errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("read vehicle mapping: unexpected data after the JSON object")
	default:
		return fmt.Errorf("read vehicle mapping: %w", err)
	}
}
