package database_test

import (
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/measurement"
	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/wheel"
	"github.com/nugget/shadetree/internal/work"
)

// Check writable fields against the migrated catalog. Identity, generated
// columns and audit fields belong to the server. A nested reading gets its
// ID link from the set.
func TestWritableShape(t *testing.T) {
	ctx := t.Context()
	db := dbtest.NewPool(t)
	type shape struct {
		kind     string
		nullable bool
	}
	types := map[reflect.Type]string{
		reflect.TypeFor[pgtype.UUID](): "uuid",
		reflect.TypeFor[pgtype.Date](): "date",
		reflect.TypeFor[time.Time]():   "timestamp with time zone",
		reflect.TypeFor[int32]():       "integer",
		reflect.TypeFor[int16]():       "smallint",
		reflect.TypeFor[bool]():        "boolean",
		reflect.TypeFor[string]():      "text",
		reflect.TypeFor[[]byte]():      "bytea",
	}
	// pgtype.Numeric carries the value but does not declare column precision.
	numerics := map[string]string{
		"first_distance": "numeric(14,4)", "interval_distance": "numeric(14,4)",
		"review_odometer": "numeric(14,4)", "reading": "numeric(14,4)", "value": "numeric",
		"volume": "numeric(9,4)", "cost": "numeric(14,4)", "amount": "numeric(14,4)",
		"latitude": "numeric(9,6)", "longitude": "numeric(9,6)",
		"location_accuracy_m": "numeric(8,2)", "elevation_m": "numeric(8,2)",
		"temperature_c": "numeric(5,2)",
		"diameter_in":   "numeric", "width_in": "numeric", "offset_mm": "numeric", "starting_distance": "numeric",
		"front_tire_pressure": "numeric", "rear_tire_pressure": "numeric",
	}
	for _, tt := range []struct {
		table string
		typ   reflect.Type
	}{
		{"users", reflect.TypeFor[account.Profile]()},
		{"site_settings", reflect.TypeFor[site.Settings]()},
		{"service_schedules", reflect.TypeFor[work.Schedule]()},
		{"work_record_services", reflect.TypeFor[work.Performed]()},
		{"services", reflect.TypeFor[work.Service]()},
		{"workshops", reflect.TypeFor[work.Workshop]()},
		{"work_records", reflect.TypeFor[work.Visit]()},
		{"work_updates", reflect.TypeFor[work.Update]()},
		{"work_record_splits", reflect.TypeFor[work.Split]()},
		{"expenses", reflect.TypeFor[vehicle.Expense]()},
		{"squawks", reflect.TypeFor[work.Squawk]()},
		{"wheel_sets", reflect.TypeFor[wheel.Set]()},
		{"wheels", reflect.TypeFor[wheel.Wheel]()},
		{"tires", reflect.TypeFor[wheel.Tire]()},
		{"tire_mountings", reflect.TypeFor[wheel.Mounting]()},
		{"wheel_changes", reflect.TypeFor[wheel.Checkpoint]()},
		{"wheel_installations", reflect.TypeFor[wheel.Installation]()},
		{"vehicles", reflect.TypeFor[vehicle.Vehicle]()},
		{"events", reflect.TypeFor[vehicle.EventDetails]()},
		{"event_vehicles", reflect.TypeFor[vehicle.Participation]()},
		{"event_odometer_readings", reflect.TypeFor[vehicle.EventReading]()},
		{"logbook_entries", reflect.TypeFor[vehicle.LogbookEntry]()},
		{"registrations", reflect.TypeFor[vehicle.Registration]()},
		{"odometer_readings", reflect.TypeFor[vehicle.OdometerReading]()},
		{"fuel_fills", reflect.TypeFor[fuel.Fill]()},
		{"metrics", reflect.TypeFor[measurement.Metric]()},
		{"measurement_sets", reflect.TypeFor[measurement.Observation]()},
		{"measurements", reflect.TypeFor[measurement.Result]()},
		{"media", reflect.TypeFor[media.Upload]()},
		{"media_attachments", reflect.TypeFor[media.Attachment]()},
	} {
		t.Run(tt.table, func(t *testing.T) {
			fields, columns := map[string]shape{}, map[string]shape{}
			if tt.table == "users" {
				fields["profile_picture"] = shape{"bytea", true}
			}
			if tt.table == "site_settings" {
				for _, slot := range []string{"logo", "logomark", "favicon", "app_icon"} {
					fields[slot] = shape{"bytea", true}
				}
			}
			for _, f := range reflect.VisibleFields(tt.typ) {
				if f.Anonymous && (f.Type == reflect.TypeFor[work.Request]() || f.Type == reflect.TypeFor[work.Report]() || f.Type == reflect.TypeFor[media.Metadata]() || f.Type == reflect.TypeFor[media.HistoryAttachment]()) {
					continue
				}
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				// The original travels separately from the JSON metadata.
				if tt.table == "media" && f.Name == "Content" && name == "-" {
					name = "content"
				}
				base := f.Type
				ptr := base.Kind() == reflect.Pointer
				if ptr {
					base = base.Elem()
				}
				kind := types[base]
				if base == reflect.TypeFor[pgtype.Numeric]() {
					kind = numerics[name]
				}
				if name == "" || kind == "" {
					t.Fatalf("unexpected field %s", f.Name)
				}
				if _, dup := fields[name]; dup {
					t.Fatalf("duplicate JSON name %s", name)
				}
				fields[name] = shape{kind, ptr}
			}
			rows, err := db.Query(ctx, `SELECT attname,format_type(atttypid,atttypmod),NOT attnotnull
   FROM pg_attribute WHERE attrelid=$1::regclass AND attnum>0 AND NOT attisdropped
   AND attgenerated = ''
   AND attname NOT IN ('id','added','changed','deleted','added_by','changed_by')
   AND NOT ($1::regclass='public.users'::regclass AND attname IN ('disabled','passkey_handle','preferences'))
   AND NOT ($1::regclass='public.work_record_services'::regclass AND attname IN ('work_record_id','schedule_vehicle_id'))
   AND NOT ($1::regclass='public.event_odometer_readings'::regclass AND attname IN ('event_id','vehicle_id'))
   AND NOT ($1::regclass='public.event_vehicles'::regclass AND attname='event_id')
   AND NOT ($1::regclass='public.work_record_splits'::regclass AND attname='work_record_id')
   AND NOT ($2::boolean AND attname='measurement_set_id')`, "public."+tt.table, tt.table == "measurements")
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var name string
				var s shape
				if err := rows.Scan(&name, &s.kind, &s.nullable); err != nil {
					t.Fatal(err)
				}
				columns[name] = s
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(columns, fields) {
				t.Fatalf("schema %v versus writable fields %v", columns, fields)
			}
		})
	}
}
