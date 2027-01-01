package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// The startup check and catalog test use the same set of archive relations.
const archiveRelations = `'public.guest_access'::regclass,'public.api_tokens'::regclass,
		'public.users'::regclass,'public.site_settings'::regclass,'public.workshop_calendar'::regclass,'public.passkeys'::regclass,'public.sessions'::regclass,
        'public.provisioning_tokens'::regclass, 'public.vehicles'::regclass, 'public.api_writes'::regclass,
		'public.metrics'::regclass,'public.measurement_sets'::regclass,'public.measurements'::regclass,
        'public.expenses'::regclass,'public.work_record_splits'::regclass,'public.work_costs'::regclass,
        'public.events'::regclass,'public.event_vehicles'::regclass,'public.event_odometer_readings'::regclass,'public.logbook_entries'::regclass,'public.tires'::regclass,
        'public.wheel_sets'::regclass,'public.wheels'::regclass,'public.tire_mountings'::regclass,
        'public.wheel_changes'::regclass,'public.wheel_installations'::regclass,
        'public.wheel_installation_distances'::regclass,'public.tire_mileage'::regclass,
        'public.service_schedules'::regclass,'public.services'::regclass,'public.workshops'::regclass,'public.technicians'::regclass,
        'public.work_updates'::regclass,'public.work_records'::regclass,'public.work_record_services'::regclass,'public.work_record_technicians'::regclass,
        'public.work_record_squawks'::regclass,'public.squawks'::regclass,'public.squawk_updates'::regclass,
        'public.vehicle_restrictions'::regclass,'public.registrations'::regclass, 'public.registration_renewals'::regclass,
		'public.odometer_readings'::regclass, 'public.latest_odometer'::regclass, 'public.fuel_fills'::regclass,
		'public.fuel_fill_prices'::regclass, 'public.active_event_references'::regclass,'public.active_reading_references'::regclass, 'public.media'::regclass, 'public.media_attachments'::regclass`

func checkNonOwner(ctx context.Context, db *pgxpool.Pool) error {
	var owner bool
	err := db.QueryRow(ctx, `SELECT bool_or(pg_has_role(relowner, 'USAGE'))
		FROM pg_catalog.pg_class WHERE oid IN (`+archiveRelations+`)`).Scan(&owner)
	if err != nil {
		return fmt.Errorf("check archive role: %w", database.Redact(err))
	}
	if owner {
		return errors.New("serve requires a separate database role without archive ownership")
	}
	return nil
}

