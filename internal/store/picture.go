package store

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/site"
)

func pictureURL(id pgtype.UUID, present bool) string {
	if !present {
		return ""
	}
	return "/api/v1/users/" + id.String() + "/picture"
}

// MyPictureURL returns the signed-in account's picture path or an empty
// string when unset. Check availability without loading the PNG.
func MyPictureURL(ctx context.Context, db *pgxpool.Pool, actor pgtype.UUID) (string, error) {
	var present bool
	err := db.QueryRow(ctx, "SELECT profile_picture IS NOT NULL FROM public.users WHERE id=$1 AND disabled IS NULL", actor).Scan(&present)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnauthorized
	}
	return pictureURL(actor, present), recordError(err)
}

// ProfilePicture returns an enabled user's PNG and unquoted version to a
// signed-in client. An unset picture returns nil bytes and a valid version
// for the first upload. Missing or disabled accounts return [ErrRecordNotFound].
func ProfilePicture(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) ([]byte, string, error) {
	return readPicture(ctx, db, id, false)
}

func readPicture(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) ([]byte, string, error) {
	query := "SELECT profile_picture FROM public.users WHERE id=$1 AND disabled IS NULL"
	if lock {
		query += " FOR NO KEY UPDATE"
	}
	var data []byte
	if err := db.QueryRow(ctx, query, id).Scan(&data); err != nil {
		return nil, "", recordError(err)
	}
	// Bind even an empty slot to the account without encoding the PNG as JSON.
	version, err := recordVersion(id, sha256.Sum256(data))
	return data, version, err
}

// UpdateProfilePicture replaces an enabled account's picture with a sanitized
// square PNG or clears it when data is nil. Only an administrator may edit
// another account. Pass the target's unquoted [ProfilePicture] version.
// A stale version returns [ErrStaleRecord].
func UpdateProfilePicture(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, data []byte) error {
	if data != nil {
		cleaned, err := site.PrepareProfilePicture(data)
		if err != nil {
			return err
		}
		data = cleaned
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		self := actor == id
		if !self {
			if err := lockAdmin(ctx, tx, actor, id); err != nil {
				return err
			}
		}
		_, current, err := readPicture(ctx, tx, id, self)
		if self && errors.Is(err, ErrRecordNotFound) {
			return ErrUnauthorized
		}
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		_, err = tx.Exec(ctx, "UPDATE public.users SET profile_picture=$1 WHERE id=$2", data, id)
		return recordError(err)
	})
}
