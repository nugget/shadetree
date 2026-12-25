package store

import (
	"testing"

	"github.com/nugget/shadetree/internal/database/dbtest"
)

// Check the startup list against the whole migrated schema, including views
// and records without a direct vehicle foreign key.
func TestArchiveOwnershipCoverage(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	var missing []string
	err := db.QueryRow(t.Context(), `SELECT ARRAY(
		SELECT relname FROM pg_catalog.pg_class
		WHERE relnamespace='public'::regnamespace AND relkind IN ('r','p','v','m')
		AND oid NOT IN (`+archiveRelations+`)
		ORDER BY relname)`).Scan(&missing)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range missing {
		switch table {
		case "schema_migrations": // The migration runner owns the schema ledger.
		case "service_guides": // Reserved in the prototype schema, with no archive access yet.
		default:
			t.Errorf("startup ownership check omits public.%s", table)
		}
	}
}

// Check each foreign key column, including both ends of visits and events.
// PostgreSQL records the source columns used by each view's rewrite rule.
func TestActiveReferenceCoverage(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	for target, view := range map[string]string{
		"public.odometer_readings": "public.active_reading_references",
		"public.event_vehicles":    "public.active_event_references",
		"public.events":            "public.active_event_references",
	} {
		var missing []string
		err := db.QueryRow(t.Context(), `SELECT ARRAY(
			SELECT src.relname || '.' || col.attname
			FROM pg_catalog.pg_constraint fk
			JOIN pg_catalog.pg_class src ON src.oid=fk.conrelid
			CROSS JOIN LATERAL unnest(fk.conkey,fk.confkey) AS pair(local_num,remote_num)
			JOIN pg_catalog.pg_attribute col ON col.attrelid=src.oid AND col.attnum=pair.local_num
			JOIN pg_catalog.pg_attribute dest ON dest.attrelid=fk.confrelid AND dest.attnum=pair.remote_num
			WHERE fk.contype='f' AND fk.confrelid=$1::regclass AND (dest.attname='id' OR fk.confrelid='public.event_vehicles'::regclass)
			-- Event participation belongs to the parent, never blocking withdrawal.
			AND NOT (src.oid='public.event_vehicles'::regclass AND fk.confrelid='public.events'::regclass)
			-- An event owns its reading links and withdraws them with the participant.
            AND NOT (src.oid='public.event_odometer_readings'::regclass AND fk.confrelid='public.event_vehicles'::regclass)
            -- Evidence follows its target and never prevents withdrawal.
			AND src.oid <> 'public.media_attachments'::regclass
			AND NOT EXISTS (
				SELECT FROM pg_catalog.pg_rewrite r
				JOIN pg_catalog.pg_depend d ON d.classid='pg_rewrite'::regclass AND d.objid=r.oid
				WHERE r.ev_class=$2::regclass AND r.rulename='_RETURN'
				AND d.refclassid='pg_class'::regclass AND d.refobjid=src.oid AND d.refobjsubid=col.attnum)
			ORDER BY 1)`, target, view).Scan(&missing)
		if err != nil {
			t.Fatal(err)
		}
		for _, column := range missing {
			t.Errorf("%s omits %s", view, column)
		}
	}
}