// CheckAccess verifies the application pool has the required privileges
// for authentication, user administration, site settings, preferences, profile pictures, fleet summaries, profiles, history,
// media and retry receipts. Call it after [database.CheckLogin] and
// [database.RequireCurrent] before serving.
func CheckAccess(ctx context.Context, db *pgxpool.Pool) error {
	if err := checkNonOwner(ctx, db); err != nil {
		return err
	}
	// Check the actual column grants without reading credentials or records.
	if _, err := db.Exec(ctx, actorQuery+" LIMIT 0", []byte{}); err != nil {
		return fmt.Errorf("check credential access: %w", database.Redact(err))
	}
	if _, err := db.Exec(ctx, fleetQuery+" LIMIT 0", "active"); err != nil {
		return fmt.Errorf("check fleet access: %w", database.Redact(err))
	}
	var ok bool
	err := db.QueryRow(ctx, `SELECT NOT current_setting('transaction_read_only')::boolean
        AND has_column_privilege('public.users','passkey_handle','SELECT')
        AND has_table_privilege('public.provisioning_tokens','SELECT')
        AND has_column_privilege('public.provisioning_tokens','consumed_at','UPDATE')
        AND has_column_privilege('public.provisioning_tokens','revoked','UPDATE')
        AND (SELECT bool_and(has_column_privilege('public.provisioning_tokens',col,'INSERT'))
             FROM unnest(ARRAY['user_id','token_hash','origin','recovery','issued_by']) AS col)
        AND has_column_privilege('public.api_tokens','revoked','UPDATE')
        AND has_table_privilege('public.passkeys','SELECT')
        AND has_table_privilege('public.sessions','SELECT')
        AND (SELECT bool_and(has_column_privilege('public.passkeys',col,'INSERT'))
             FROM unnest(ARRAY['user_id','rp','name','credential_key','public_key','sign_count','flags']) AS col)
        AND (SELECT bool_and(has_column_privilege('public.passkeys',col,'UPDATE'))
             FROM unnest(ARRAY['name','sign_count','flags','last_used_at','revoked']) AS col)
        AND (SELECT bool_and(has_column_privilege('public.sessions',col,'INSERT'))
             FROM unnest(ARRAY['user_id','passkey_id','passkey_verified_at','token_hash','origin','name','personal','expires']) AS col)
        AND (SELECT bool_and(has_column_privilege('public.sessions',col,'UPDATE'))
             FROM unnest(ARRAY['name','last_active_at','revoked']) AS col)
        AND has_column_privilege('public.users','preferences','SELECT')
        AND has_column_privilege('public.users','preferences','UPDATE')
        AND has_table_privilege('public.api_writes','SELECT')
        AND has_table_privilege('public.wheel_installation_distances','SELECT')
        AND has_table_privilege('public.tire_mileage','SELECT')
        AND has_table_privilege('public.work_costs','SELECT')
        AND has_table_privilege('public.technicians','SELECT')
        AND has_table_privilege('public.vehicle_restrictions','SELECT')
        AND has_table_privilege('public.latest_odometer','SELECT')
        AND has_table_privilege('public.workshop_calendar','SELECT')
        AND has_table_privilege('public.registration_renewals','SELECT')
        AND has_table_privilege('public.fuel_fill_prices','SELECT')
        AND has_table_privilege('public.active_event_references','SELECT')
        AND has_table_privilege('public.active_reading_references','SELECT')
        AND has_column_privilege('public.media_attachments','added','SELECT')
        AND (SELECT bool_and(has_column_privilege('public.api_writes',col,'INSERT'))
             FROM unnest(ARRAY['user_id','request_key','request_hash']) AS col)`).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check application grants: %w", database.Redact(err))
	}
	if !ok {
		return errors.New("application login requires web authentication grants, writable archive and preference access, receipt grants and history views")
	}

	for _, g := range archiveGrants() {
		if err := g.check(ctx, db); err != nil {
			return err
		}
	}
	return nil
}

// The generator supplies the columns for each operation. Attachments have
// column-level read grants because some targets are outside the API.
type writeGrants struct {
	table          string
	insert, update []string
}

func (g writeGrants) check(ctx context.Context, db *pgxpool.Pool) error {
	var ok bool
	err := db.QueryRow(ctx, `SELECT
        (has_table_privilege($1,'SELECT') OR $1::text IN ('public.media_attachments','public.site_settings','public.users'))
        AND has_column_privilege($1,CASE WHEN $1::text IN ('public.site_settings','public.users') THEN 'id' ELSE 'deleted' END,'SELECT')
        AND NOT EXISTS (SELECT FROM unnest($2::text[]) AS col
            WHERE has_column_privilege($1,col,'SELECT') IS NOT TRUE
               OR has_column_privilege($1,col,'INSERT') IS NOT TRUE)
        AND NOT EXISTS (SELECT FROM unnest($3::text[]) AS col
            WHERE has_column_privilege($1,col,'UPDATE') IS NOT TRUE
               OR has_column_privilege($1,col,'SELECT') IS NOT TRUE)`, g.table, g.insert, g.update).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check %s grants: %w", g.table, database.Redact(err))
	}
	if !ok {
		return fmt.Errorf("application login requires %s grants", g.table)
	}
	return nil
}
