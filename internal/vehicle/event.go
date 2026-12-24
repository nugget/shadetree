package vehicle

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Event describes a planned or historical activity for one vehicle.
// Kind is a site label such as road_trip or track_day. Keep plans alongside
// actual local dates. Both finish dates are inclusive. Nil dates and
// odometer checkpoints are unknown, including on historical entries.
type Event struct {
	VehicleID       pgtype.UUID  `json:"vehicle_id"`
	Kind            string       `json:"kind"`
	Name            string       `json:"name"`
	PlannedStartOn  *pgtype.Date `json:"planned_start_on,omitempty"`
	PlannedFinishOn *pgtype.Date `json:"planned_finish_on,omitempty"`
	StartedOn       *pgtype.Date `json:"started_on,omitempty"`
	FinishedOn      *pgtype.Date `json:"finished_on,omitempty"`
	OdometerInID    *pgtype.UUID `json:"odometer_in_id,omitempty"`
	OdometerOutID   *pgtype.UUID `json:"odometer_out_id,omitempty"`
	Notes           string       `json:"notes,omitempty"`
}

// Validate checks the plan and actual dates independently. A trip may
// start and finish entirely outside its originally scheduled window.
func (e Event) Validate() error {
	if !e.VehicleID.Valid || strings.TrimSpace(e.Name) == "" || strings.TrimSpace(e.Kind) == "" {
		return validation.Error("event needs a vehicle, kind and name")
	}
	if !validation.FiniteDates(e.PlannedStartOn, e.PlannedFinishOn, e.StartedOn, e.FinishedOn) {
		return validation.Error("planned_start_on, planned_finish_on, started_on and finished_on must be finite calendar dates")
	}
	if e.PlannedStartOn != nil && e.PlannedFinishOn != nil && e.PlannedFinishOn.Time.Format(time.DateOnly) < e.PlannedStartOn.Time.Format(time.DateOnly) {
		return validation.Error("planned finish precedes planned start")
	}
	if e.StartedOn != nil && e.FinishedOn != nil && e.FinishedOn.Time.Format(time.DateOnly) < e.StartedOn.Time.Format(time.DateOnly) {
		return validation.Error("finished_on precedes started_on")
	}
	return nil
}

// LogbookEntry records a local day in a vehicle's history. It can predate
// ownership. Body is Markdown and may be empty for a photo. AuthorID credits
// an optional contributor independently of the authenticated editor.
// EventID is an explicit link and need not overlap the event dates.
type LogbookEntry struct {
	VehicleID         pgtype.UUID  `json:"vehicle_id"`
	OccurredOn        pgtype.Date  `json:"occurred_on"`
	OccurredAt        *time.Time   `json:"occurred_at,omitempty"`
	TimeZone          *string      `json:"time_zone,omitempty"`
	OdometerReadingID *pgtype.UUID `json:"odometer_reading_id,omitempty"`
	EventID           *pgtype.UUID `json:"event_id,omitempty"`
	AuthorID          *pgtype.UUID `json:"author_id,omitempty"`
	Title             *string      `json:"title,omitempty"`
	Body              string       `json:"body,omitempty"`
}

// Validate requires a vehicle and local day. A known instant must agree
// with that day in the source time zone.
func (e LogbookEntry) Validate() error {
	if !e.VehicleID.Valid || !validation.FiniteDates(&e.OccurredOn) {
		return validation.Error("supply vehicle_id and a finite occurred_on")
	}
	return validation.ObservationTime(e.OccurredOn, e.OccurredAt, e.TimeZone)
}
