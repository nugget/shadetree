package roadtrip

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// roadTripOnly marks a mapping entry for a vehicle that LubeLogger lacks.
const roadTripOnly = "roadtrip-only"

// Mapping says, by Road Trip vehicle name, which Shadetree vehicle receives
// each export's fuel: the vehicle imported from LubeLogger with the given
// LubeLogger ID, or, for 0, a vehicle known only to Road Trip.
type Mapping map[string]int64

// ReadMapping reads a vehicle mapping file: a JSON object whose keys are Road
// Trip vehicle names and whose values are LubeLogger vehicle IDs or
// "roadtrip-only", for example
//
//	{"2007 GT3 RS": 1, "2011 Lotus Elise": "roadtrip-only"}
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
