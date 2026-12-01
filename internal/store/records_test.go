package store_test

import (
	"database/sql"
	"database/sql/driver"
	"encoding"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/vehicle"
)

// record names a stored type, the Fields type it embeds, and its table.
type record struct {
	stored, fields reflect.Type
	table          string
}

// records are every garage record the store reads and writes.
var records = []record{
	{reflect.TypeFor[vehicle.Vehicle](), reflect.TypeFor[vehicle.Fields](), "vehicles"},
}

// serverKeys are the keys a stored record adds to its Fields.
var serverKeys = []string{"id", "import_source", "created_at", "updated_at"}

// auditColumns are the columns a table may have that no record field holds.
var auditColumns = []string{"created_by", "updated_by", "deleted_at"}

// jsonKeys returns t's JSON keys in order, flattening embedded structs as
// encoding/json does.
func jsonKeys(t reflect.Type) []string {
	var keys []string
	for f := range t.Fields() {
		if f.Anonymous {
			keys = append(keys, jsonKeys(f.Type)...)
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "-" && f.IsExported() {
			keys = append(keys, name)
		}
	}
	return keys
}

// methodInterfaces would each change how a record encodes, decodes, scans,
// or logs if a record type or its Fields gained the method, because Fields
// is embedded and its methods are promoted.
var methodInterfaces = []reflect.Type{
	reflect.TypeFor[json.Marshaler](), reflect.TypeFor[json.Unmarshaler](),
	reflect.TypeFor[encoding.TextMarshaler](), reflect.TypeFor[encoding.TextUnmarshaler](),
	reflect.TypeFor[jsonv2.MarshalerTo](), reflect.TypeFor[jsonv2.UnmarshalerFrom](),
	reflect.TypeFor[sql.Scanner](), reflect.TypeFor[driver.Valuer](),
	reflect.TypeFor[fmt.Stringer](), reflect.TypeFor[slog.LogValuer](),
}

// typeProblems lists what is wrong with r's types that the compiler can't
// see: keys other than its Fields' plus the server's, a repeated key, or a
// method that would quietly change how the record encodes or scans.
func typeProblems(r record) []string {
	var problems []string
	keys := jsonKeys(r.stored)
	want := append(jsonKeys(r.fields), serverKeys...)
	slices.Sort(want)
	got := slices.Clone(keys)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		problems = append(problems, fmt.Sprintf("%v keys = %v, want its Fields' keys and %v", r.stored, keys, serverKeys))
	}
	if len(slices.Compact(got)) != len(keys) {
		problems = append(problems, fmt.Sprintf("%v repeats a JSON key: %v", r.stored, keys))
	}
	for _, typ := range []reflect.Type{r.stored, r.fields} {
		for _, iface := range methodInterfaces {
			if typ.Implements(iface) || reflect.PointerTo(typ).Implements(iface) {
				problems = append(problems, fmt.Sprintf("%v implements %v", typ, iface))
			}
		}
	}
	return problems
}

// TestRecordTypes guards what the compiler can't see in the record types:
// their JSON keys and the methods that would quietly change their encoding.
func TestRecordTypes(t *testing.T) {
	t.Parallel()
	for _, r := range records {
		for _, problem := range typeProblems(r) {
			t.Error(problem)
		}
	}
}

// columnType says which PostgreSQL type holds a Go field's type.
func columnType(t reflect.Type) string {
	switch t {
	case reflect.TypeFor[civil.Date]():
		return "date"
	case reflect.TypeFor[time.Time]():
		return "timestamp with time zone"
	case reflect.TypeFor[json.RawMessage]():
		return "jsonb"
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int64:
		return "integer type"
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "boolean"
	}
	return "unknown Go type " + t.String()
}

