package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// CheckWriter verifies that the writer reaches the reader's archive through
// a distinct non-owner role with vehicle and retry receipt privileges.
// Check the migration history of both pools before serving requests.
func CheckWriter(ctx context.Context, reader, writer *pgxpool.Pool) error {
	readID, err := database.Identity(ctx, reader)
	if err != nil {
		return err
	}
	writeID, err := database.Identity(ctx, writer)
	if err != nil {
		return err
	}
	if readID != writeID {
		return errors.New("reader and writer must connect to the same archive")
	}
	if err := checkNonOwner(ctx, writer); err != nil {
		return err
	}
	var role string
	if err := reader.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil {
		return fmt.Errorf("check reader role: %w", database.Redact(err))
	}
	var ok bool
	err = writer.QueryRow(ctx, `SELECT current_user <> $1
		AND NOT current_setting('transaction_read_only')::boolean
		AND has_column_privilege('public.users','id','SELECT')
		AND has_column_privilege('public.users','disabled','SELECT')
		AND has_table_privilege('public.api_writes','SELECT')
		AND has_table_privilege('public.vehicles','SELECT')
		AND has_column_privilege('public.vehicles','id','INSERT')
		AND (SELECT bool_and(has_column_privilege('public.api_writes',col,'INSERT'))
			FROM unnest(ARRAY['user_id','request_key','request_hash']) AS col)
		AND (SELECT bool_and(has_column_privilege('public.vehicles',col,'INSERT')
			AND has_column_privilege('public.vehicles',col,'UPDATE'))
			FROM unnest(ARRAY['display_name','vehicle_type','make','model','trim','model_year',
				'vin','manufacturer_serial','first_in_service_on','notes','acquired_on',
				'odometer_in_id','retired_on','odometer_out_id','plate','odometer_unit']) AS col)`, role).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check writer role: %w", database.Redact(err))
	}
	if !ok {
		return errors.New("serve requires a separate writer role with vehicle and retry receipt grants")
	}
	return nil
}
