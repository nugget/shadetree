// Package account defines local user profiles and personal display choices.
package account

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Preferences contains the effective choices for one account. VehicleOrder
// keeps the complete custom sequence even when the picker hides vehicles
// or uses another sort mode. Recency stays on the device.
type Preferences struct {
	Appearance   string        `json:"appearance"`
	VehicleSort  string        `json:"vehicle_sort"`
	VehicleOrder []pgtype.UUID `json:"vehicle_order"`
}

// Patch holds only the supported choices supplied in a JSON object.
// Decode into a fresh value with encoding/json/v2. An omitted field stays
// unchanged, null restores its default and an array replaces the whole order.
type Patch struct {
	Appearance   change[string]        `json:"appearance,omitzero"`
	VehicleSort  change[string]        `json:"vehicle_sort,omitzero"`
	VehicleOrder change[[]pgtype.UUID] `json:"vehicle_order,omitzero"`
}

// A pointer alone loses the distinction between an omitted key and a reset.
type change[T any] struct {
	present bool
	value   *T
}

// UnmarshalJSONFrom records the presence of a key even when its value is null.
func (c *change[T]) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	c.present = true
	return json.UnmarshalDecode(d, &c.value)
}

// MarshalJSONTo preserves explicit resets when encoding a patch for storage.
func (c change[T]) MarshalJSONTo(e *jsontext.Encoder) error {
	return json.MarshalEncode(e, c.value)
}

func (c change[T]) or(fallback T) T {
	if c.value == nil {
		return fallback
	}
	return *c.value
}

// Effective resolves absent and reset fields against the application defaults.
// Use it on the saved choices to read the full preferences. The returned
// order shares storage with the input.
func (p Patch) Effective() Preferences {
	return Preferences{
		Appearance:   p.Appearance.or("system"),
		VehicleSort:  p.VehicleSort.or("alphabetical"),
		VehicleOrder: p.VehicleOrder.or([]pgtype.UUID{}),
	}
}

// Validate checks supported choices and unique, nonzero IDs. A saved order
// can outlive fleet membership, so it does not require visible vehicles.
func (p Patch) Validate() error {
	v := p.Effective()
	switch v.Appearance {
	case "system", "light", "dark":
	default:
		return validation.Error("appearance must be system, light or dark")
	}
	switch v.VehicleSort {
	case "alphabetical", "recent", "custom":
	default:
		return validation.Error("vehicle_sort must be alphabetical, recent or custom")
	}
	seen := make(map[pgtype.UUID]bool, len(v.VehicleOrder))
	for _, id := range v.VehicleOrder {
		if !id.Valid || id.Bytes == [16]byte{} || seen[id] {
			return validation.Error("vehicle_order must contain unique nonzero vehicle IDs")
		}
		seen[id] = true
	}
	return nil
}
