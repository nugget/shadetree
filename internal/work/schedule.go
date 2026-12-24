package work

import (
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Schedule describes one manufacturer's or owner's rule for one vehicle
// and service. Only enabled rules produce reminders. Distances use the
// manual's unit. Calendar intervals count whole months from a local day.
type Schedule struct {
	VehicleID        pgtype.UUID     `json:"vehicle_id"`
	ServiceID        pgtype.UUID     `json:"service_id"`
	Source           string          `json:"source"`
	ScheduleKind     string          `json:"schedule_kind"`
	FirstMonths      *int32          `json:"first_months,omitempty"`
	FirstDistance    *pgtype.Numeric `json:"first_distance,omitempty"`
	IntervalMonths   *int32          `json:"interval_months,omitempty"`
	IntervalDistance *pgtype.Numeric `json:"interval_distance,omitempty"`
	DistanceUnit     *string         `json:"distance_unit,omitempty"`
	AnchorOn         *pgtype.Date    `json:"anchor_on,omitempty"`
	Enabled          bool            `json:"enabled"`
	Notes            string          `json:"notes,omitempty"`
}

// Validate checks the source, recurrence, positive limits and their units.
// An explicit first limit replaces both recurring limits for the first target.
func (s Schedule) Validate() error {
	if !s.VehicleID.Valid || !s.ServiceID.Valid {
		return validation.Error("supply a vehicle and service")
	}
	if s.Source != "owner" && s.Source != "manufacturer" {
		return validation.Error("source must be manufacturer or owner")
	}
	if !validation.FiniteDates(s.AnchorOn) {
		return validation.Error("anchor_on must be a finite date")
	}
	if s.FirstMonths != nil && *s.FirstMonths <= 0 || s.IntervalMonths != nil && *s.IntervalMonths <= 0 {
		return validation.Error("month limits must be positive")
	}
	for _, distance := range []*pgtype.Numeric{s.FirstDistance, s.IntervalDistance} {
		if distance != nil && (!validation.FitsDecimal(*distance, 14, 4) || distance.Int.Sign() <= 0) {
			return validation.Error("use positive distances with at most 10 whole digits and 4 decimal places")
		}
	}
	if (s.DistanceUnit != nil) != (s.FirstDistance != nil || s.IntervalDistance != nil) ||
		s.DistanceUnit != nil && *s.DistanceUnit != "mi" && *s.DistanceUnit != "km" {
		return validation.Error("supply distance_unit as mi or km exactly when specifying distance")
	}
	recurring := s.IntervalDistance != nil || s.IntervalMonths != nil
	switch s.ScheduleKind {
	case "rolling", "fixed":
		if !recurring {
			return validation.Error("a recurring schedule needs an interval in months or distance")
		}
	case "one_time":
		if recurring || s.FirstMonths == nil && s.FirstDistance == nil {
			return validation.Error("a one-time schedule needs a first limit and no recurring interval")
		}
	default:
		return validation.Error("schedule_kind must be rolling, fixed or one_time")
	}
	return nil
}

// SameTargets reports whether two validated schedules give an occurrence
// the same meaning. Source notes and reminder preferences can change.
func (s Schedule) SameTargets(other Schedule) bool {
	return s.ScheduleKind == other.ScheduleKind && equal(s.FirstMonths, other.FirstMonths) &&
		equal(s.IntervalMonths, other.IntervalMonths) && equal(s.DistanceUnit, other.DistanceUnit) &&
		equal(s.AnchorOn, other.AnchorOn) && sameDistance(s.FirstDistance, other.FirstDistance) &&
		sameDistance(s.IntervalDistance, other.IntervalDistance)
}

func equal[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func sameDistance(a, b *pgtype.Numeric) bool {
	return a == b || a != nil && b != nil && decimal(a).Cmp(decimal(b)) == 0
}
