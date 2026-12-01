package fuel_test

import (
	"fmt"

	"github.com/nugget/shadetree/internal/fuel"
)

// A fill that follows a missed fill has no value and becomes the baseline for
// the next full fill; the fuel before it is never counted.
func ExampleCompute_missedFill() {
	fills := []fuel.Fill{
		{Fields: fuel.Fields{Odometer: 1000, Volume: 100000}},
		{Fields: fuel.Fields{Odometer: 1300, Volume: 100000}},
		{Fields: fuel.Fields{Odometer: 5000, Volume: 90000, FollowsMissedFill: true}},
		{Fields: fuel.Fields{Odometer: 5250, Volume: 100000}},
	}
	for i, result := range fuel.Compute(fills) {
		if result.Valid {
			fmt.Printf("Fill %d: %.2f MPG since fill %d\n", i+1, result.Value, result.Since+1)
		} else {
			fmt.Printf("Fill %d: none\n", i+1)
		}
	}
	// Output:
	// Fill 1: none
	// Fill 2: 30.00 MPG since fill 1
	// Fill 3: none
	// Fill 4: 25.00 MPG since fill 3
}
