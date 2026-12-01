package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database"
)

// ErrReadOnly is returned, unwrapped, by the methods that replace or delete
// vehicles and work records, for a row an importer wrote: such rows change
// only through their importer until its cutover. Test for it with
// [errors.Is].
var ErrReadOnly = errors.New("imported record is read-only")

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
// a *check.Error for any such data exception, SQLSTATE class 22, so the
// write never sees it. A refusal aborts tx, so return it without running
// anything else there.
func checkDetails(ctx context.Context, tx pgx.Tx, details json.RawMessage) error {
	_, err := tx.Exec(ctx, `SELECT $1::jsonb`, string(details))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
		return &check.Error{Field: "details",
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

// checkDate requires text to be empty or a YYYY-MM-DD date from
// [check.EarliestYear] on.
func checkDate(field, text string) error {
	if text == "" {
		return nil
	}
	day, err := time.Parse(time.DateOnly, text)
	if err != nil || day.Year() < check.EarliestYear {
		return &check.Error{Field: field, Problem: fmt.Sprintf("must be a date as YYYY-MM-DD from %d on", check.EarliestYear)}
	}
	return nil
}
