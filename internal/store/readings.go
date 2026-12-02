package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/reading"
)

// Readings returns the readings of stored file d, oldest first. It returns
// an empty slice, not nil, when there are none, as for a file never read or
// never stored.
func (s *Store) Readings(ctx context.Context, d files.Digest) ([]reading.Reading, error) {
	rows, err := s.db.Query(ctx, `SELECT `+readingColumns+` FROM readings WHERE file_sha256 = $1 ORDER BY id`, d)
	if err != nil {
		return nil, fmt.Errorf("list readings: %w", database.Redact(err))
	}
	readings, err := pgx.CollectRows(rows, scanReading)
	if err != nil {
		return nil, fmt.Errorf("list readings: %w", database.Redact(err))
	}
	return readings, nil
}

// CreateReading normalizes and checks f, as [reading.Fields.Normalize]
// describes, and records it as a reading of stored file d, with actor as
// the user who added it (0 records no user), and a "reading_created" event.
// It returns the reading as saved. The store never reads the file store, so
// the caller checks that d is stored. Invalid input returns a *[check.Error]
// and changes nothing.
func (s *Store) CreateReading(ctx context.Context, actor int64, d files.Digest, f reading.Fields) (
	reading.Reading, error) {
	if d.IsZero() {
		return reading.Reading{}, &check.Error{Field: "file_sha256", Problem: "must not be the zero digest"}
	}
	if err := f.Normalize(); err != nil {
		return reading.Reading{}, err
	}
	var created reading.Reading
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireStorableJSON(ctx, tx, "result", f.Result); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO readings (file_sha256, reader, prompt, result, created_by)
			VALUES ($1, $2, $3, $4::jsonb, NULLIF($5::bigint, 0))
			RETURNING `+readingColumns, d, f.Reader, f.Prompt, string(f.Result), actor)
		if err != nil {
			return fmt.Errorf("create reading: %w", database.Redact(err))
		}
		if created, err = pgx.CollectExactlyOneRow(rows, scanReading); err != nil {
			return fmt.Errorf("create reading: %w", database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "readings", created.ID, "reading_created", nil, &created)
	})
	if err != nil {
		return reading.Reading{}, err
	}
	return created, nil
}

// readingColumns are the columns scanReading reads, in its order.
const readingColumns = `id, file_sha256, reader, prompt, result, created_at`

// scanReading reads one reading. Its digest scans through its own method,
// which refuses anything but 32 bytes, so a malformed hash is never read as
// a file's name.
func scanReading(row pgx.CollectableRow) (reading.Reading, error) {
	var r reading.Reading
	err := row.Scan(&r.ID, &r.FileSHA256, &r.Reader, &r.Prompt, &r.Result, &r.CreatedAt)
	return r, err
}
