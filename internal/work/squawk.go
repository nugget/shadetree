package work

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Report holds the original concern and the current follow-up plan.
// The observation day can be unknown. An instant requires its local day.
// DueOn is the completion deadline, ScheduledFor the appointment and
// ReviewOn a prompt to reassess, independent of the meter target.
// EventPhase optionally marks preparation (pre) or follow-up (post) for
// the linked event. Neither date overlap nor phase changes the plan.
type Report struct {
	VehicleID         pgtype.UUID     `json:"vehicle_id"`
	Summary           string          `json:"summary"`
	Origin            string          `json:"origin,omitempty"`
	Notes             string          `json:"notes,omitempty"`
	ObservedOn        *pgtype.Date    `json:"observed_on,omitempty"`
	ObservedAt        *time.Time      `json:"observed_at,omitempty"`
	TimeZone          *string         `json:"time_zone,omitempty"`
	OdometerReadingID *pgtype.UUID    `json:"odometer_reading_id,omitempty"`
	AssignedTo        *pgtype.UUID    `json:"assigned_to,omitempty"`
	WorkshopID        *pgtype.UUID    `json:"workshop_id,omitempty"`
	ScheduledFor      *pgtype.Date    `json:"scheduled_for,omitempty"`
	DueOn             *pgtype.Date    `json:"due_on,omitempty"`
	ReviewOn          *pgtype.Date    `json:"review_on,omitempty"`
	ReviewOdometer    *pgtype.Numeric `json:"review_odometer,omitempty"`
	ReviewUnit        *string         `json:"review_unit,omitempty"`
	EventID           *pgtype.UUID    `json:"event_id,omitempty"`
	EventPhase        *string         `json:"event_phase,omitempty"`
}

// Request opens a squawk with the given operational impact. An omitted
// origin means operator. An omitted impact means advisory.
type Request struct {
	Report
	Impact      string `json:"impact,omitempty"`
	Restriction string `json:"restriction,omitempty"`
}

// Correction replaces the report and plan. Reason goes in the timeline.
// Status and restrictions can only change through an explicit [Decision].
type Correction struct {
	Report
	Reason string `json:"reason"`
}

// Squawk includes the reporter and the current decision stamps. Both
// release fields must be present to lift a restriction. A closed request
// can still restrict the vehicle.
type Squawk struct {
	Request
	ReportedBy  pgtype.UUID  `json:"reported_by"`
	Status      string       `json:"status"`
	Disposition *string      `json:"disposition,omitempty"`
	Closed      *time.Time   `json:"closed,omitempty"`
	ClosedBy    *pgtype.UUID `json:"closed_by,omitempty"`
	Released    *time.Time   `json:"released,omitempty"`
	ReleasedBy  *pgtype.UUID `json:"released_by,omitempty"`
}

// Decision adds one attributed observation, finding or state change to the
// timeline. Use progress with a status, closure with a disposition, or
// restriction with an impact and limits. Release and reopening need only
// a reason in Notes. The server supplies the acting account and time.
type Decision struct {
	VehicleID   *pgtype.UUID `json:"vehicle_id,omitempty"`
	Kind        string       `json:"kind"`
	Notes       string       `json:"notes"`
	Status      string       `json:"status,omitempty"`
	Disposition string       `json:"disposition,omitempty"`
	Impact      string       `json:"impact,omitempty"`
	Restriction string       `json:"restriction,omitempty"`
}

