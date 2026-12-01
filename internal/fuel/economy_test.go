package fuel_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/nugget/shadetree/internal/fuel"
)

func ExampleCompute() {
	fills := []fuel.Fill{
		{Fields: fuel.Fields{Odometer: 1000, Volume: 100000}},
		{Fields: fuel.Fields{Odometer: 1120, Volume: 40000, Partial: true}},
		{Fields: fuel.Fields{Odometer: 1300, Volume: 60000}},
	}
	results := fuel.Compute(fills)
	for i, result := range results {
		if result.Valid {
			fmt.Printf("Fill %d: %.2f MPG\n", i+1, result.Value)
		}
	}
	// Output: Fill 3: 30.00 MPG
}

func ExampleOverall() {
	fills := []fuel.Fill{
		{Fields: fuel.Fields{Odometer: 1000, Volume: 100000}},
		{Fields: fuel.Fields{Odometer: 1300, Volume: 100000}},
		{Fields: fuel.Fields{Odometer: 1500, Volume: 50000}},
	}
	value, valid := fuel.Overall(fills, fuel.Compute(fills))
	fmt.Printf("%.2f MPG (valid: %t)\n", value, valid)
	// Output: 33.33 MPG (valid: true)
}

func TestCompute(t *testing.T) {
	t.Parallel()
	full := func(odometer, volume int64) fuel.Fill {
		return fuel.Fill{Fields: fuel.Fields{Odometer: odometer, Volume: fuel.Volume(volume * 10_000)}}
	}
	partial := func(odometer, volume int64) fuel.Fill {
		return fuel.Fill{Fields: fuel.Fields{Odometer: odometer, Volume: fuel.Volume(volume * 10_000), Partial: true}}
	}
	afterMissed := func(f fuel.Fill) fuel.Fill { f.FollowsMissedFill = true; return f }
	none := fuel.Economy{}
	mpg := func(value float64, since int) fuel.Economy {
		return fuel.Economy{Valid: true, Value: value, Since: since}
	}
	tests := []struct {
		name  string
		fills []fuel.Fill
		want  []fuel.Economy
	}{
		{name: "no fills"},
		{name: "first fill has none", fills: []fuel.Fill{full(100, 10)}, want: []fuel.Economy{none}},
		{
			name:  "full fills",
			fills: []fuel.Fill{full(100, 10), full(400, 10), full(650, 10)},
			want:  []fuel.Economy{none, mpg(30, 0), mpg(25, 1)},
		},
		{
			name:  "partials accumulate and the baseline's own volume is excluded",
			fills: []fuel.Fill{full(100, 99), partial(200, 4), partial(300, 4), full(400, 2)},
			want:  []fuel.Economy{none, none, none, mpg(30, 0)},
		},
		{
			name:  "a full fill after a missed fill starts over as the baseline",
			fills: []fuel.Fill{full(100, 10), full(400, 10), afterMissed(full(900, 10)), full(1200, 10)},
			want:  []fuel.Economy{none, mpg(30, 0), none, mpg(30, 2)},
		},
		{
			name:  "a partial fill after a missed fill leaves no baseline",
			fills: []fuel.Fill{full(100, 10), afterMissed(partial(500, 5)), partial(600, 5), full(800, 10), full(1100, 10)},
			want:  []fuel.Economy{none, none, none, none, mpg(30, 3)},
		},
		{
			name:  "a partial first fill leaves no baseline",
			fills: []fuel.Fill{partial(100, 5), full(300, 10), full(600, 10)},
			want:  []fuel.Economy{none, none, mpg(30, 1)},
		},
		{
			name:  "fractional volumes",
			fills: []fuel.Fill{full(1000, 10), {Fields: fuel.Fields{Odometer: 1303, Volume: 101250}}},
			want:  []fuel.Economy{none, mpg(303/10.125, 0)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := fuel.Compute(test.fills)
			if len(got) != len(test.fills) {
				t.Fatalf("Compute() returned %d results for %d fills", len(got), len(test.fills))
			}
			for i := range got {
				g, w := got[i], test.want[i]
				if g.Valid != w.Valid || g.Since != w.Since || math.Abs(g.Value-w.Value) > 1e-9 {
					t.Errorf("fill %d: Compute() = %+v, want %+v", i, g, w)
				}
			}
		})
	}
}

func TestOverall(t *testing.T) {
	t.Parallel()
	gallons := func(v int64) fuel.Volume { return fuel.Volume(v * 10_000) }
	tests := []struct {
		name   string
		fills  []fuel.Fill
		want   float64
		wantOK bool
	}{
		{name: "no fills"},
		{name: "one fill", fills: []fuel.Fill{{Fields: fuel.Fields{Odometer: 100, Volume: gallons(10)}}}},
		{
			name: "stretches weighted by volume, with a missed fill between them",
			fills: []fuel.Fill{
				{Fields: fuel.Fields{Odometer: 100, Volume: gallons(10)}},
				{Fields: fuel.Fields{Odometer: 400, Volume: gallons(10)}},
				{Fields: fuel.Fields{Odometer: 500, Volume: gallons(4), Partial: true}},
				{Fields: fuel.Fields{Odometer: 700, Volume: gallons(6)}},
				{Fields: fuel.Fields{Odometer: 5000, Volume: gallons(9), FollowsMissedFill: true}},
				{Fields: fuel.Fields{Odometer: 5100, Volume: gallons(5)}},
			},
			// (300 + 300 + 100) miles over (10 + 10 + 5) gallons.
			want: 28, wantOK: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, ok := fuel.Overall(test.fills, fuel.Compute(test.fills))
			if ok != test.wantOK || math.Abs(got-test.want) > 1e-9 {
				t.Fatalf("Overall() = %v, %v; want %v, %v", got, ok, test.want, test.wantOK)
			}
		})
	}
}
