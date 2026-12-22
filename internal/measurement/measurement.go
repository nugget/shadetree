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

	"github.com/nugget/shadetree/internal/validation"
)

// Metric defines the site quantity or condition expected for a [Reading].
// ResultKind is numeric or boolean. Use a new metric when the meaning changes.
type Metric struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	ResultKind  string `json:"result_kind"`
}

// Validate requires a visible label and one of the two supported result kinds.
func (m Metric) Validate() error {
	if strings.TrimSpace(m.Name) == "" {
		return validation.Error("supply a nonblank metric name")
	}
	if m.ResultKind != "numeric" && m.ResultKind != "boolean" {
		return validation.Error("result_kind must be numeric or boolean")
	}
	return nil
}

// Set describes one observation, from a single spot reading to a complete lab panel.
// Existing readings carry their server IDs on correction. New readings omit them.
type Set struct {
	Observation
	Readings []Reading `json:"readings"`
}

// Observation is the shared context of a [Set].
// ObservedOn is the local observation or sample day, independent of the event dates.
// Leave ObservedAt nil for date-only observations. TimeZone records the source
// zone or offset when known.
type Observation struct {
	VehicleID         pgtype.UUID  `json:"vehicle_id"`
	ObservedOn        pgtype.Date  `json:"observed_on"`
	ObservedAt        *time.Time   `json:"observed_at,omitempty"`
	TimeZone          *string      `json:"time_zone,omitempty"`
	OdometerReadingID *pgtype.UUID `json:"odometer_reading_id,omitempty"`
	EventID           *pgtype.UUID `json:"event_id,omitempty"`
	WorkRecordID      *pgtype.UUID `json:"work_record_id,omitempty"`
	SquawkID          *pgtype.UUID `json:"squawk_id,omitempty"`
	Notes             string       `json:"notes,omitempty"`
}

// Validate checks shared context before any metric lookups. Result validation
// also requires the stored metric kind. See [Result.ValidateResult].
func (s Set) Validate() error {
	if !s.VehicleID.Valid || !s.ObservedOn.Valid || s.ObservedOn.InfinityModifier != pgtype.Finite {
		return validation.Error("supply a vehicle and observation day")
	}
	if len(s.Readings) == 0 {
		return validation.Error("include at least one reading")
	}
	for _, r := range s.Readings {
		if !r.MetricID.Valid {
			return validation.Error("each reading needs a metric_id")
		}
	}
	return validation.ObservationTime(s.ObservedOn, s.ObservedAt, s.TimeZone)
}

// Reading keeps one result and its stable identity within a set. A nil ID
// adds a result. A non-nil ID identifies an existing result in that set.
type Reading struct {
	ID *pgtype.UUID `json:"id,omitempty"`
	Result
}

// Result is one measured quantity or yes/no finding. Omit unperformed checks.
// A measured zero and a negative finding both survive JSON serialization.
type Result struct {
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
// Numeric metrics require a unit and a finite value unless the lab reported
// only a trace. Comparisons such as < require the stated bound. Boolean
// findings have no unit or qualifier. Unknown kinds return an error.
func (r Result) ValidateResult(kind string) error {
	switch kind {
	case "numeric":
		if r.BooleanValue != nil || r.Unit == nil || strings.TrimSpace(*r.Unit) == "" {
			return validation.Error("numeric results need a unit and cannot include a boolean")
		}
		if r.Qualifier != nil && (*r.Qualifier == "TR" || *r.Qualifier == "trace") {
			if r.Value != nil {
				return validation.Error("omit the value for a trace finding")
			}
			return nil
		}
		// Unconstrained PostgreSQL numeric permits 131072 whole and 16383 fractional digits.
		if r.Value == nil || !validation.FitsDecimal(*r.Value, 131072+16383, 16383) {
			return validation.Error("supply a finite numeric value or a trace finding")
		}
	case "boolean":
		if r.BooleanValue == nil || r.Value != nil || r.Unit != nil || r.Qualifier != nil {
			return validation.Error("need one boolean with no unit or qualifier")
		}
	default:
		return validation.Error("unsupported result kind")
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
		return nil, validation.Error("missing pad metric")
	}
	out := make([]Reading, 0, 4)
	for _, corner := range []struct {
		pos string
		v   *pgtype.Numeric
	}{
		{"left_front", p.LF}, {"right_front", p.RF}, {"left_rear", p.LR}, {"right_rear", p.RR},
	} {
		r := Reading{Result: Result{MetricID: metric, Position: &corner.pos, Value: corner.v, Unit: &unit}}
		if err := r.ValidateResult("numeric"); err != nil {
			return nil, fmt.Errorf("%s: %w", corner.pos, err)
		}
		out = append(out, r)
	}
	return out, nil
}
