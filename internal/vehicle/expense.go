package vehicle

import (
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Expense records a standalone purchase such as an extended warranty.
// Fuel, visits and registrations already carry their own costs. IncurredOn
// is the local transaction day. EventID can link an advance purchase.
// Cost is in major units of Currency. Nil means unknown and zero means free.
type Expense struct {
	VehicleID     pgtype.UUID     `json:"vehicle_id"`
	IncurredOn    pgtype.Date     `json:"incurred_on"`
	Description   string          `json:"description"`
	EventID       *pgtype.UUID    `json:"event_id,omitempty"`
	Category      *string         `json:"category,omitempty"`
	Expected      *bool           `json:"expected,omitempty"`
	Vendor        *string         `json:"vendor,omitempty"`
	Cost          *pgtype.Numeric `json:"cost,omitempty"`
	Currency      *string         `json:"currency,omitempty"`
	PaymentSource *string         `json:"payment_source,omitempty"`
	PaymentWallet *string         `json:"payment_wallet,omitempty"`
	CardPresent   *bool           `json:"card_present,omitempty"`
	Notes         string          `json:"notes,omitempty"`
}

// Validate requires a vehicle, a local day and a nonblank description.
// The category is a garage label. The store checks any event link.
func (e Expense) Validate() error {
	if !e.VehicleID.Valid || !validation.FiniteDates(&e.IncurredOn) || strings.TrimSpace(e.Description) == "" {
		return validation.Error("supply vehicle_id, a finite incurred_on and a description")
	}
	if e.Category != nil && strings.TrimSpace(*e.Category) == "" {
		return validation.Error("omit category or supply a nonblank label")
	}
	return validation.Cost(e.Cost, e.Currency)
}
