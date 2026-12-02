package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database"
)

// Attachments returns the attachments that have not been deleted, oldest
// first: every attachment when ownerType is empty, and otherwise those of
// record ownerID of that type, which is empty for a record that doesn't
// exist. It returns an empty slice, not nil, when there are none.
func (s *Store) Attachments(ctx context.Context, ownerType attachment.OwnerType, ownerID int64) (
	[]attachment.Attachment, error) {
	query := `SELECT ` + attachmentColumns + ` FROM attachments WHERE deleted_at IS NULL`
	var args []any
	if ownerType != "" {
		query += ` AND owner_type = $1 AND owner_id = $2`
		args = append(args, ownerType, ownerID)
	}
	rows, err := s.db.Query(ctx, query+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", database.Redact(err))
	}
	attachments, err := pgx.CollectRows(rows, scanAttachment)
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", database.Redact(err))
	}
	return attachments, nil
}

// Attachment returns attachment id. It returns [ErrNotFound] if no such
// attachment exists or it has been deleted, and a wrapped error if the
// query fails.
func (s *Store) Attachment(ctx context.Context, id int64) (attachment.Attachment, error) {
	a, err := readAttachment(ctx, s.db, id, false)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return attachment.Attachment{}, fmt.Errorf("read attachment %d: %w", id, err)
	}
	return a, err
}

// CreateAttachment checks f, as [attachment.Fields.Normalize] describes,
// and file, as [attachment.File.Check] does, and attaches the stored file
// that f names to the record it names, with actor as the user who did it
// (0 records no user), and records an "attachment_created" event. It
// returns the attachment as saved.
//
// The store never reads the file store, so the caller measures the stored
// file into file, which proves the file is there. Invalid input, including
// an owner that does not exist or has been deleted, returns a
// *[check.Error] and changes nothing.
func (s *Store) CreateAttachment(ctx context.Context, actor int64, f attachment.Fields, file attachment.File) (
	attachment.Attachment, error) {
	if err := checkAttachment(&f, file); err != nil {
		return attachment.Attachment{}, err
	}
	var created attachment.Attachment
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireOwner(ctx, tx, f.OwnerType, f.OwnerID); err != nil {
			return err
		}
		// The digest binds as bytea through its own Value method, and the
		// rest are scalars, so no record reaches pgx as an argument.
		rows, err := tx.Query(ctx, `INSERT INTO attachments (owner_type, owner_id, file_sha256, content_type,
				byte_size, title, notes, paperless_id, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9::bigint, 0), NULLIF($9::bigint, 0))
			RETURNING `+attachmentColumns, f.OwnerType, f.OwnerID, f.FileSHA256, file.ContentType, file.ByteSize,
			f.Title, f.Notes, f.PaperlessID, actor)
		if err != nil {
			return fmt.Errorf("create attachment: %w", database.Redact(err))
		}
		if created, err = pgx.CollectExactlyOneRow(rows, scanAttachment); err != nil {
			return fmt.Errorf("create attachment: %w", database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "attachments", created.ID, "attachment_created", nil, &created)
	})
	if err != nil {
		return attachment.Attachment{}, err
	}
	return created, nil
}

