package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

func checkNonOwner(ctx context.Context, db *pgxpool.Pool) error {
	var owner bool
	err := db.QueryRow(ctx, `SELECT bool_or(pg_has_role(relowner, 'USAGE'))
		FROM pg_catalog.pg_class WHERE oid IN ('public.api_tokens'::regclass,
		'public.users'::regclass, 'public.vehicles'::regclass, 'public.api_writes'::regclass,
		'public.odometer_readings'::regclass, 'public.fuel_fills'::regclass,
		'public.fuel_fill_prices'::regclass, 'public.media'::regclass, 'public.media_attachments'::regclass)`).Scan(&owner)
	if err != nil {
		return fmt.Errorf("check archive role: %w", database.Redact(err))
	}
	if owner {
		return errors.New("serve requires a separate database role without archive ownership")
	}
	return nil
}

// CheckAccess verifies the application pool has the required privileges
// for authentication, fleet summaries, profiles, history, media and retry receipts. Call it
// after [database.CheckLogin] and [database.RequireCurrent] before serving.
func CheckAccess(ctx context.Context, db *pgxpool.Pool) error {
	if err := checkNonOwner(ctx, db); err != nil {
		return err
	}
	// Check the actual column grants without reading credentials or records.
	if _, err := db.Exec(ctx, actorQuery+" LIMIT 0", []byte{}); err != nil {
		return fmt.Errorf("check credential access: %w", database.Redact(err))
	}
	if _, err := db.Exec(ctx, fleetQuery+" LIMIT 0"); err != nil {
		return fmt.Errorf("check fleet access: %w", database.Redact(err))
	}
	var ok bool
	err := db.QueryRow(ctx, `SELECT NOT current_setting('transaction_read_only')::boolean
		AND has_table_privilege('public.api_writes','SELECT')
		AND has_table_privilege('public.vehicles','SELECT')
		AND has_column_privilege('public.vehicles','id','INSERT')
		AND (SELECT bool_and(has_column_privilege('public.api_writes',col,'INSERT'))
			FROM unnest(ARRAY['user_id','request_key','request_hash']) AS col)
		AND (SELECT bool_and(has_column_privilege('public.vehicles',col,'INSERT')
			AND has_column_privilege('public.vehicles',col,'UPDATE'))
			FROM unnest(ARRAY['display_name','vehicle_type','make','model','trim','model_year',
				'vin','manufacturer_serial','first_in_service_on','notes','acquired_on',
				'odometer_in_id','retired_on','odometer_out_id','plate','odometer_unit']) AS col)`).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check application grants: %w", database.Redact(err))
	}
	if !ok {
		return errors.New("application login requires vehicle and retry receipt grants")
	}
	if err := checkHistoryAccess(ctx, db); err != nil {
		return err
	}
	return checkMediaAccess(ctx, db)
}

// The catalog test keeps these two tables' writable columns in sync with
// their Go types. The login can set identity and ownership only at creation.
func checkHistoryAccess(ctx context.Context, db *pgxpool.Pool) error {
	var ok bool
	err := db.QueryRow(ctx, `SELECT has_table_privilege('public.fuel_fill_prices','SELECT')
		AND bool_and(has_table_privilege(attrelid,'SELECT')
		    AND has_column_privilege(attrelid,attnum,'INSERT')
		    AND (attname IN ('id','vehicle_id') OR has_column_privilege(attrelid,attnum,'UPDATE')))
		FROM pg_catalog.pg_attribute
		WHERE attrelid IN ('public.odometer_readings'::regclass,'public.fuel_fills'::regclass)
		AND attnum > 0 AND NOT attisdropped AND attgenerated=''
		AND attname NOT IN ('added','changed','deleted','added_by','changed_by')`).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check history grants: %w", database.Redact(err))
	}
	if !ok {
		return errors.New("application login requires odometer and fuel grants")
	}
	return nil
}

func checkMediaAccess(ctx context.Context, db *pgxpool.Pool) error {
	var ok bool
	err := db.QueryRow(ctx, `SELECT has_table_privilege('public.media','SELECT')
        AND (SELECT bool_and(has_column_privilege('public.media',col,'INSERT')
             AND (col IN ('id','content') OR has_column_privilege('public.media',col,'UPDATE')))
             FROM unnest(ARRAY['id','content','content_type','original_filename','source','source_reference']) AS col)
        AND has_column_privilege('public.media_attachments','caption','UPDATE')
        AND (SELECT bool_and(has_column_privilege('public.media_attachments',col,'SELECT')
             AND (col IN ('added','deleted') OR has_column_privilege('public.media_attachments',col,'INSERT')))
             FROM unnest(ARRAY['id','media_id','vehicle_id','fuel_fill_id','odometer_reading_id','caption','added','deleted']) AS col)`).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check media grants: %w", database.Redact(err))
	}
	if !ok {
		return errors.New("application login requires media and attachment grants")
	}
	return nil
}
