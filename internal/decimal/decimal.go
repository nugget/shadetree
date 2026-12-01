// Package decimal converts between plain decimal text and integers scaled by
// a power of ten, without floating point. Importers parse a source's odometer
// readings, fuel volumes, prices, and costs with it; importers and pages
// format scaled values back to text. [ParseExact] and [FormatShortest] serve
// the exact decimal types of Shadetree's own records, which must never round.
//
// A scale is a count of decimal places: at scale 2, "35.43" is 3543, as for
// cents; at scale 4, "10.125" is 101250, as for fuel volumes. A negative
// scale is refused: [ParseScaled] returns an error and [FormatScaled] panics.
// ParseScaled accepts only non-negative text; FormatScaled formats any value,
// writing a negative one with a leading "-". For a non-negative value,
// ParseScaled of FormatScaled's result at the same scale returns the original
// value. The reverse need not return the original text: parsing rounds extra
// decimal places, and formatting writes exactly scale of them and no extra
// leading zeros.
package decimal

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// plain is the only accepted syntax: ASCII digits with an optional fraction.
// It has no sign, exponent, separator, or white space, so a value that a
// source formats unexpectedly fails rather than being misread.
var plain = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]+))?$`)

// ParseScaled returns text multiplied by 10^scale, rounded half up to an
// integer when text has more than scale decimal places.
//
// Text must be one or more ASCII digits, optionally followed by "." and one
// or more digits; leading zeros are allowed. A sign, exponent, leading or
// trailing ".", digit separator, or surrounding white space is an error, as is
// a result larger than [math.MaxInt64]. A negative scale is an error. Errors
// quote text and wrap no sentinel value.
func ParseScaled(text string, scale int) (int64, error) {
	if scale < 0 {
		return 0, fmt.Errorf("parse %q: scale %d is negative", text, scale)
	}
	match := plain.FindStringSubmatch(text)
	if match == nil {
		return 0, fmt.Errorf("%q is not a non-negative decimal number", text)
	}
	whole, fraction := match[1], match[2]
	// Half up needs only the first dropped digit: the digits after it cannot
	// carry the value across the halfway point.
	roundUp := false
	if len(fraction) > scale {
		roundUp = fraction[scale] >= '5'
		fraction = fraction[:scale]
	} else {
		fraction += strings.Repeat("0", scale-len(fraction))
	}
	value, err := strconv.ParseInt(whole+fraction, 10, 64)
	if errors.Is(err, strconv.ErrRange) || (roundUp && value == math.MaxInt64) {
		return 0, fmt.Errorf("%q is too large", text)
	}
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", text, err)
	}
	if roundUp {
		value++
	}
	return value, nil
}

// FormatScaled returns value ÷ 10^scale as plain decimal text with exactly
// scale decimal places, keeping trailing zeros and at least one digit before
// the point, and with no point when scale is 0. A negative value is written
// as "-" followed by its magnitude, so FormatScaled(-5, 2) is "-0.05"; it
// is correct for every int64, including [math.MinInt64]. For a non-negative
// value, [ParseScaled] of the result at the same scale returns value;
// ParseScaled refuses the sign of a negative one.
//
// FormatScaled panics if scale is negative. A scale is a fixed property of
// the quantity being formatted, so a negative one is a programming error
// rather than bad input.
func FormatScaled(value int64, scale int) string {
	if scale < 0 {
		panic(fmt.Sprintf("decimal.FormatScaled: scale %d is negative", scale))
	}
	// Cutting the sign from the text, rather than negating value, also works
	// for math.MinInt64, whose magnitude does not fit in an int64.
	text := strconv.FormatInt(value, 10)
	sign := ""
	if magnitude, negative := strings.CutPrefix(text, "-"); negative {
		sign, text = "-", magnitude
	}
	if scale == 0 {
		return sign + text
	}
	if len(text) <= scale {
		text = strings.Repeat("0", scale-len(text)+1) + text
	}
	return sign + text[:len(text)-scale] + "." + text[len(text)-scale:]
}

// exact is ParseExact's syntax: an optional minus sign, then digits with an
// optional fraction.
var exact = regexp.MustCompile(`^(-?)([0-9]+)(?:\.([0-9]+))?$`)

// ParseExact returns text multiplied by 10^scale, and never rounds. Text is
// an optional "-", one or more ASCII digits, and an optional "." with one or
// more digits. Digits beyond scale decimal places must all be 0, so 1.5000
// reads at scale 3 but 1.2345 does not. An exponent, "+", white space, NaN,
// Infinity, a negative scale, and a result beyond int64 are errors. Errors
// quote text.
func ParseExact(text string, scale int) (int64, error) {
	if scale < 0 {
		return 0, fmt.Errorf("parse %q: scale %d is negative", text, scale)
	}
	match := exact.FindStringSubmatch(text)
	if match == nil {
		return 0, fmt.Errorf("%q is not a plain decimal number", text)
	}
	sign, whole, fraction := match[1], match[2], match[3]
	if len(fraction) > scale {
		if strings.Trim(fraction[scale:], "0") != "" {
			return 0, fmt.Errorf("%q has more than %d decimal places", text, scale)
		}
		fraction = fraction[:scale]
	}
	fraction += strings.Repeat("0", scale-len(fraction))
	value, err := strconv.ParseInt(sign+whole+fraction, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 0, fmt.Errorf("%q is too large", text)
	}
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", text, err)
	}
	return value, nil
}

// FormatShortest is [FormatScaled] without trailing zeros in the fraction,
// and without the point when nothing follows it: at scale 3, 1500 is "1.5",
// 2000 is "2", and -250 is "-0.25". [ParseExact] of the result at the same
// scale returns value, for every int64. FormatShortest panics if scale is
// negative.
func FormatShortest(value int64, scale int) string {
	text := FormatScaled(value, scale)
	if !strings.Contains(text, ".") {
		return text
	}
	return strings.TrimSuffix(strings.TrimRight(text, "0"), ".")
}
