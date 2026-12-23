package store

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/site"
)

// SiteIdentity returns the effective public name and color without reading
// contact details, operating defaults or image bytes.
func SiteIdentity(ctx context.Context, db *pgxpool.Pool) (site.Identity, error) {
	var s site.Settings
	err := db.QueryRow(ctx, "SELECT name,short_name,accent_color FROM public.site_settings").Scan(&s.Name, &s.ShortName, &s.AccentColor)
	if err != nil {
		return site.Identity{}, fmt.Errorf("read site identity: %w", database.Redact(err))
	}
	return s.Public(), nil
}

// SiteSettings returns the saved settings and unquoted version for a
// signed-in account. Public artwork has independent versions.
func SiteSettings(ctx context.Context, db *pgxpool.Pool) (site.Settings, string, error) {
	_, v, version, err := readSite(ctx, db, false)
	return v, version, err
}

func readSite(ctx context.Context, db rowReader, lock bool) (pgtype.UUID, site.Settings, string, error) {
	query := "SELECT s.id, " + siteSettingsColumns + " FROM public.site_settings s"
	if lock {
		query += " FOR NO KEY UPDATE"
	}
	var id pgtype.UUID
	var v site.Settings
	if err := db.QueryRow(ctx, query).Scan(append([]any{&id}, siteSettingsDest(&v)...)...); err != nil {
		return id, v, "", fmt.Errorf("read site settings: %w", database.Redact(err))
	}
	version, err := recordVersion(id, v)
	return id, v, version, err
}

// UpdateSiteSettings saves the complete edited settings for an authenticated
// administrator. Pass the unquoted version from [SiteSettings]. Concurrent
// changes return [ErrStaleRecord] without overwriting another editor.
func UpdateSiteSettings(ctx context.Context, db *pgxpool.Pool, actor pgtype.UUID, version string, v site.Settings) error {
	if err := v.Validate(); err != nil {
		return err
	}
	v.AccentColor = canonicalDisplayColor(v.AccentColor)
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		id, _, current, err := readSite(ctx, tx, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if _, err := tx.Exec(ctx, siteSettingsUpdate, siteSettingsArgs(id, v)...); err != nil {
			return fmt.Errorf("save site settings: %w", database.Redact(err))
		}
		return nil
	})
}

// SiteAsset returns read-only PNG bytes and the unquoted version for a
// public image. An unset image inherits another square mark or the bundled
// artwork. Unknown slots return [ErrRecordNotFound].
func SiteAsset(ctx context.Context, db *pgxpool.Pool, asset site.Asset) ([]byte, string, error) {
	return readAsset(ctx, db, asset, false)
}

func readAsset(ctx context.Context, db rowReader, asset site.Asset, lock bool) ([]byte, string, error) {
	// A wide header logo is never substituted for a square application icon.
	var projection string
	switch asset {
	case site.Logo:
		projection = "logo IS NOT NULL, COALESCE(logo,logomark,app_icon)"
	case site.Logomark:
		projection = "logomark IS NOT NULL, COALESCE(logomark,app_icon)"
	case site.AppIcon:
		projection = "app_icon IS NOT NULL, COALESCE(app_icon,logomark)"
	case site.Favicon:
		projection = "favicon IS NOT NULL, COALESCE(favicon,app_icon,logomark)"
	default:
		return nil, "", ErrRecordNotFound
	}
	query := "SELECT " + projection + " FROM public.site_settings"
	if lock {
		query += " FOR NO KEY UPDATE"
	}
	var data []byte
	var custom bool
	if err := db.QueryRow(ctx, query).Scan(&custom, &data); err != nil {
		return nil, "", fmt.Errorf("read site image: %w", database.Redact(err))
	}
	if data == nil {
		data = asset.Default()
	}
	// Installing an exact copy of an inherited image pins it. That change
	// must invalidate a pending edit even when the pixels match.
	return data, fmt.Sprintf("%s-%t-%x", asset, custom, sha256.Sum256(data)), nil
}

// UpdateSiteAsset publishes a PNG for an authenticated administrator, or
// removes the override when data is nil. Pass the version from [SiteAsset].
// A stale edit returns [ErrStaleRecord] and leaves the image unchanged.
func UpdateSiteAsset(ctx context.Context, db *pgxpool.Pool, actor pgtype.UUID, asset site.Asset, version string, data []byte) error {
	var query string
	switch asset {
	case site.Logo:
		query = "UPDATE public.site_settings SET logo=$1"
	case site.Logomark:
		query = "UPDATE public.site_settings SET logomark=$1"
	case site.Favicon:
		query = "UPDATE public.site_settings SET favicon=$1"
	case site.AppIcon:
		query = "UPDATE public.site_settings SET app_icon=$1"
	default:
		return ErrRecordNotFound
	}
	if data != nil {
		cleaned, err := asset.Prepare(data)
		if err != nil {
			return err
		}
		data = cleaned
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := readAsset(ctx, tx, asset, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if _, err := tx.Exec(ctx, query, data); err != nil {
			return fmt.Errorf("save site image: %w", database.Redact(err))
		}
		return nil
	})
}
