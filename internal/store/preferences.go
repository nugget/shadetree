package store

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database"
)

// Preferences returns the authenticated account's effective choices and
// their version. Pass only the actor ID returned by [Authenticate].
func Preferences(ctx context.Context, db *pgxpool.Pool, actor pgtype.UUID) (account.Preferences, string, error) {
	return preferences(ctx, db, actor, false)
}

func preferences(ctx context.Context, db rowReader, actor pgtype.UUID, lock bool) (account.Preferences, string, error) {
	query := "SELECT preferences FROM public.users WHERE id=$1 AND disabled IS NULL"
	if lock {
		// Serialize preference edits while allowing archive writes to
		// reference this account for attribution and retry receipts.
		query += " FOR NO KEY UPDATE"
	}
	var data []byte
	err := db.QueryRow(ctx, query, actor).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return account.Preferences{}, "", ErrUnauthorized
	}
	if err != nil {
		return account.Preferences{}, "", fmt.Errorf("read preferences: %w", database.Redact(err))
	}
	// Unrelated settings stay private even when the database is ahead of
	// this client contract. Never return an arbitrary object from storage.
	var saved account.Patch
	if jsontext.Value(data).Kind() != '{' || json.Unmarshal(data, &saved) != nil || saved.Validate() != nil {
		return account.Preferences{}, "", errors.New("invalid stored preferences")
	}
	effective := saved.Effective()
	version, err := recordVersion(actor, effective)
	return effective, version, err
}

// UpdatePreferences applies a partial edit to the authenticated account.
// Pass the actor ID from [Authenticate] and the unquoted version returned by
// [Preferences]. A stale edit returns [ErrStaleRecord] without saving any fields.
func UpdatePreferences(ctx context.Context, db *pgxpool.Pool, actor pgtype.UUID, version string, patch account.Patch) error {
	if err := patch.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("encode preference changes: %w", err)
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := preferences(ctx, tx, actor, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		// Remove only supplied keys. Strip resets from the patch alone so
		// unrelated settings, including nested nulls, survive exactly.
		_, err = tx.Exec(ctx, `UPDATE public.users
			SET preferences = (preferences - ARRAY(SELECT jsonb_object_keys($2::jsonb))) || jsonb_strip_nulls($2::jsonb)
			WHERE id=$1 AND disabled IS NULL`, actor, data)
		if err != nil {
			return fmt.Errorf("update preferences: %w", database.Redact(err))
		}
		return nil
	})
}