// Validate checks the observation, independent planning dates and
// absolute meter threshold. The original report may omit its local day.
func (r Report) Validate() error {
	if !r.VehicleID.Valid || strings.TrimSpace(r.Summary) == "" {
		return validation.Error("squawk needs a vehicle and summary")
	}
	if r.EventPhase != nil && (r.EventID == nil || (*r.EventPhase != "pre" && *r.EventPhase != "post")) {
		return validation.Error("event_phase requires event_id and must be pre or post")
	}
	switch r.Origin {
	case "", "operator", "vehicle", "maintenance", "schedule":
	default:
		return validation.Error("origin must be operator, vehicle, maintenance or schedule")
	}
	if !validation.FiniteDates(r.ObservedOn, r.ScheduledFor, r.DueOn, r.ReviewOn) {
		return validation.Error("observed_on, scheduled_for, due_on and review_on must be finite dates")
	}
	var day pgtype.Date
	if r.ObservedOn != nil {
		day = *r.ObservedOn
	} else if r.ObservedAt != nil {
		return validation.Error("observed_at requires observed_on")
	}
	if err := validation.ObservationTime(day, r.ObservedAt, r.TimeZone); err != nil {
		return err
	}
	if (r.ReviewOdometer == nil) != (r.ReviewUnit == nil) || r.ReviewUnit != nil && *r.ReviewUnit != "mi" && *r.ReviewUnit != "km" {
		return validation.Error("supply review_odometer with review_unit in mi or km")
	}
	if n := r.ReviewOdometer; n != nil && (!validation.FitsDecimal(*n, 14, 4) || n.Int.Sign() < 0) {
		return validation.Error("review_odometer must be nonnegative with at most 10 whole digits and 4 decimal places")
	}
	return nil
}

// Validate checks the report and the initial impact. Describe any
// restriction or reason for grounding in Restriction.
func (r Request) Validate() error {
	if err := r.Report.Validate(); err != nil {
		return err
	}
	if (r.Impact == "" || r.Impact == "advisory") && r.Restriction == "" {
		return nil
	}
	return validateRestriction(r.Impact, r.Restriction)
}

func validateRestriction(impact, limits string) error {
	if (impact != "grounded" && impact != "restricted") || strings.TrimSpace(limits) == "" {
		return validation.Error("use restricted or grounded with a description of the restriction")
	}
	return nil
}

// Held reports an outstanding restriction even after closure.
func (s Squawk) Held() bool {
	return (s.Impact == "restricted" || s.Impact == "grounded") && (s.Released == nil || s.ReleasedBy == nil)
}

// Apply returns the new state without modifying the original. Supply the
// authenticated actor and transaction time. An error rejects the decision.
func (s Squawk) Apply(d Decision, actor pgtype.UUID, at time.Time) (Squawk, error) {
	if strings.TrimSpace(d.Notes) == "" {
		return s, validation.Error("a squawk update needs notes")
	}
	if (d.Kind == "reassignment") != (d.VehicleID != nil) ||
		d.Kind != "progress" && d.Status != "" ||
		d.Kind != "closure" && d.Disposition != "" ||
		d.Kind != "restriction" && (d.Impact != "" || d.Restriction != "") {
		return s, validation.Error("supply only the fields for this decision")
	}
	switch d.Kind {
	case "observation", "finding":
	case "reassignment":
		if s.Held() || s.OdometerReadingID != nil || s.EventID != nil {
			return s, validation.Error("release restrictions and unlink the reading and event before moving a squawk")
		}
		s.VehicleID = *d.VehicleID
	case "progress":
		if s.Closed != nil {
			return s, validation.Error("reopen the squawk before changing progress")
		}
		switch d.Status {
		case "accepted", "scheduled", "in_progress", "deferred", "monitoring":
			s.Status = d.Status
		default:
			return s, validation.Error("choose accepted, scheduled, in_progress, deferred or monitoring")
		}
	case "closure":
		if s.Closed != nil || strings.TrimSpace(d.Disposition) == "" {
			return s, validation.Error("closure needs an open squawk and disposition")
		}
		s.Status, s.Closed, s.ClosedBy, s.Disposition = "closed", &at, &actor, &d.Disposition
	case "reopening":
		if s.Closed == nil {
			return s, validation.Error("only a closed squawk can reopen")
		}
		s.Status, s.Closed, s.ClosedBy, s.Disposition = "reported", nil, nil, nil
	case "release":
		if !s.Held() {
			return s, validation.Error("there is no outstanding restriction to release")
		}
		s.Released, s.ReleasedBy = &at, &actor
	case "restriction":
		if err := validateRestriction(d.Impact, d.Restriction); err != nil {
			return s, err
		}
		if s.Held() && s.Impact == "grounded" && d.Impact != "grounded" {
			return s, validation.Error("release the grounding before reducing its impact")
		}
		s.Impact, s.Restriction, s.Released, s.ReleasedBy = d.Impact, d.Restriction, nil, nil
	default:
		return s, validation.Error("unknown squawk update kind")
	}
	return s, nil
}
