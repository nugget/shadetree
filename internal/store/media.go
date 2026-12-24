package store

import (
	"context"
	"crypto/sha256"
	"time"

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
		return pgtype.UUID{}, err
	}
	// JSON omits the original. Include a server-computed digest in the retry
	// comparison so two files with identical metadata remain distinguishable.
	input := struct {
		Metadata media.Metadata    `json:"metadata"`
		Digest   [sha256.Size]byte `json:"digest"`
	}{u.Metadata, sha256.Sum256(u.Content)}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/media", input, func(tx pgx.Tx, id pgtype.UUID) error {
		args := append(metadataArgs(id, u.Metadata), u.Content)
		_, err := tx.Exec(ctx, metadataInsert, args...)
		return recordError(err)
	})
}

// Original describes a stored file without fetching its content. SHA256
// is the lowercase hexadecimal digest of exactly ByteSize bytes.
type Original struct {
	media.Metadata
	ByteSize int    `json:"byte_size"`
	SHA256   string `json:"sha256"`
}

// MediaInfo combines the original metadata with the first five bytes for
// signature detection and the sole vehicle in whose history it appears.
// VehicleID is invalid for zero or multiple vehicles.
type MediaInfo struct {
	Original
	Prefix    []byte      `json:"-"`
	VehicleID pgtype.UUID `json:"-"`
}

// Media returns a visible file and the version used by [ReplaceMetadata].
// Link changes do not invalidate metadata edits. Use [Content] to download.
func Media(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (MediaInfo, string, error) {
	const query = "SELECT " + originalColumns + `,substring(m.content FROM 1 FOR 5),(` +
		singleMediaVehicle + `) FROM public.media m WHERE m.id=$1 AND m.deleted IS NULL`
	var info MediaInfo
	dest := append(originalDest(&info.Original), &info.Prefix, &info.VehicleID)
	if err := db.QueryRow(ctx, query, id).Scan(dest...); err != nil {
		return MediaInfo{}, "", recordError(err)
	}
	version, err := recordVersion(id, info.Original)
	return info, version, err
}

const originalColumns = metadataColumns + ",m.byte_size,encode(m.sha256,'hex')"

func originalDest(m *Original) []any {
	return append(metadataDest(&m.Metadata), &m.ByteSize, &m.SHA256)
}

func original(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (Original, string, error) {
	query := "SELECT " + originalColumns + " FROM public.media m WHERE m.id=$1 AND m.deleted IS NULL"
	if lock {
		query += " FOR NO KEY UPDATE"
	}
	var m Original
	err := db.QueryRow(ctx, query, id).Scan(originalDest(&m)...)
	if err != nil {
		return Original{}, "", recordError(err)
	}
	version, err := recordVersion(id, m)
	return m, version, err
}

// MediaDigest returns the lowercase SHA-256 digest of an active upload
// without reading file bytes or metadata. Missing and withdrawn uploads
// both return [ErrRecordNotFound].
func MediaDigest(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (string, error) {
	var digest string
	err := db.QueryRow(ctx, `SELECT encode(sha256,'hex') FROM public.media WHERE id=$1 AND deleted IS NULL`, id).Scan(&digest)
	return digest, recordError(err)
}

// Content returns the original bytes of a visible upload. A zero-length
// file is valid. A missing or withdrawn upload returns [ErrRecordNotFound].
func Content(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) ([]byte, error) {
	var data []byte
	err := db.QueryRow(ctx, `SELECT content FROM public.media WHERE id=$1 AND deleted IS NULL`, id).Scan(&data)
	return data, recordError(err)
}

// ReplaceMetadata corrects an original's description at the version from
// [Media]. The original bytes and all attachments stay in place.
func ReplaceMetadata(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, m media.Metadata) error {
	if err := m.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := original(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		_, err = tx.Exec(ctx, metadataUpdate, metadataArgs(id, m)...)
		return recordError(err)
	})
}

// MediaEntry identifies one upload, including an original without links.
// Added is its upload time, independent of the dates on supported records.
type MediaEntry struct {
	ID       pgtype.UUID `json:"id"`
	Added    time.Time   `json:"added"`
	Original Original    `json:"original"`
}

// ListMedia returns up to [HistoryPageSize] active uploads, newest first,
// without fetching bytes. Supply a nonnegative offset. A nil next offset
// indicates the last page.
func ListMedia(ctx context.Context, db *pgxpool.Pool, offset int) ([]MediaEntry, *int, error) {
	const query = "SELECT m.id,m.added," + originalColumns + ` FROM public.media m
		WHERE m.deleted IS NULL ORDER BY m.added DESC,m.id DESC LIMIT $1 OFFSET $2`
	rows, err := db.Query(ctx, query, HistoryPageSize+1, offset)
	if err != nil {
		return nil, nil, recordError(err)
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (MediaEntry, error) {
		var entry MediaEntry
		dest := append([]any{&entry.ID, &entry.Added}, originalDest(&entry.Original)...)
		err := row.Scan(dest...)
		return entry, err
	})
	if err != nil {
		return nil, nil, recordError(err)
	}
	return page(entries, offset)
}
