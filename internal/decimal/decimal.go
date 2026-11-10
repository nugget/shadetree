// Package decimal converts the plain decimal text that import sources use
// for odometers, volumes, and prices to and from scaled integers, without
// floating point.
package decimal

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var plain = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]+))?$`)

// ParseScaled returns the non-negative decimal text multiplied by 10^scale
// and rounded half up to an integer.
func ParseScaled(text string, scale int) (int64, error) {
	match := plain.FindStringSubmatch(text)
	if match == nil {
		return 0, fmt.Errorf("%q is not a non-negative decimal number", text)
	}
	whole, fraction := match[1], match[2]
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

// FormatScaled formats a non-negative value ÷ 10^scale with scale decimal
// places, the inverse of ParseScaled.
func FormatScaled(value int64, scale int) string {
	text := strconv.FormatInt(value, 10)
	if scale == 0 {
		return text
	}
	if len(text) <= scale {
		text = strings.Repeat("0", scale-len(text)+1) + text
	}
	return text[:len(text)-scale] + "." + text[len(text)-scale:]
}
