package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
)

// ErrReadOnly is returned, unwrapped, by the methods that replace or delete
// vehicles and work records, for a row an importer wrote: such rows change
// only through their importer until its cutover. Test for it with
// [errors.Is].
var ErrReadOnly = errors.New("imported record is read-only")

// ValidationError reports input to a write method that breaks a rule. Write
// methods return it as a *ValidationError, which [errors.As] finds.
type ValidationError struct {
	// Field names the input field in the API's JSON terms, such as
	// "occurred_on" or "lines[2].kind".
	Field string
	// Problem says what is wrong without repeating the value, so the error
	// is safe to return to a client and to log.
	Problem string
}

// Error returns the field and the problem, as "odometer: must not be negative".
func (e *ValidationError) Error() string { return e.Field + ": " + e.Problem }

// Limits every write shares. Text limits count characters, not bytes.
const (
	maxShortText = 500
	maxNotes     = 20000
	// earliestYear rejects dates such as 0204-03-01, a likely typo, while
	// allowing paperwork for historic vehicles.
	earliestYear = 1900
)

// snapshot is for reads that span statements, such as a record and then its
// lines. At READ COMMITTED, PostgreSQL's default, each statement sees what
// has committed when it starts, so a write committing between the two would
// pair one version's fields with another's lines. At REPEATABLE READ every
// statement sees the snapshot the first one took.
var snapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// inTx runs fn in a transaction with opts, as [pgx.BeginTxFunc] does. Only
// beginning the transaction can open a connection, so redacting its error
// here covers every connection failure the methods using it can see. fn's
// own errors carry their context and pass through unchanged.
func (s *Store) inTx(ctx context.Context, opts pgx.TxOptions, fn func(pgx.Tx) error) error {
	return database.Redact(pgx.BeginTxFunc(ctx, s.db, opts, fn))
}

// querier runs a query; *pgxpool.Pool and pgx.Tx satisfy it.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// checkDetails has PostgreSQL parse details as jsonb, which refuses some JSON
// that Go accepts: a NUL character (\u0000), an unpaired surrogate, invalid
// UTF-8, or a number beyond the range of PostgreSQL's numeric type. It returns
// a *ValidationError for any such data exception, SQLSTATE class 22, so the
// write never sees it. A refusal aborts tx, so return it without running
// anything else there.
func checkDetails(ctx context.Context, tx pgx.Tx, details json.RawMessage) error {
	_, err := tx.Exec(ctx, `SELECT $1::jsonb`, string(details))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
		return &ValidationError{Field: "details",
			Problem: "must not contain NUL characters, unpaired surrogates, invalid UTF-8, or numbers beyond PostgreSQL's numeric range"}
	}
	if err != nil {
		return fmt.Errorf("check details: %w", database.Redact(err))
	}
	return nil
}

// writeEvent records action by actor on row id of table entity, with the row
// before and after it. A nil side is left out, so pass nil itself, never a
// typed nil pointer.
func writeEvent(ctx context.Context, tx pgx.Tx, actor int64, entity string, id int64, action string, before, after any) error {
	data := map[string]any{}
	if before != nil {
		data["before"] = before
	}
	if after != nil {
		data["after"] = after
	}
	if _, err := tx.Exec(ctx, `INSERT INTO events (user_id, entity_type, entity_id, action, data)
		VALUES (NULLIF($1::bigint, 0), $2, $3, $4, $5)`, actor, entity, id, action, data); err != nil {
		return fmt.Errorf("record %s event: %w", action, database.Redact(err))
	}
	return nil
}

// checkDate requires text to be empty or a YYYY-MM-DD date from earliestYear
// on.
func checkDate(field, text string) error {
	if text == "" {
		return nil
	}
	day, err := time.Parse(time.DateOnly, text)
	if err != nil || day.Year() < earliestYear {
		return &ValidationError{Field: field, Problem: fmt.Sprintf("must be a date as YYYY-MM-DD from %d on", earliestYear)}
	}
	return nil
}

// checkShortText trims *text and requires it to be at most maxShortText
// characters of valid text without control characters.
func checkShortText(field string, text *string) error {
	*text = strings.TrimSpace(*text)
	if !utf8.ValidString(*text) || utf8.RuneCountInString(*text) > maxShortText {
		return &ValidationError{Field: field, Problem: fmt.Sprintf("must be at most %d characters of valid text", maxShortText)}
	}
	if strings.ContainsFunc(*text, unicode.IsControl) {
		return &ValidationError{Field: field, Problem: "must not contain control characters"}
	}
	return nil
}

// checkNotes requires notes to be at most maxNotes characters of valid text
// whose only control characters are line breaks and tabs.
func checkNotes(notes string) error {
	if !utf8.ValidString(notes) || utf8.RuneCountInString(notes) > maxNotes {
		return &ValidationError{Field: "notes", Problem: fmt.Sprintf("must be at most %d characters of valid text", maxNotes)}
	}
	if strings.ContainsFunc(notes, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
		return &ValidationError{Field: "notes", Problem: "must not contain control characters other than line breaks and tabs"}
	}
	return nil
}

// normalizeDetails sets empty details to {} and requires anything else to be
// a JSON object.
func normalizeDetails(details *json.RawMessage) error {
	trimmed := strings.TrimSpace(string(*details))
	if trimmed == "" {
		*details = json.RawMessage("{}")
		return nil
	}
	if !json.Valid([]byte(trimmed)) || trimmed[0] != '{' {
		return &ValidationError{Field: "details", Problem: "must be a JSON object"}
	}
	*details = json.RawMessage(trimmed)
	return nil
}
