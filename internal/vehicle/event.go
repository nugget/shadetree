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

// Participation records the plan and actual attendance independently.
// A nil flag means that part of the history is unknown.
type Participation struct {
	VehicleID pgtype.UUID `json:"vehicle_id"`
	Planned   *bool       `json:"planned,omitempty"`
	Attended  *bool       `json:"attended,omitempty"`
	Notes     string      `json:"notes,omitempty"`
}

// EventReading explicitly associates one existing reading with a participant.
// Role is "start" or "finish" when the source identifies a boundary. Leave
// it nil for other evidence. A date match alone never assigns a role.
type EventReading struct {
	OdometerReadingID pgtype.UUID `json:"odometer_reading_id"`
	Role              *string     `json:"role,omitempty"`
}

// EventVehicle holds a vehicle's participation and its explicit links.
// OdometerReadings can be empty. A reading can mark both boundaries.
type EventVehicle struct {
	Participation
	OdometerReadings []EventReading `json:"odometer_readings,omitempty"`
}

func (v EventVehicle) validateReadings() error {
	boundaries := make(map[string]bool)
	seen := make(map[pgtype.UUID]bool)
	for _, link := range v.OdometerReadings {
		if !link.OdometerReadingID.Valid {
			return validation.Error("supply an odometer_reading_id for each event reading")
		}
		if link.Role != nil {
			if *link.Role != "start" && *link.Role != "finish" {
				return validation.Error("event reading role must be start or finish")
			}
			if boundaries[*link.Role] {
				return validation.Error("supply at most one start and one finish per vehicle")
			}
			boundaries[*link.Role] = true
		}
		// A stationary vehicle can use the same reading for both roles.
		if hasRole, exists := seen[link.OdometerReadingID]; exists && (!hasRole || link.Role == nil) {
			return validation.Error("omit duplicate odometer readings on a vehicle")
		}
		seen[link.OdometerReadingID] = link.Role != nil
	}
	return nil
}

// Event holds the shared details and the complete set of known vehicles.
// A new event can omit Vehicles. Replacements must include the list, even
// when empty. Each vehicle can appear at most once. On replacement omit
// a reading link to remove it. The independent reading remains in history.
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
		if err := v.validateReadings(); err != nil {
			return err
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
