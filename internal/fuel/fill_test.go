package fuel_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/fuel"
)

func ptr[T any](v T) *T { return &v }

// TestDecimalsJSON checks that a volume and a unit price read only JSON
// numbers with at most four places that aren't zero, and write their
// shortest exact form.
func TestDecimalsJSON(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]int64{
		`10.125`: 101250, `10.1250`: 101250, `10.12500`: 101250, `0.0001`: 1, `3`: 30000, `0`: 0,
		`99999.9999`: 999999999,
	} {
		var v fuel.Volume
		var p fuel.UnitPrice
		if err := json.Unmarshal([]byte(raw), &v); err != nil || int64(v) != want {
			t.Errorf("Unmarshal(%s) into a Volume = %d, %v; want %d", raw, v, err, want)
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil || int64(p) != want {
			t.Errorf("Unmarshal(%s) into a UnitPrice = %d, %v; want %d", raw, p, err, want)
		}
	}
	for _, raw := range []string{`"3"`, `true`, `1e3`, `1.23456`, `99999999999999999999`, `{}`} {
		var v fuel.Volume
		var p fuel.UnitPrice
		for _, dst := range []any{&v, &p} {
			err := json.Unmarshal([]byte(raw), dst)
			var invalid *check.Error
			if !errors.As(err, &invalid) || invalid.Problem != "must be a number with at most 4 decimal places" {
				t.Errorf("Unmarshal(%s) into a %T error = %v, want the decimal problem", raw, dst, err)
			}
		}
	}
	var p *fuel.UnitPrice
	if err := json.Unmarshal([]byte(`null`), &p); err != nil || p != nil {
		t.Errorf("Unmarshal(null into *UnitPrice) = %v, %v; want nil", p, err)
	}
	for v, want := range map[fuel.Volume]string{101250: "10.125", 30000: "3", 1: "0.0001", fuel.MaxVolume: "99999.9999"} {
		if got, err := json.Marshal(v); err != nil || string(got) != want {
			t.Errorf("Marshal(Volume %d) = %s, %v; want %s", v, got, err, want)
		}
	}
	if got, err := json.Marshal(fuel.UnitPrice(34590)); err != nil || string(got) != "3.459" {
		t.Errorf("Marshal(UnitPrice 34590) = %s, %v; want 3.459", got, err)
	}
}

// TestDecimalsSQL checks the text each type writes for its numeric column
// and what it accepts back.
func TestDecimalsSQL(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]int64{"10.1250": 101250, "0.0001": 1, "99999.9999": 999999999, "3": 30000} {
		var v fuel.Volume
		var p fuel.UnitPrice
		if err := v.Scan(src); err != nil || int64(v) != want {
			t.Errorf("Volume.Scan(%q) = %d, %v; want %d", src, v, err, want)
		}
		if err := p.Scan([]byte(src)); err != nil || int64(p) != want {
			t.Errorf("UnitPrice.Scan(%q) = %d, %v; want %d", src, p, err, want)
		}
	}
	for _, src := range []any{"NaN", "1.23456", nil, 1.5, int64(3)} {
		var v fuel.Volume
		if err := v.Scan(src); err == nil {
			t.Errorf("Volume.Scan(%v) succeeded, want an error", src)
		}
	}
	if got, err := fuel.Volume(101250).Value(); err != nil || got != "10.1250" {
		t.Errorf("Volume.Value() = %v, %v; want 10.1250", got, err)
	}
	if got, err := fuel.UnitPrice(34590).Value(); err != nil || got != "3.4590" {
		t.Errorf("UnitPrice.Value() = %v, %v; want 3.4590", got, err)
	}
}

// ExampleFill shows a stored fill's JSON, with its volume and unit price as
// exact numbers.
func ExampleFill() {
	f := fuel.Fill{
		ID: 7,
		Fields: fuel.Fields{VehicleID: 3, FilledAt: time.Date(2024, 2, 13, 17, 30, 0, 0, time.UTC), Odometer: 22549,
			Volume: 101250, UnitPrice: ptr(fuel.UnitPrice(34590)), CostCents: ptr(int64(3502)), FuelGrade: "93"},
		CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	out, err := json.Marshal(f)
	fmt.Println(string(out), err)
	// Output:
	// {"id":7,"vehicle_id":3,"filled_at":"2024-02-13T17:30:00Z","odometer":22549,"volume":10.125,"unit_price":3.459,"cost_cents":3502,"partial":false,"follows_missed_fill":false,"fuel_grade":"93","station":"","notes":"","import_source":null,"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z"} <nil>
}
