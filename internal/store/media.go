package store

import (
	"context"
	"crypto/sha256"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/media"
)

// CreateMedia stores one original, even before it has any attachments.
// Retries with the same actor, key, metadata and bytes return its first ID.
// A fresh key preserves an independent submission of an identical file.
func CreateMedia(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, u media.Upload) (pgtype.UUID, error) {
	if err := u.Validate(); err != nil {
		return pgtype.UUID{}, ErrInvalidRecord
	}
	// JSON omits the original. Include a server-computed digest in the retry
	// comparison so two files with identical metadata remain distinguishable.
	input := struct {
		Metadata media.Metadata    `json:"metadata"`
		Digest   [sha256.Size]byte `json:"digest"`
	}{u.Metadata, sha256.Sum256(u.Content)}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/media", input, func(tx pgx.Tx, id pgtype.UUID) error {
		_, err := tx.Exec(ctx, `INSERT INTO public.media
			(id,content,content_type,original_filename,source,source_reference)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			id, u.Content, u.ContentType, u.OriginalFilename, u.Source, u.SourceReference)
		return historyError(err)
	})
}

// Original describes a stored file without fetching its content. SHA256
// is the lowercase hexadecimal digest of exactly ByteSize bytes.
type Original struct {
	media.Metadata
	ByteSize int    `json:"byte_size"`
	SHA256   string `json:"sha256"`
}

// Media returns a visible original's description and version for
// [ReplaceMetadata]. Use [Content] for a separate download.
func Media(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (Original, string, error) {
	return original(ctx, db, id, false)
}

func original(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (Original, string, error) {
	query := `SELECT content_type,original_filename,source,source_reference,byte_size,encode(sha256,'hex')
         FROM public.media WHERE id=$1 AND deleted IS NULL`
	if lock {
		query += " FOR NO KEY UPDATE"
	}
	var m Original
	err := db.QueryRow(ctx, query, id).Scan(&m.ContentType, &m.OriginalFilename, &m.Source, &m.SourceReference, &m.ByteSize, &m.SHA256)
	if err != nil {
		return Original{}, "", historyError(err)
	}
	version, err := recordVersion(id, m)
	return m, version, err
}

// Content returns the original bytes of a visible upload. A zero-length
// file is valid. A missing or withdrawn upload returns [ErrRecordNotFound].
func Content(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) ([]byte, error) {
	var data []byte
	err := db.QueryRow(ctx, `SELECT content FROM public.media WHERE id=$1 AND deleted IS NULL`, id).Scan(&data)
	return data, historyError(err)
}

// ReplaceMetadata corrects an original's description at the version from
// [Media]. The original bytes and all attachments stay in place.
func ReplaceMetadata(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, m media.Metadata) error {
	if m.Validate() != nil {
		return ErrInvalidRecord
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := original(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		_, err = tx.Exec(ctx, `UPDATE public.media SET content_type=$2,original_filename=$3,source=$4,source_reference=$5 WHERE id=$1`,
			id, m.ContentType, m.OriginalFilename, m.Source, m.SourceReference)
		return historyError(err)
	})
}
