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
	"fmt"
	"math"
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

// Object trims *raw and requires a JSON object, setting empty input to {} so
// a record without details still holds an object. PostgreSQL may still
// refuse an object Go accepts; the store checks that.
func Object(field string, raw *json.RawMessage) error {
	trimmed := strings.TrimSpace(string(*raw))
	if trimmed == "" {
		*raw = json.RawMessage("{}")
		return nil
	}
	if !json.Valid([]byte(trimmed)) || trimmed[0] != '{' {
		return &Error{Field: field, Problem: "must be a JSON object"}
	}
	*raw = json.RawMessage(trimmed)
	return nil
}

// Odometer requires a reading from 0 to [MaxReading].
func Odometer(field string, reading int64) error {
	if reading < 0 || reading > MaxReading {
		return &Error{Field: field, Problem: fmt.Sprintf("must be from 0 to %d", MaxReading)}
	}
	return nil
}
