// Package work describes a garage's services, maintenance requests and
// actual visits. A request, a completed service and a release of a vehicle
// restriction each record a separate decision.
package work

import (
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// Service identifies a kind of work shared across the fleet. Renaming
// a service leaves existing completions attached to the same identity.
// Indicator groups reminders visually. A custom IndicatorPNG gives the
// service its own lamp. Omit both fields for the general service wrench.
type Service struct {
	Name         string  `json:"name"`
	Description  string  `json:"description,omitempty"`
	Indicator    *string `json:"indicator,omitempty"`
	IndicatorPNG *[]byte `json:"indicator_png,omitempty"`
}

// ServiceIndicators returns the optional dashboard symbols in panel order.
func ServiceIndicators() []string {
	return []string{"oil", "brakes", "tires", "battery", "coolant", "air_filter"}
}

// Validate checks the shared label and optional symbol. A symbol never
// determines how work is credited or when it is due.
func (s Service) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return validation.Error("supply a nonblank name")
	}
	if s.Indicator != nil && !slices.Contains(ServiceIndicators(), *s.Indicator) {
		return validation.Error("unknown service indicator")
	}
	if s.Indicator != nil && s.IndicatorPNG != nil {
		return validation.Error("choose a built-in indicator or a custom PNG")
	}
	return nil
}

// Workshop describes an external provider, including an independent shop
// or a dealer. In-house work identifies participants by account instead.
type Workshop struct {
	Name  string `json:"name"`
	Notes string `json:"notes,omitempty"`
}

// Visit describes one job, possibly still open. Dates are local days.
// Each checkpoint refers to an independent reading on this vehicle.
// Cost is the owner total in major units of Currency. Zero means no
// charge. Nil payment, classification and date fields are unknown.
type Visit struct {
	VehicleID     pgtype.UUID     `json:"vehicle_id"`
	ProviderKind  string          `json:"provider_kind"`
	WorkshopID    *pgtype.UUID    `json:"workshop_id,omitempty"`
	Summary       string          `json:"summary"`
	Notes         string          `json:"notes,omitempty"`
	StartedOn     *pgtype.Date    `json:"started_on,omitempty"`
	CompletedOn   *pgtype.Date    `json:"completed_on,omitempty"`
	OdometerInID  *pgtype.UUID    `json:"odometer_in_id,omitempty"`
	OdometerOutID *pgtype.UUID    `json:"odometer_out_id,omitempty"`
	InvoiceNumber *string         `json:"invoice_number,omitempty"`
	Cost          *pgtype.Numeric `json:"cost,omitempty"`
	Currency      *string         `json:"currency,omitempty"`
	PaymentSource *string         `json:"payment_source,omitempty"`
	PaymentWallet *string         `json:"payment_wallet,omitempty"`
	CardPresent   *bool           `json:"card_present,omitempty"`
	WorkKind      *string         `json:"work_kind,omitempty"`
	Expected      *bool           `json:"expected,omitempty"`
}

// Checkpoint adds a reading to an empty intake ("in") or outgoing ("out")
// slot on a visit. The observation keeps its own date and source.
type Checkpoint struct {
	vehicle.OdometerReading
	Checkpoint string `json:"checkpoint"`
}

// Performed records work actually done. Recommendations belong in notes.
// Only completed visits contribute to service history. To credit a fixed
// or one-time milestone, include its schedule and one-based occurrence.
// Rolling intervals use the service ID alone.
type Performed struct {
	ServiceID         pgtype.UUID  `json:"service_id"`
	Notes             string       `json:"notes,omitempty"`
	ServiceScheduleID *pgtype.UUID `json:"service_schedule_id,omitempty"`
	Occurrence        *int32       `json:"occurrence,omitempty"`
}

// Attempt records one visit's outcome for a squawk. A failed attempt
// remains in history. Success does not close the squawk or lift a hold.
type Attempt struct {
	SquawkID pgtype.UUID `json:"squawk_id"`
	Outcome  *string     `json:"outcome,omitempty"`
}

// Record saves a visit and its relationships together. Each ID may occur
// once per list. Technicians are explicit participant account IDs, independent
// of who transcribed the work. Optional splits allocate the entire cost
// without affecting service credit. Send an empty list to clear one.
type Record struct {
	Visit
	Services    []Performed   `json:"services,omitempty"`
	Technicians []pgtype.UUID `json:"technicians,omitempty"`
	Squawks     []Attempt     `json:"squawks,omitempty"`
	Splits      []Split       `json:"splits,omitempty"`
}

// Validate checks the provider, dates, cost, classification and unique
// link targets. The store checks that references exist on the right vehicle.
func (r Record) Validate() error {
	if !r.VehicleID.Valid || strings.TrimSpace(r.Summary) == "" {
		return validation.Error("work needs a vehicle and summary")
	}
	switch r.ProviderKind {
	case "external", "in_house", "unknown":
	default:
		return validation.Error("provider_kind must be external, in_house or unknown")
	}
	if r.WorkshopID != nil && r.ProviderKind != "external" {
		return validation.Error("workshop_id requires an external provider")
	}
	if len(r.Technicians) > 0 && r.ProviderKind != "in_house" {
		return validation.Error("only in-house work can credit technicians")
	}
	if !validation.FiniteDates(r.StartedOn, r.CompletedOn) || r.StartedOn != nil && r.CompletedOn != nil &&
		r.CompletedOn.Time.Format(time.DateOnly) < r.StartedOn.Time.Format(time.DateOnly) {
		return validation.Error("use finite dates with completed_on on or after started_on")
	}
	if r.WorkKind != nil {
		switch *r.WorkKind {
		case "maintenance", "repair", "modification", "mixed":
		default:
			return validation.Error("work_kind must be maintenance, repair, modification or mixed")
		}
	}
	if !unique(r.Technicians, func(id pgtype.UUID) pgtype.UUID { return id }) ||
		!unique(r.Services, func(s Performed) pgtype.UUID { return s.ServiceID }) ||
		!unique(r.Squawks, func(a Attempt) pgtype.UUID { return a.SquawkID }) {
		return validation.Error("supply each service, technician and squawk ID once")
	}
	for _, service := range r.Services {
		if service.ServiceScheduleID == nil && service.Occurrence == nil {
			continue
		}
		if r.CompletedOn == nil || service.ServiceScheduleID == nil || !service.ServiceScheduleID.Valid ||
			service.Occurrence == nil || *service.Occurrence < 1 {
			return validation.Error("supply a schedule and positive occurrence together on completed work")
		}
	}
	if err := validation.Cost(r.Cost, r.Currency); err != nil {
		return err
	}
	return validateSplits(r.Cost, r.Splits)
}

func unique[T any](items []T, key func(T) pgtype.UUID) bool {
	seen := make(map[pgtype.UUID]bool, len(items))
	for _, item := range items {
		id := key(item)
		if !id.Valid || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}
