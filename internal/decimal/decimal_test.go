package decimal_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/decimal"
)

func TestParseScaled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text    string
		scale   int
		want    int64
		wantErr string
	}{
		{text: "35.43", scale: 2, want: 3543},
		{text: "35.4", scale: 2, want: 3540},
		{text: "35", scale: 2, want: 3500},
		{text: "4.005", scale: 2, want: 401},
		{text: "4.0049", scale: 2, want: 400},
		{text: "0.995", scale: 2, want: 100},
		{text: "1209.5", scale: 0, want: 1210},
		{text: "1209.4999", scale: 0, want: 1209},
		{text: "007.10", scale: 4, want: 71000},
		{text: "9223372036854775807", scale: 0, want: 9223372036854775807},
		{text: "9223372036854775807.5", scale: 0, wantErr: "too large"},
		{text: "92233720368547758.08", scale: 2, wantErr: "too large"},
		{text: "", scale: 2, wantErr: "not a non-negative decimal"},
		{text: "-1", scale: 2, wantErr: "not a non-negative decimal"},
		{text: "1e3", scale: 2, wantErr: "not a non-negative decimal"},
		{text: ".5", scale: 2, wantErr: "not a non-negative decimal"},
		{text: "1.", scale: 2, wantErr: "not a non-negative decimal"},
		{text: "1", scale: -1, wantErr: "scale -1 is negative"},
		{text: "1.5", scale: -2, wantErr: "scale -2 is negative"},
	}
	for _, test := range tests {
		got, err := decimal.ParseScaled(test.text, test.scale)
		if test.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Errorf("ParseScaled(%q, %d) error = %v, want %q", test.text, test.scale, err, test.wantErr)
			}
			continue
		}
		if err != nil || got != test.want {
			t.Errorf("ParseScaled(%q, %d) = %d, %v; want %d", test.text, test.scale, got, err, test.want)
		}
	}
}

func TestFormatScaled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		value int64
		scale int
		want  string
	}{
		{value: 101250, scale: 4, want: "10.1250"},
		{value: 1, scale: 4, want: "0.0001"},
		{value: 0, scale: 4, want: "0.0000"},
		{value: 3543, scale: 2, want: "35.43"},
		{value: 5, scale: 2, want: "0.05"},
		{value: 1210, scale: 0, want: "1210"},
		{value: math.MaxInt64, scale: 2, want: "92233720368547758.07"},
		{value: -5, scale: 0, want: "-5"},
		{value: -5, scale: 1, want: "-0.5"},
		{value: -5, scale: 2, want: "-0.05"},
		{value: -100, scale: 0, want: "-100"},
		{value: -100, scale: 2, want: "-1.00"},
		{value: -100, scale: 3, want: "-0.100"},
		{value: -100, scale: 4, want: "-0.0100"},
		{value: -1234, scale: 0, want: "-1234"},
		{value: -1234, scale: 2, want: "-12.34"},
		{value: -1234, scale: 4, want: "-0.1234"},
		{value: -1234, scale: 6, want: "-0.001234"},
		{value: math.MinInt64, scale: 0, want: "-9223372036854775808"},
		{value: math.MinInt64, scale: 2, want: "-92233720368547758.08"},
		{value: math.MinInt64, scale: 19, want: "-0.9223372036854775808"},
		{value: math.MinInt64, scale: 20, want: "-0.09223372036854775808"},
	}
	for _, test := range tests {
		if got := decimal.FormatScaled(test.value, test.scale); got != test.want {
			t.Errorf("FormatScaled(%d, %d) = %q, want %q", test.value, test.scale, got, test.want)
		}
		if test.value < 0 {
			// ParseScaled accepts only non-negative text.
			continue
		}
		if back, err := decimal.ParseScaled(test.want, test.scale); err != nil || back != test.value {
			t.Errorf("ParseScaled(FormatScaled(%d, %d)) = %d, %v", test.value, test.scale, back, err)
		}
	}
}

func TestFormatScaledNegativeScale(t *testing.T) {
	t.Parallel()
	for _, scale := range []int{-1, -4} {
		func() {
			defer func() {
				got := recover()
				want := fmt.Sprintf("decimal.FormatScaled: scale %d is negative", scale)
				if got != want {
					t.Errorf("FormatScaled(1, %d) panicked with %v, want %q", scale, got, want)
				}
			}()
			decimal.FormatScaled(1, scale)
		}()
	}
}

func TestParseExact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text  string
		scale int
		want  int64
		ok    bool
	}{
		{"1.5", 3, 1500, true}, {"1.500", 3, 1500, true}, {"1.5000", 3, 1500, true}, {"0.001", 3, 1, true},
		{"9999999.999", 3, 9999999999, true}, {"-0.01", 3, -10, true}, {"2", 3, 2000, true}, {"0", 0, 0, true},
		{"1.2345", 3, 0, false}, {"1e3", 3, 0, false}, {"+1", 3, 0, false}, {" 1", 3, 0, false}, {"1.", 3, 0, false},
		{".5", 3, 0, false}, {"NaN", 3, 0, false}, {"Infinity", 3, 0, false}, {`"2"`, 3, 0, false},
		{"99999999999999999999", 3, 0, false}, {"1", -1, 0, false},
	}
	for _, test := range tests {
		got, err := decimal.ParseExact(test.text, test.scale)
		if (err == nil) != test.ok || got != test.want {
			t.Errorf("ParseExact(%q, %d) = %d, %v; want %d, ok %t", test.text, test.scale, got, err, test.want, test.ok)
		}
	}
}

func TestFormatShortest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		value int64
		scale int
		want  string
	}{
		{1500, 3, "1.5"}, {2000, 3, "2"}, {-250, 3, "-0.25"}, {1, 3, "0.001"}, {0, 3, "0"}, {12, 0, "12"},
		{9999999999, 3, "9999999.999"}, {math.MinInt64, 4, "-922337203685477.5808"},
	}
	for _, test := range tests {
		if got := decimal.FormatShortest(test.value, test.scale); got != test.want {
			t.Errorf("FormatShortest(%d, %d) = %q, want %q", test.value, test.scale, got, test.want)
		}
	}
}

// FuzzShortestRoundTrip checks that ParseExact reads back whatever
// FormatShortest writes, for every int64 at every scale records use.
func FuzzShortestRoundTrip(f *testing.F) {
	for _, seed := range []int64{0, 1, -1, 1500, math.MaxInt64, math.MinInt64} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value int64) {
		for scale := range 5 {
			text := decimal.FormatShortest(value, scale)
			got, err := decimal.ParseExact(text, scale)
			if err != nil || got != value {
				t.Fatalf("ParseExact(FormatShortest(%d, %d) = %q) = %d, %v", value, scale, text, got, err)
			}
		}
	})
}
