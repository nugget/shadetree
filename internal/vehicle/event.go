package vehicle

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// EventDetails describes one planned or historical fleet activity.
// Kind is a site label such as road_trip or track_day. The planned and
// actual local date ranges are independent and inclusive. Nil dates and
// a nil location mean the source did not supply that information.
type EventDetails struct {
	Kind            string       `json:"kind"`
	Name            string       `json:"name"`
	PlannedStartOn  *pgtype.Date `json:"planned_start_on,omitempty"`
	PlannedFinishOn *pgtype.Date `json:"planned_finish_on,omitempty"`
	StartedOn       *pgtype.Date `json:"started_on,omitempty"`
	FinishedOn      *pgtype.Date `json:"finished_on,omitempty"`
	Notes           string       `json:"notes,omitempty"`
	Location        *string      `json:"location,omitempty"`
}

// EventVehicle records one vehicle's participation in an [Event]. Optional
// Planned and Attended flags distinguish unknown from explicit false. The
// checkpoints identify existing readings on that vehicle. Their difference
// measures all travel between observations, including travel to a venue.
type EventVehicle struct {
	VehicleID     pgtype.UUID  `json:"vehicle_id"`
	Planned       *bool        `json:"planned,omitempty"`
	Attended      *bool        `json:"attended,omitempty"`
	OdometerInID  *pgtype.UUID `json:"odometer_in_id,omitempty"`
	OdometerOutID *pgtype.UUID `json:"odometer_out_id,omitempty"`
	Notes         string       `json:"notes,omitempty"`
}

// Event holds the shared details and the complete set of known vehicles.
// A new event can omit Vehicles. Replacements must include the list, even
// when empty. Each vehicle can appear at most once.
type Event struct {
	EventDetails
	Vehicles []EventVehicle `json:"vehicles"`
}

// Validate checks the shared details, independent date ranges and distinct
// vehicle IDs. Storage verifies each vehicle and its checkpoint ownership.
func (e Event) Validate() error {
	if strings.TrimSpace(e.Name) == "" || strings.TrimSpace(e.Kind) == "" {
		return validation.Error("event needs a kind and name")
	}
	seen := make(map[pgtype.UUID]bool, len(e.Vehicles))
	for _, v := range e.Vehicles {
		if !v.VehicleID.Valid || seen[v.VehicleID] {
			return validation.Error("supply each participating vehicle_id exactly once")
		}
		seen[v.VehicleID] = true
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
