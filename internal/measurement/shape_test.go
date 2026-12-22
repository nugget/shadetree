package measurement

import (
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database/dbtest"
)

// Exercise the actual PostgreSQL catalog, including nullability. The parent key
// is provided by the enclosing set. Audit and identity fields are server-owned.
func TestWritableShape(t *testing.T) {
	ctx := t.Context()
	db := dbtest.NewPool(t)
	type shape struct {
		kind     string
		nullable bool
	}
	types := map[reflect.Type]string{
		reflect.TypeFor[pgtype.UUID]():    "uuid",
		reflect.TypeFor[pgtype.Date]():    "date",
		reflect.TypeFor[time.Time]():      "timestamp with time zone",
		reflect.TypeFor[pgtype.Numeric](): "numeric",
		reflect.TypeFor[bool]():           "boolean",
		reflect.TypeFor[string]():         "text",
	}
	for _, tt := range []struct {
		table string
		typ   reflect.Type
	}{
		{"metrics", reflect.TypeFor[Metric]()},
		{"measurement_sets", reflect.TypeFor[Set]()},
		{"measurements", reflect.TypeFor[Reading]()},
	} {
		t.Run(tt.table, func(t *testing.T) {
			fields, columns := map[string]shape{}, map[string]shape{}
			for i := 0; i < tt.typ.NumField(); i++ {
				f := tt.typ.Field(i)
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if tt.table == "measurement_sets" && name == "readings" && f.Type == reflect.TypeFor[[]Reading]() {
					continue
				}
				base := f.Type
				ptr := base.Kind() == reflect.Pointer
				if ptr {
					base = base.Elem()
				}
				if name == "" || types[base] == "" {
					t.Fatalf("unexpected field %s", f.Name)
				}
				if _, dup := fields[name]; dup {
					t.Fatalf("duplicate JSON name %s", name)
				}
				fields[name] = shape{types[base], ptr}
			}
			rows, err := db.Query(ctx, `SELECT attname,format_type(atttypid,atttypmod),NOT attnotnull
   FROM pg_attribute WHERE attrelid=$1::regclass AND attnum>0 AND NOT attisdropped
   AND attname NOT IN ('id','added','changed','deleted','added_by','changed_by')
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
