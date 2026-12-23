package work

import (
	"math/big"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Split allocates part of a visit's owner cost in the original currency.
// WorkKind and Expected describe this share alone. Nil means unknown even
// when the visit has an overall classification.
type Split struct {
	Amount   pgtype.Numeric `json:"amount"`
	WorkKind *string        `json:"work_kind,omitempty"`
	Expected *bool          `json:"expected,omitempty"`
}

// Equal compares validated shares, ignoring trailing zeros in amounts.
func (s Split) Equal(other Split) bool {
	return equal(s.WorkKind, other.WorkKind) && equal(s.Expected, other.Expected) &&
		decimal(&s.Amount).Cmp(decimal(&other.Amount)) == 0
}

// Only convert bounded decimals to rationals. A submitted amount can
// carry an exponent far outside the scale of a cost column.
func validateSplits(total *pgtype.Numeric, splits []Split) error {
	if len(splits) == 0 {
		return nil
	}
	if total == nil {
		return validation.Error("supply the visit cost before splitting it")
	}
	sum := new(big.Rat)
	for _, s := range splits {
		if !validation.FitsDecimal(s.Amount, 14, 4) || s.Amount.Int.Sign() < 0 {
			return validation.Error("each split needs a nonnegative amount with at most 10 whole digits and 4 decimal places")
		}
		if s.WorkKind != nil {
			switch *s.WorkKind {
			case "maintenance", "repair", "modification":
			default:
				return validation.Error("split work_kind must be maintenance, repair or modification")
			}
		}
		sum.Add(sum, decimal(&s.Amount))
	}
	if sum.Cmp(decimal(total)) != 0 {
		return validation.Error("split amounts must add up to the visit cost")
	}
	return nil
}

// Cost is a report row for one visit or one balanced share of a visit.
// Sum known costs within a currency and count distinct WorkRecordIDs for
// visits. An unbalanced allocation falls back to the original visit total.
// Nil CompletedOn identifies work that is still open.
type Cost struct {
	WorkRecordID pgtype.UUID     `json:"work_record_id"`
	VehicleID    pgtype.UUID     `json:"vehicle_id"`
	CompletedOn  *pgtype.Date    `json:"completed_on,omitempty"`
	Currency     *string         `json:"currency,omitempty"`
	WorkKind     *string         `json:"work_kind,omitempty"`
	Expected     *bool           `json:"expected,omitempty"`
	Cost         *pgtype.Numeric `json:"cost,omitempty"`
	SplitStatus  string          `json:"split_status"`
}
