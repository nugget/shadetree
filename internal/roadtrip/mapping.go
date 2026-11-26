package roadtrip

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// roadTripOnly marks a mapping file entry for a vehicle that LubeLogger
// lacks; [ReadMapping] stores it as 0.
const roadTripOnly = "roadtrip-only"

// Mapping says, by Road Trip vehicle name, which Shadetree vehicle receives
// each export's fuel: the vehicle imported from LubeLogger with the given
// LubeLogger vehicle ID, or, for 0, a vehicle known only to Road Trip. Keys
// are compared exactly with [Export.Vehicle], which is trimmed, so a key with
// surrounding whitespace never matches; [ReadMapping] trims its keys.
// [Import] requires exactly one export per key and refuses two keys with the
// same nonzero ID.
type Mapping map[string]int64

// ReadMapping reads a vehicle mapping file from r: one JSON object whose keys
// are Road Trip vehicle names and whose values are positive LubeLogger
// vehicle IDs or "roadtrip-only", for example
//
//	{"Test Roadster": 1, "Old Hatch": "roadtrip-only"}
//
// Keys are trimmed, and "roadtrip-only" becomes 0 in the [Mapping]. Only
// whitespace may follow the object. ReadMapping fails on input that is not one
// JSON object, a blank key, two keys that differ only in surrounding
// whitespace, any other value (including 0, a negative or fractional number,
// or a numeric string), or an empty object. A key repeated exactly is not
// detected: encoding/json keeps its last value. Errors carry context; an error
// from decoding the object, such as a [*json.SyntaxError], is wrapped, and
// there are no sentinel errors. The caller owns and closes r.
func ReadMapping(r io.Reader) (Mapping, error) {
	decoder := json.NewDecoder(r)
	var raw map[string]json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("read vehicle mapping: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("read vehicle mapping: unexpected data after the JSON object")
	}
	mapping := make(Mapping, len(raw))
	for key, value := range raw {
		name := strings.TrimSpace(key)
		if _, ok := mapping[name]; ok || name == "" {
			return nil, fmt.Errorf("vehicle mapping: %q is blank or listed twice", key)
		}
		var id int64
		if err := json.Unmarshal(value, &id); err == nil && id > 0 {
			mapping[name] = id
			continue
		}
		var word string
		if err := json.Unmarshal(value, &word); err == nil && word == roadTripOnly {
			mapping[name] = 0
			continue
		}
		return nil, fmt.Errorf("vehicle mapping: %q must map to a LubeLogger vehicle ID or %q", key, roadTripOnly)
	}
	if len(mapping) == 0 {
		return nil, errors.New("vehicle mapping lists no vehicles")
	}
	return mapping, nil
}
