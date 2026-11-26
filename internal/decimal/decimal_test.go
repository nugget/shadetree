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
