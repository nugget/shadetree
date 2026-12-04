package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/site"
)

// settingsID is the id of the one row that holds the settings.
const settingsID = 1

// Settings returns the site's settings: their zero value, in which every
// setting has its default, until an administrator first saves them.
func (s *Store) Settings(ctx context.Context) (site.Settings, error) {
	settings, _, err := readSettings(ctx, s.db)
	if err != nil {
		return site.Settings{}, fmt.Errorf("read settings: %w", err)
	}
	return settings, nil
}

// SaveSettings hands change the site's settings as stored, then
// normalizes and checks what change leaves, as [site.Fields.Normalize]
// describes, and saves it, with actor as the user who changed them (0
// records no user). It records a "settings_updated" event holding the
// settings before and after; the first save has no before. Saves take
// their turns, each reading what the last one saved, so a setting that
// change leaves alone keeps its stored value even when another save changed
// it after the caller last read the settings. It returns the settings as
// saved. When what change leaves is invalid, it returns a *[check.Error]
// and changes nothing. A logo must be committed to the file store before
// change names it.
func (s *Store) SaveSettings(ctx context.Context, actor int64, change func(*site.Fields)) (site.Settings, error) {
	var saved site.Settings
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// The first save has no row to lock, so a save locks the table: two
		// first saves would otherwise both find no row, and the later one
		// would record no before. EXCLUSIVE mode still lets pages read.
		if _, err := tx.Exec(ctx, `LOCK TABLE settings IN EXCLUSIVE MODE`); err != nil {
			return fmt.Errorf("save settings: %w", database.Redact(err))
		}
		before, found, err := readSettings(ctx, tx)
		if err != nil {
			return fmt.Errorf("save settings: %w", err)
		}
		f := before.Fields
		change(&f)
		if err := f.Normalize(); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO settings (id, site_name, logo_sha256, updated_by)
			VALUES ($1, $2, $3, NULLIF($4::bigint, 0))
			ON CONFLICT (id) DO UPDATE SET site_name = excluded.site_name, logo_sha256 = excluded.logo_sha256,
				updated_by = excluded.updated_by, updated_at = now()
			RETURNING `+settingsColumns, settingsID, f.SiteName, f.LogoSHA256, actor)
		if err != nil {
			return fmt.Errorf("save settings: %w", database.Redact(err))
		}
		if saved, err = pgx.CollectExactlyOneRow(rows, scanSettings); err != nil {
			return fmt.Errorf("save settings: %w", database.Redact(err))
		}
		var prior *site.Settings
		if found {
			prior = &before
		}
		return writeEvent(ctx, tx, actor, "settings", settingsID, "settings_updated", prior, &saved)
	})
	if err != nil {
		return site.Settings{}, err
	}
	return saved, nil
}

// settingsColumns are the columns scanSettings reads, in its order.
const settingsColumns = `site_name, logo_sha256, updated_at`

func scanSettings(row pgx.CollectableRow) (site.Settings, error) {
	var s site.Settings
	err := row.Scan(&s.SiteName, &s.LogoSHA256, &s.UpdatedAt)
	return s, err
}

// readSettings reads the settings through q, and reports whether their row
// exists.
func readSettings(ctx context.Context, q querier) (site.Settings, bool, error) {
	rows, err := q.Query(ctx, `SELECT `+settingsColumns+` FROM settings WHERE id = $1`, settingsID)
	if err != nil {
		return site.Settings{}, false, database.Redact(err)
	}
	settings, err := pgx.CollectExactlyOneRow(rows, scanSettings)
	if errors.Is(err, pgx.ErrNoRows) {
		return site.Settings{}, false, nil
	}
	if err != nil {
		return site.Settings{}, false, database.Redact(err)
	}
	return settings, true, nil
}