// ReplaceAttachment checks f and file as [Store.CreateAttachment] does,
// and makes them the whole of attachment id, which may move it to another
// record or another file, with actor as the user who changed it, and
// records an "attachment_updated" event holding the attachment before and
// after. It returns the attachment as saved. It returns [ErrNotFound] for
// an attachment that does not exist or has been deleted, and a
// *[check.Error] for invalid input; each changes nothing.
func (s *Store) ReplaceAttachment(ctx context.Context, actor, id int64, f attachment.Fields, file attachment.File) (
	attachment.Attachment, error) {
	if err := checkAttachment(&f, file); err != nil {
		return attachment.Attachment{}, err
	}
	var replaced attachment.Attachment
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := readAttachment(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if err := requireOwner(ctx, tx, f.OwnerType, f.OwnerID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE attachments SET owner_type = $2, owner_id = $3, file_sha256 = $4,
				content_type = $5, byte_size = $6, title = $7, notes = $8, paperless_id = $9,
				updated_by = NULLIF($10::bigint, 0), updated_at = now()
			WHERE id = $1 RETURNING `+attachmentColumns, id, f.OwnerType, f.OwnerID, f.FileSHA256, file.ContentType,
			file.ByteSize, f.Title, f.Notes, f.PaperlessID, actor)
		if err != nil {
			return fmt.Errorf("update attachment %d: %w", id, database.Redact(err))
		}
		if replaced, err = pgx.CollectExactlyOneRow(rows, scanAttachment); err != nil {
			return fmt.Errorf("update attachment %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "attachments", id, "attachment_updated", &before, &replaced)
	})
	if err != nil {
		return attachment.Attachment{}, err
	}
	return replaced, nil
}

// DeleteAttachment marks attachment id deleted, with actor as the user who
// deleted it, and records an "attachment_deleted" event holding the
// attachment as it was. The file stays in the file store, since files are
// never deleted, and other attachments of it are untouched. It returns
// [ErrNotFound] for an attachment that does not exist or is already
// deleted, and then changes nothing.
func (s *Store) DeleteAttachment(ctx context.Context, actor, id int64) error {
	return s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := readAttachment(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE attachments SET deleted_at = now(), updated_at = now(),
				updated_by = NULLIF($2::bigint, 0) WHERE id = $1`, id, actor); err != nil {
			return fmt.Errorf("delete attachment %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "attachments", id, "attachment_deleted", &before, nil)
	})
}

// checkAttachment normalizes f and checks file, for a create or a replace.
func checkAttachment(f *attachment.Fields, file attachment.File) error {
	if err := f.Normalize(); err != nil {
		return err
	}
	return file.Check()
}

// ownerChecks holds, for each kind of owner, the query that says whether a
// record of that kind exists and has not been deleted, and what to call
// one. Each query names its table outright, so no part of it comes from a
// request.
var ownerChecks = map[attachment.OwnerType]struct{ query, noun string }{
	attachment.OwnerVehicle: {
		`SELECT EXISTS (SELECT 1 FROM vehicles WHERE id = $1 AND deleted_at IS NULL)`, "vehicle"},
	attachment.OwnerWorkRecord: {
		`SELECT EXISTS (SELECT 1 FROM work_records WHERE id = $1 AND deleted_at IS NULL)`, "work record"},
	attachment.OwnerRegistration: {
		`SELECT EXISTS (SELECT 1 FROM registrations WHERE id = $1 AND deleted_at IS NULL)`, "registration"},
}

// requireOwner returns a *check.Error unless record id of kind owner exists
// and has not been deleted.
func requireOwner(ctx context.Context, tx pgx.Tx, owner attachment.OwnerType, id int64) error {
	c, ok := ownerChecks[owner]
	if !ok {
		// Normalize admits only the owner types this map holds, so a
		// missing entry is a mistake here, never the client's.
		return fmt.Errorf("check an owner: no query for owner type %q", owner)
	}
	var exists bool
	if err := tx.QueryRow(ctx, c.query, id).Scan(&exists); err != nil {
		return fmt.Errorf("check %s %d: %w", c.noun, id, database.Redact(err))
	}
	if !exists {
		return &check.Error{Field: "owner_id", Problem: "no such " + c.noun}
	}
	return nil
}

// readAttachment returns attachment id, or [ErrNotFound] when it does not
// exist or has been deleted. With lock, it also locks the row for the rest
// of q's transaction. Its errors are redacted and carry no context of their
// own.
func readAttachment(ctx context.Context, q querier, id int64, lock bool) (attachment.Attachment, error) {
	query := `SELECT ` + attachmentColumns + ` FROM attachments WHERE id = $1 AND deleted_at IS NULL`
	if lock {
		query += ` FOR UPDATE`
	}
	rows, err := q.Query(ctx, query, id)
	if err != nil {
		return attachment.Attachment{}, database.Redact(err)
	}
	a, err := pgx.CollectExactlyOneRow(rows, scanAttachment)
	if errors.Is(err, pgx.ErrNoRows) {
		return attachment.Attachment{}, ErrNotFound
	}
	if err != nil {
		return attachment.Attachment{}, database.Redact(err)
	}
	return a, nil
}

// attachmentColumns are the columns scanAttachment reads, in its order.
const attachmentColumns = `id, owner_type, owner_id, file_sha256, title, notes, paperless_id, content_type,
	byte_size, created_at, updated_at`

// scanAttachment reads one attachment. Its digest scans through its own
// method, which refuses anything but 32 bytes, so a malformed hash is never
// read as a file's name.
func scanAttachment(row pgx.CollectableRow) (attachment.Attachment, error) {
	var a attachment.Attachment
	err := row.Scan(&a.ID, &a.OwnerType, &a.OwnerID, &a.FileSHA256, &a.Title, &a.Notes, &a.PaperlessID,
		&a.ContentType, &a.ByteSize, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}