// schemaProblems lists every way r's types disagree with its table: a key
// with no column, a column of the wrong type, a pointer whose column is NOT
// NULL or a value whose column allows NULL, and a column no field holds
// other than the audit columns.
func schemaProblems(t *testing.T, pool *pgxpool.Pool, r record) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT column_name, data_type, is_nullable = 'YES'
		FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1`, r.table)
	if err != nil {
		t.Fatalf("read %s columns: %v", r.table, err)
	}
	type column struct {
		kind     string
		nullable bool
	}
	columns := map[string]column{}
	for rows.Next() {
		var name string
		var c column
		if err := rows.Scan(&name, &c.kind, &c.nullable); err != nil {
			t.Fatalf("scan %s columns: %v", r.table, err)
		}
		columns[name] = c
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read %s columns: %v", r.table, err)
	}
	var problems []string
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		for f := range typ.Fields() {
			if f.Anonymous {
				walk(f.Type)
				continue
			}
			key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			c, ok := columns[key]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s has no column %s", r.table, key))
				continue
			}
			delete(columns, key)
			goType, pointer := f.Type, f.Type.Kind() == reflect.Pointer
			if pointer {
				goType = goType.Elem()
			}
			if pointer != c.nullable {
				problems = append(problems, fmt.Sprintf("%s.%s: Go pointer %t, but the column allows NULL %t", r.table, key, pointer, c.nullable))
			}
			want := columnType(goType)
			integer := want == "integer type" && (c.kind == "smallint" || c.kind == "integer" || c.kind == "bigint")
			if c.kind != want && !integer {
				problems = append(problems, fmt.Sprintf("%s.%s: Go %v belongs in %s, but the column is %s", r.table, key, f.Type, want, c.kind))
			}
		}
	}
	walk(r.stored)
	for name := range columns {
		if !slices.Contains(auditColumns, name) {
			problems = append(problems, fmt.Sprintf("%s.%s is a column no Go field holds", r.table, name))
		}
	}
	slices.Sort(problems)
	return problems
}

// TestRecordsMatchSchema checks each record type against its table.
func TestRecordsMatchSchema(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	for _, r := range records {
		for _, problem := range schemaProblems(t, pool, r) {
			t.Error(problem)
		}
	}
}

// Deliberately wrong record types, for proving that the guards catch what
// they claim to.
type (
	driftFields struct {
		// Name is a pointer, but its column is NOT NULL.
		Name *string `json:"name"`
		// Make is an integer, but its column is text.
		Make int `json:"make"`
		// Notes is not a vehicles column at all.
		Notes string `json:"nothing"`
	}
	drift struct {
		ID int64 `json:"id"`
		driftFields
		// Name repeats a key of the embedded Fields.
		Name string `json:"name"`
		// UpdatedBy is neither its Fields' key nor the server's, though a
		// column holds it.
		UpdatedBy    *int64    `json:"updated_by"`
		ImportSource *string   `json:"import_source"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
	}
)

// String is a mistake on purpose: Fields gaining it would change how every
// record prints.
func (driftFields) String() string { return "" }

// TestGuardsCatchDrift proves each guard fails on the mistake it names.
func TestGuardsCatchDrift(t *testing.T) {
	t.Parallel()
	r := record{reflect.TypeFor[drift](), reflect.TypeFor[driftFields](), "vehicles"}
	types := strings.Join(typeProblems(r), "\n")
	for _, want := range []string{
		"repeats a JSON key", "implements fmt.Stringer",
		"want its Fields' keys and [id import_source created_at updated_at]",
	} {
		if !strings.Contains(types, want) {
			t.Errorf("typeProblems() = %q, want one about %q", types, want)
		}
	}
	schema := strings.Join(schemaProblems(t, dbtest.NewPool(t), r), "\n")
	for _, want := range []string{
		"vehicles.name: Go pointer true, but the column allows NULL false",
		"vehicles.make: Go int belongs in integer type, but the column is text",
		"vehicles has no column nothing",
		"vehicles.vin is a column no Go field holds",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("schemaProblems() =\n%s\nwant %q", schema, want)
		}
	}
}
