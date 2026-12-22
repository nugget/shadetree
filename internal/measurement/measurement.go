// Package measurement describes vehicle observations and the readings taken together.
//
// A [Set] can stand alone or refer to a work record, squawk or event. It must
// have a vehicle, local day and at least one reading. Use [Pads.Readings] to
// enter a four-corner check or supply individual readings directly.
package measurement

import (
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Metric defines the site quantity or condition expected for a [Reading].
// ResultKind is numeric or boolean. Use a new metric when the meaning changes.
type Metric struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ResultKind  string `json:"result_kind"`
}

// Set describes one observation, from a single spot reading to a complete lab panel.
// ObservedOn is the local observation or sample day, independent of the event dates.
// Leave ObservedAt nil for date-only observations. TimeZone records the source
// zone or offset when known.
type Set struct {
	VehicleID         pgtype.UUID  `json:"vehicle_id"`
	ObservedOn        pgtype.Date  `json:"observed_on"`
	ObservedAt        *time.Time   `json:"observed_at,omitempty"`
	TimeZone          *string      `json:"time_zone,omitempty"`
	OdometerReadingID *pgtype.UUID `json:"odometer_reading_id,omitempty"`
	EventID           *pgtype.UUID `json:"event_id,omitempty"`
	WorkRecordID      *pgtype.UUID `json:"work_record_id,omitempty"`
	SquawkID          *pgtype.UUID `json:"squawk_id,omitempty"`
	Notes             string       `json:"notes,omitempty"`
	Readings          []Reading    `json:"readings"`
}

// Reading is one measured quantity or yes/no finding. Omit unperformed checks.
// A measured zero and a negative finding both survive JSON serialization.
type Reading struct {
	MetricID     pgtype.UUID     `json:"metric_id"`
	Position     *string         `json:"position,omitempty"`
	Point        *string         `json:"point,omitempty"`
	TireID       *pgtype.UUID    `json:"tire_id,omitempty"`
	Value        *pgtype.Numeric `json:"value,omitempty"`
	Unit         *string         `json:"unit,omitempty"`
	Qualifier    *string         `json:"qualifier,omitempty"`
	BooleanValue *bool           `json:"boolean_value,omitempty"`
	Notes        string          `json:"notes,omitempty"`
}

// ValidateResult checks the result against the metric's declared kind.
// Numeric readings require a finite value and a unit. Boolean findings
// have no unit or qualifier. Unknown kinds return an error.
func (r Reading) ValidateResult(kind string) error {
	switch kind {
	case "numeric":
		if r.Value == nil || !r.Value.Valid || r.Value.NaN || r.Value.InfinityModifier != pgtype.Finite || r.Value.Int == nil ||
			r.BooleanValue != nil || r.Unit == nil || strings.TrimSpace(*r.Unit) == "" {
			return fmt.Errorf("need one finite numeric reading and a unit")
		}
	case "boolean":
		if r.BooleanValue == nil || r.Value != nil || r.Unit != nil || r.Qualifier != nil {
			return fmt.Errorf("need one boolean with no unit or qualifier")
		}
	default:
		return fmt.Errorf("unsupported result kind")
	}
	return nil
}

// Pads is an optional entry helper for the garage's complete four-corner check.
// Each field holds the depth at one corner in the same unit.
type Pads struct {
	LF *pgtype.Numeric `json:"lf"`
	RF *pgtype.Numeric `json:"rf"`
	LR *pgtype.Numeric `json:"lr"`
	RR *pgtype.Numeric `json:"rr"`
}

// Readings returns left front, right front, left rear and right rear in order.
// Each result refers to the input depth. A missing metric, blank unit,
// missing corner or nonfinite depth returns an error and no readings.
func (p Pads) Readings(metric pgtype.UUID, unit string) ([]Reading, error) {
	if !metric.Valid {
		return nil, fmt.Errorf("missing pad metric")
	}
	out := make([]Reading, 0, 4)
	for _, corner := range []struct {
		pos string
		v   *pgtype.Numeric
	}{
		{"left_front", p.LF}, {"right_front", p.RF}, {"left_rear", p.LR}, {"right_rear", p.RR},
	} {
		r := Reading{MetricID: metric, Position: &corner.pos, Value: corner.v, Unit: &unit}
		if err := r.ValidateResult("numeric"); err != nil {
			return nil, fmt.Errorf("%s: %w", corner.pos, err)
		}
		out = append(out, r)
	}
	return out, nil
}
