// Package fuel defines a fuel fill as Shadetree records it, [Fill], and
// computes fuel economy from a vehicle's fills, following the rule in
// docs/design.md that matches Road Trip MPG's own column. A fill's volume and
// unit price are exact decimals, [Volume] and [UnitPrice], never floats.
//
// # Economy
//
// Economy is measured only at full fills. Each one is measured from the most
// recent earlier full fill, its baseline: the distance between their odometer
// readings divided by the volume of every fill after the baseline, up to and
// including this one. Partial fills accumulate toward the next full fill, and
// the baseline's own volume is excluded because it refilled fuel burned
// before the baseline. A vehicle's first fill, and any fill that follows a
// missed fill, starts over: its own volume and all fuel recorded before it are
// dropped, and if it is a full fill it becomes the next baseline. Otherwise
// the next full fill becomes the baseline, without a value of its own.
//
// [Compute] returns the economy at each fill, and [Overall] combines those
// results into one figure for the vehicle. Both are pure functions. Their
// values are in the vehicle's own units and are never converted between unit
// systems.
package fuel

// Economy is the result of [Compute] at one fill.
type Economy struct {
	// Valid is false where there is no economy: at a partial fill, at a
	// vehicle's first fill or one that follows a missed fill, and at a full
	// fill with no baseline since the last start over.
	Valid bool
	// Value is distance per volume in the vehicle's own units, such as miles
	// per US gallon or kilometers per liter. It is 0 when Valid is false.
	Value float64
	// Since is the index, in the slice passed to Compute, of the full fill
	// that Value was measured from. It is 0 when Valid is false.
	Since int
}

// Compute returns one [Economy] per fill, at the same index, by the rule in
// the package documentation. It reads only each fill's odometer, volume, and
// flags. It does not modify fills, and nil or empty input returns an empty
// result.
//
// Fills must be one vehicle's, in its units, in nondecreasing odometer order,
// with positive volumes. Compute does not check these preconditions;
// out-of-order readings give negative or meaningless values.
func Compute(fills []Fill) []Economy {
	results := make([]Economy, len(fills))
	baseline := -1
	var volume Volume
	for i, fill := range fills {
		if i == 0 || fill.FollowsMissedFill {
			volume = 0
			baseline = -1
			if !fill.Partial {
				baseline = i
			}
			continue
		}
		volume += fill.Volume
		if fill.Partial {
			continue
		}
		if baseline >= 0 && volume > 0 {
			distance := fill.Odometer - fills[baseline].Odometer
			results[i] = Economy{
				Valid: true,
				Value: float64(distance) / float64(volume) * scale,
				Since: baseline,
			}
		}
		baseline = i
		volume = 0
	}
	return results
}

// scale converts a Volume to whole units. It must equal 10^VolumeScale; Go
// has no exponent operator for constants, so it is written out and TestScale
// checks it.
const scale = 10_000

// Overall returns the economy across every stretch that [Compute] measured:
// the stretches' total distance divided by their total volume, so a long
// stretch counts for more than a short one. Fuel that no valid result covers,
// such as partial fills before a missed fill, is left out. Overall reports
// false, with a value of 0, when economies holds no valid result.
//
// Pass fills unchanged together with Compute's result for them. Overall may
// panic if economies came from different fills.
func Overall(fills []Fill, economies []Economy) (float64, bool) {
	var distance int64
	var volume Volume
	for i, economy := range economies {
		if !economy.Valid {
			continue
		}
		distance += fills[i].Odometer - fills[economy.Since].Odometer
		for _, fill := range fills[economy.Since+1 : i+1] {
			volume += fill.Volume
		}
	}
	if volume == 0 {
		return 0, false
	}
	return float64(distance) / float64(volume) * scale, true
}
