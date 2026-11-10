package fuel_test

import (
	"math"
	"testing"

	"github.com/nugget/shadetree/internal/fuel"
)

func TestCompute(t *testing.T) {
	t.Parallel()
	full := func(odometer, volume int64) fuel.Fill { return fuel.Fill{Odometer: odometer, Volume: volume * 10_000} }
	partial := func(odometer, volume int64) fuel.Fill {
		return fuel.Fill{Odometer: odometer, Volume: volume * 10_000, Partial: true}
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
			fills: []fuel.Fill{full(1000, 10), {Odometer: 1303, Volume: 101250}},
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
