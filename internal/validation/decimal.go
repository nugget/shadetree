package validation

import (
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// FitsDecimal reports whether a finite number fits a PostgreSQL numeric
// column of the given precision and scale without rounding. The sign takes
// no space in the precision.
func FitsDecimal(n pgtype.Numeric, precision, scale int64) bool {
	if !n.Valid || n.NaN || n.InfinityModifier != pgtype.Finite || n.Int == nil {
		return false
	}
	digits := len(strings.TrimPrefix(n.Int.String(), "-"))
	return int64(n.Exp) >= -scale && int64(digits)+int64(n.Exp) <= precision-scale
}

// Cost checks a nonnegative total in major units and a current or historical
// ISO 4217 code. Either value may be nil when unknown. Zero is a known cost.
func Cost(cost *pgtype.Numeric, currency *string) error {
	if cost != nil && (!FitsDecimal(*cost, 14, 4) || cost.Int.Sign() < 0) {
		return Error("cost must be nonnegative with at most 10 whole digits and 4 decimal places")
	}
	if currency != nil && !knownCurrency(*currency) {
		return Error("expected a current or historical ISO 4217 currency code")
	}
	return nil
}
