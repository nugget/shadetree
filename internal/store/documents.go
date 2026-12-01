package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// Documents returns every document in ID order: the order their rows were
// inserted, which with one writer, such as the scanner, is the order the
// files were taken in. It returns an empty slice, not nil, when there are
// none.
func (s *Store) Documents(ctx context.Context) ([]document.Document, error) {
	rows, err := s.db.Query(ctx, `SELECT `+documentColumns+` FROM documents ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list documents: %w", database.Redact(err))
	}
	documents, err := pgx.CollectRows(rows, scanDocument)
	if err != nil {
		return nil, fmt.Errorf("list documents: %w", database.Redact(err))
	}
	return documents, nil
}

// CreateDocument checks f and file, as [document.Fields.Normalize] and
// [document.File.Check] describe, and records a document for a file, and its
// text file if any, that the caller has already committed to the file store.
// It records actor as the creator (0 records no user) and writes a
// "document_created" event. It returns the document as stored and true.
//
// When a document already holds file.SHA256, it changes nothing and returns
// that document and false, whatever f and the rest of file say: a file is
// taken in once, and the first arrival's record stands. Concurrent calls for
// one file create one document and one event between them, and the others
// return it. Invalid input returns a *[check.Error] and changes nothing.
func (s *Store) CreateDocument(ctx context.Context, actor int64, f document.Fields, file document.File) (
	document.Document, bool, error) {
	if err := f.Normalize(); err != nil {
		return document.Document{}, false, err
	}
	if err := file.Check(); err != nil {
		return document.Document{}, false, err
	}
	var stored document.Document
	created := false
	// READ COMMITTED whatever the server's default: a create that finds the
	// file held then reads a row that another transaction may have committed
	// while this one waited for it, which a statement at READ COMMITTED
	// sees. Under snapshot isolation the insert would fail instead.
	err := s.inTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// The digests bind as bytea through their own Value method and the
		// rest are scalars, so no record reaches pgx as an argument.
		rows, err := tx.Query(ctx, `INSERT INTO documents (paperless_id, file_sha256, content_type, byte_size,
				text_sha256, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6::bigint, 0), NULLIF($6::bigint, 0))
			ON CONFLICT (file_sha256) DO NOTHING
			RETURNING `+documentColumns, f.PaperlessID, file.SHA256, file.ContentType, file.ByteSize, file.TextSHA256,
			actor)
		if err != nil {
			return fmt.Errorf("create document: %w", database.Redact(err))
		}
		stored, err = pgx.CollectExactlyOneRow(rows, scanDocument)
		if errors.Is(err, pgx.ErrNoRows) {
			stored, err = readDocumentHolding(ctx, tx, file.SHA256)
			return err
		}
		if err != nil {
			return fmt.Errorf("create document: %w", database.Redact(err))
		}
		created = true
		return writeEvent(ctx, tx, actor, "documents", stored.ID, "document_created", nil, &stored)
	})
	if err != nil {
		return document.Document{}, false, err
	}
	return stored, created, nil
}

// readDocumentHolding returns the document whose file is d.
func readDocumentHolding(ctx context.Context, tx pgx.Tx, d files.Digest) (document.Document, error) {
	rows, err := tx.Query(ctx, `SELECT `+documentColumns+` FROM documents WHERE file_sha256 = $1`, d)
	if err != nil {
		return document.Document{}, fmt.Errorf("read the document holding a file: %w", database.Redact(err))
	}
	held, err := pgx.CollectExactlyOneRow(rows, scanDocument)
	if err != nil {
		return document.Document{}, fmt.Errorf("read the document holding a file: %w", database.Redact(err))
	}
	return held, nil
}

// documentColumns are the columns scanDocument reads, in its order.
const documentColumns = `id, paperless_id, file_sha256, content_type, byte_size, text_sha256, created_at, updated_at`

// scanDocument reads one document. Its digests scan through their own
// method, which refuses anything but 32 bytes, so a malformed hash is never
// read as a file's name.
func scanDocument(row pgx.CollectableRow) (document.Document, error) {
	var d document.Document
	err := row.Scan(&d.ID, &d.PaperlessID, &d.SHA256, &d.ContentType, &d.ByteSize, &d.TextSHA256, &d.CreatedAt,
		&d.UpdatedAt)
	return d, err
}
