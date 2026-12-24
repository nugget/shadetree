package vehicle

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Registration describes one confirmed term. Attach a renewal notice to
// the expiring term and record the next term only when confirmed. Plate
// is the value on the evidence, independent of the current vehicle profile.
// Dates are local calendar days. ExpiresOn is inclusive. Leave StartsOn
// nil if only the expiration is known. RemindOn overrides a client's
// preferred reminder date. Cost is the total in major units of Currency.
// Nil fields are unknown. A wallet alone does not establish card presence.
type Registration struct {
	VehicleID         pgtype.UUID     `json:"vehicle_id"`
	Jurisdiction      *string         `json:"jurisdiction,omitempty"`
	RegistrationClass *string         `json:"registration_class,omitempty"`
	Plate             *string         `json:"plate,omitempty"`
	IssuedOn          *pgtype.Date    `json:"issued_on,omitempty"`
	StartsOn          *pgtype.Date    `json:"starts_on,omitempty"`
	ExpiresOn         *pgtype.Date    `json:"expires_on,omitempty"`
	RemindOn          *pgtype.Date    `json:"remind_on,omitempty"`
	Cost              *pgtype.Numeric `json:"cost,omitempty"`
	Currency          *string         `json:"currency,omitempty"`
	PaymentSource     *string         `json:"payment_source,omitempty"`
	PaymentWallet     *string         `json:"payment_wallet,omitempty"`
	CardPresent       *bool           `json:"card_present,omitempty"`
	Notes             string          `json:"notes,omitempty"`
}

// Validate requires a vehicle and checks known dates, cost and currency.
// Issue and reminder dates may fall outside the effective term.
func (r Registration) Validate() error {
	if !r.VehicleID.Valid {
		return validation.Error("registration needs a vehicle")
	}
	for _, d := range []*pgtype.Date{r.IssuedOn, r.StartsOn, r.ExpiresOn, r.RemindOn} {
		if d != nil && !validDate(*d) {
			return validation.Error("registration dates must be finite calendar dates")
		}
	}
	if r.StartsOn != nil && r.ExpiresOn != nil && r.ExpiresOn.Time.Format(time.DateOnly) < r.StartsOn.Time.Format(time.DateOnly) {
		return validation.Error("registration expiration precedes its start")
	}
	return validation.Cost(r.Cost, r.Currency)
}

// RegistrationRenewal summarizes an active vehicle on the workshop calendar.
// CoverageStatus is current, expired, upcoming, unknown or no_record.
// Plate comes from the vehicle profile. A confirmed renewal can extend
// RenewBy beyond CurrentExpiresOn even when a start date is unknown.
// DaysUntilRenewal is negative after the deadline, zero on the last day and
// nil without a known deadline. Missing evidence cannot establish a lapse.
type RegistrationRenewal struct {
	VehicleID             pgtype.UUID  `json:"vehicle_id"`
	DisplayName           string       `json:"display_name"`
	Plate                 *string      `json:"plate,omitempty"`
	CoverageStatus        string       `json:"coverage_status"`
	CurrentRegistrationID *pgtype.UUID `json:"current_registration_id,omitempty"`
	CurrentExpiresOn      *pgtype.Date `json:"current_expires_on,omitempty"`
	NextStartsOn          *pgtype.Date `json:"next_starts_on,omitempty"`
	RenewalRegistrationID *pgtype.UUID `json:"renewal_registration_id,omitempty"`
	RenewBy               *pgtype.Date `json:"renew_by,omitempty"`
	DaysUntilRenewal      *int32       `json:"days_until_renewal,omitempty"`
	RemindOn              *pgtype.Date `json:"remind_on,omitempty"`
}
