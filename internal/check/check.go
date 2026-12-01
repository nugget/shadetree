// Package check holds the input rules that every kind of garage record
// shares, and [Error], which names the field that broke one. A rule for one
// kind of record lives with that record's package, and a rule that needs the
// database lives in package store, so this package stays small and imports
// nothing of Shadetree's.
//
// Every message describes the rule, never the value, so an Error is safe to
// return to a client and to log even when the value is a VIN or a plate.
package check

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Error reports input that breaks a rule. The functions here return it as
// an error holding a *Error, which [errors.As] finds; they never return a
// typed nil.
type Error struct {
	// Field names the input in the API's JSON terms, such as "occurred_on"
	// or "lines[2].kind". It is empty when a value reports its own problem
	// and the caller knows where the value sits.
	Field string
	// Problem says what is wrong without repeating the value.
	Problem string
}

// Error returns the field and the problem, as "odometer: must be from 0 to
// 2147483647", or the problem alone when Field is empty.
func (e *Error) Error() string {
	if e.Field == "" {
		return e.Problem
	}
	return e.Field + ": " + e.Problem
}

// Limits every record shares. Text limits count characters, not bytes,
// because a person types characters.
const (
	MaxShortText = 500
	MaxNotes     = 20000
	// EarliestYear refuses dates such as 0204-03-01, a likely typo, while
	// allowing paperwork for historic vehicles.
	EarliestYear = 1900
	// MaxReading is the largest odometer reading, the limit of the
	// PostgreSQL integer columns that hold them.
	MaxReading = math.MaxInt32
	// MaxDepth is how many levels an [Object] may nest, itself the first.
	// Responses and change events wrap an object a few levels deeper, and
	// the JSON encoder refuses 10,000 levels, so a deeper object could be
	// stored and then break every list that holds it.
	MaxDepth = 64
	// MaxExponent bounds a number's exponent, of either sign, in an
	// [Object]. PostgreSQL keeps 1e100000 compactly but writes it out digit
	// by digit, so a larger exponent would let a small request become an
	// enormous response.
	MaxExponent = 30
)

// ShortText trims *text and requires what is left to be at most
// [MaxShortText] characters of valid UTF-8 with no control characters, since
// a line break in a name or a VIN is always a mistake.
func ShortText(field string, text *string) error {
	*text = strings.TrimSpace(*text)
	if !utf8.ValidString(*text) || utf8.RuneCountInString(*text) > MaxShortText {
		return &Error{Field: field, Problem: fmt.Sprintf("must be at most %d characters of valid text", MaxShortText)}
	}
	if strings.ContainsFunc(*text, unicode.IsControl) {
		return &Error{Field: field, Problem: "must not contain control characters"}
	}
	return nil
}

// Notes requires text to be at most [MaxNotes] characters of valid UTF-8
// whose only control characters are line breaks and tabs, which notes need.
func Notes(field, text string) error {
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > MaxNotes {
		return &Error{Field: field, Problem: fmt.Sprintf("must be at most %d characters of valid text", MaxNotes)}
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
		return &Error{Field: field, Problem: "must not contain control characters other than line breaks and tabs"}
	}
	return nil
}

// Object trims *raw and requires a JSON object, setting empty input or JSON
// null to {} so a record without details still holds an object. The object
// must also be valid by RFC 7493: valid UTF-8 and no repeated keys, since a
// repeated key is ambiguous and PostgreSQL would silently keep only one
// value. It may nest at most [MaxDepth] levels, and its numbers' exponents
// must be within [MaxExponent]. PostgreSQL may still refuse an object Go
// accepts; the store checks that.
func Object(field string, raw *json.RawMessage) error {
	trimmed := jsontext.Value(strings.TrimSpace(string(*raw)))
	if len(trimmed) == 0 || string(trimmed) == "null" {
		*raw = json.RawMessage("{}")
		return nil
	}
	if !trimmed.IsValid() || trimmed.Kind() != '{' {
		return &Error{Field: field, Problem: "must be a JSON object"}
	}
	if err := bounded(field, trimmed); err != nil {
		return err
	}
	*raw = json.RawMessage(trimmed)
	return nil
}

// bounded walks value, which must be valid JSON, and requires the nesting
// and exponents that [Object] documents.
func bounded(field string, value jsontext.Value) error {
	dec := jsontext.NewDecoder(strings.NewReader(string(value)))
	for {
		token, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return &Error{Field: field, Problem: "must be a JSON object"}
		}
		if dec.StackDepth() > MaxDepth {
			return &Error{Field: field, Problem: fmt.Sprintf("must not nest deeper than %d levels", MaxDepth)}
		}
		if token.Kind() == '0' && !exponentWithin(token.String()) {
			return &Error{Field: field,
				Problem: fmt.Sprintf("must not hold a number with an exponent beyond %d either way", MaxExponent)}
		}
	}
}

// exponentWithin reports whether a JSON number's exponent, if it has one, is
// within MaxExponent of zero. An exponent too long for an int is not.
func exponentWithin(number string) bool {
	i := strings.IndexAny(number, "eE")
	if i < 0 {
		return true
	}
	exponent, err := strconv.Atoi(number[i+1:])
	return err == nil && exponent >= -MaxExponent && exponent <= MaxExponent
}

// Odometer requires a reading from 0 to [MaxReading].
func Odometer(field string, reading int64) error {
	if reading < 0 || reading > MaxReading {
		return &Error{Field: field, Problem: fmt.Sprintf("must be from 0 to %d", MaxReading)}
	}
	return nil
}

// DateYear requires a date's year to be [EarliestYear] or later, since an
// earlier one is almost always a typo, such as 0204 for 2024. The type
// itself accepts any year from 1, so an older stored date still reads.
func DateYear(field string, year int) error {
	if year < EarliestYear {
		return &Error{Field: field, Problem: fmt.Sprintf("must be a date as YYYY-MM-DD from %d on", EarliestYear)}
	}
	return nil
}
