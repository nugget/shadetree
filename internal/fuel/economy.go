// Package fuel computes fuel economy from a vehicle's fills.
package fuel

// VolumeScale is the number of decimal places a Fill's Volume keeps, as in
// fuel_logs.volume.
const VolumeScale = 4

// Fill is what an economy calculation needs from one fuel log.
type Fill struct {
	Odometer int64
	// Volume is in units of 10^-VolumeScale of the vehicle's volume unit.
	Volume            int64
	Partial           bool
	FollowsMissedFill bool
}

// Economy is the result at one fill.
type Economy struct {
	// Valid is false where there is no economy: at a partial fill, at a
	// vehicle's first fill or one that follows a missed fill, and at a full
	// fill with no earlier full fill to measure from.
	Valid bool
	// Value is distance per volume in the vehicle's own units, such as miles
	// per US gallon.
	Value float64
	// Since is the index of the full fill the value was measured from.
	Since int
}

// Compute returns one [Economy] per fill without modifying fills. Nil or empty
// input returns an empty result. Fills must use the same units, have positive
// volumes, and be in nondecreasing odometer order; Compute does not validate
// these preconditions. At a full fill it is the distance since the most recent
// earlier full fill, the baseline, divided by the volume of every fill after the
// baseline up to and including this one. A vehicle's first fill, and any fill
// that follows a missed fill, drops all earlier fuel; if it is a full fill, it
// becomes the next baseline.
func Compute(fills []Fill) []Economy {
	results := make([]Economy, len(fills))
	baseline := -1
	var volume int64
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

// scale converts a Volume to whole units.
const scale = 10_000

// Overall returns the economy across every stretch that [Compute] measured:
// their total distance divided by their total volume. It reports false when
// economies holds no valid result for fills. Pass the unchanged fills and the
// corresponding result of Compute; mismatched slices or indices may panic.
func Overall(fills []Fill, economies []Economy) (float64, bool) {
	var distance, volume int64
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
