package store_test

import (
	"database/sql"
	"database/sql/driver"
	"encoding"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/workrecord"
)

// record names a stored type, the Fields type it embeds, its table, and the
// rows it keeps in tables of their own.
type record struct {
	stored, fields reflect.Type
	table          string
	// server is the keys the stored type adds to its Fields, when they are
	// not serverKeys.
	server []string
	// spare is the table's columns that no field holds, besides
	// auditColumns.
	spare    []string
	children []child
}

// child is a record's slice of rows that live in a table of their own, such
// as a work record's lines. The table adds an identity and the parent's ID,
// which the row type leaves out because the record holds its rows in order.
type child struct {
	key, table, parent string
	row                reflect.Type
}

// records are every record the store reads and writes.
var records = []record{
	{stored: reflect.TypeFor[vehicle.Vehicle](), fields: reflect.TypeFor[vehicle.Fields](), table: "vehicles"},
	{stored: reflect.TypeFor[workrecord.WorkRecord](), fields: reflect.TypeFor[workrecord.Fields](), table: "work_records",
		children: []child{{key: "lines", table: "work_record_lines", parent: "work_record_id",
			row: reflect.TypeFor[workrecord.Line]()}}},
	{stored: reflect.TypeFor[fuel.Fill](), fields: reflect.TypeFor[fuel.Fields](), table: "fuel_logs"},
	{stored: reflect.TypeFor[registration.Registration](), fields: reflect.TypeFor[registration.Fields](),
		table: "registrations"},
	// A document adds what was measured from its file, and has no import
	// source.
	{stored: reflect.TypeFor[document.Document](), fields: reflect.TypeFor[document.Fields](), table: "documents",
		server: []string{"id", "file_sha256", "content_type", "byte_size", "text_sha256",
			"created_at", "updated_at"}},
	// So does an attachment, whose Fields name the file.
	{stored: reflect.TypeFor[attachment.Attachment](), fields: reflect.TypeFor[attachment.Fields](), table: "attachments",
		server: []string{"id", "content_type", "byte_size", "created_at", "updated_at"}},
	// A reading names the file it reads from the request's path, and never
	// changes.
	{stored: reflect.TypeFor[reading.Reading](), fields: reflect.TypeFor[reading.Fields](), table: "readings",
		server: []string{"id", "file_sha256", "created_at"}},
	// The settings are one row, whose fixed id no field holds.
	{stored: reflect.TypeFor[site.Settings](), fields: reflect.TypeFor[site.Fields](), table: "settings",
		server: []string{"updated_at"}, spare: []string{"id"}},
}

// serverKeys are the keys a stored record adds to its Fields, unless the
// record names its own.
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

// scaledMethods are the methods a scaled decimal needs to carry its scale
// to PostgreSQL and JSON and back, and whether each belongs on the pointer.
var scaledMethods = []struct {
	iface   reflect.Type
	pointer bool
}{
	{reflect.TypeFor[driver.Valuer](), false}, {reflect.TypeFor[sql.Scanner](), true},
	{reflect.TypeFor[json.Marshaler](), false}, {reflect.TypeFor[json.Unmarshaler](), true},
}

// typeProblems lists what is wrong with r's types that the compiler can't
// see: keys other than its Fields' plus the server's, a repeated key, a
// method that would quietly change how the record encodes or scans, or a
// named integer anywhere in the record that isn't a complete scaled
// decimal. A named integer without its own methods binds as its raw scaled
// value, so 0.0015 would be stored as 15.
func typeProblems(r record) []string {
	var problems []string
	server := r.server
	if server == nil {
		server = serverKeys
	}
	keys := jsonKeys(r.stored)
	want := append(jsonKeys(r.fields), server...)
	slices.Sort(want)
	got := slices.Clone(keys)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		problems = append(problems, fmt.Sprintf("%v keys = %v, want its Fields' keys and %v", r.stored, keys, server))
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
	// The stored type embeds its Fields and may embed more, such as a
	// document's File, so the walk descends into whatever it embeds.
	var walk func(row reflect.Type)
	walk = func(row reflect.Type) {
		for f := range row.Fields() {
			if f.Anonymous {
				walk(f.Type)
				continue
			}
			typ := f.Type
			for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
				typ = typ.Elem()
			}
			if typ.PkgPath() == "" || !typ.ConvertibleTo(reflect.TypeFor[int64]()) || typ.Kind() == reflect.Struct {
				continue
			}
			if _, ok := decimals[typ]; !ok {
				problems = append(problems, fmt.Sprintf("%v.%s is a %v, which decimals doesn't list", row, f.Name, typ))
			}
			for _, m := range scaledMethods {
				holder := typ
				if m.pointer {
					holder = reflect.PointerTo(typ)
				}
				if !holder.Implements(m.iface) {
					problems = append(problems, fmt.Sprintf("%v doesn't implement %v", holder, m.iface))
				}
			}
		}
	}
	walk(r.stored)
	for _, c := range r.children {
		walk(c.row)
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

// decimals maps each scaled decimal type to the numeric column that holds
// it, with the precision and scale its package declares, so the Go limits
// and the column can't drift apart.
var decimals = map[reflect.Type]string{
	reflect.TypeFor[workrecord.Quantity](): numeric(int64(workrecord.MaxQuantity), workrecord.QuantityScale),
	reflect.TypeFor[fuel.Volume]():         numeric(int64(fuel.MaxVolume), fuel.VolumeScale),
	reflect.TypeFor[fuel.UnitPrice]():      numeric(int64(fuel.MaxUnitPrice), fuel.UnitPriceScale),
}

// numeric is the column type whose precision is the digits in largest, a
// scaled value, and whose scale is scale.
func numeric(largest int64, scale int) string {
	return fmt.Sprintf("numeric(%d,%d)", len(strconv.FormatInt(largest, 10)), scale)
}

// columnType says which PostgreSQL type holds a Go field's type.
func columnType(t reflect.Type) string {
	if column, ok := decimals[t]; ok {
		return column
	}
	switch t {
	case reflect.TypeFor[civil.Date]():
		return "date"
	case reflect.TypeFor[time.Time]():
		return "timestamp with time zone"
	case reflect.TypeFor[json.RawMessage]():
		return "jsonb"
	case reflect.TypeFor[files.Digest]():
		return "bytea"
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

// schemaProblems lists every way r's types disagree with its tables, as
// tableProblems describes; the audit columns need no field, and a child
// table's identity and parent ID need none either.
func schemaProblems(t *testing.T, pool *pgxpool.Pool, r record) []string {
	t.Helper()
	problems := tableProblems(t, pool, r.table, r.stored, r.children, append(slices.Clone(auditColumns), r.spare...))
	for _, c := range r.children {
		problems = append(problems, tableProblems(t, pool, c.table, c.row, nil, []string{"id", c.parent})...)
	}
	slices.Sort(problems)
	return problems
}

// tableProblems lists every way typ disagrees with table: a key with no
// column, a column of the wrong type, a pointer whose column is NOT NULL or
// a value whose column allows NULL, and a column that no field holds and
// spare does not name. A child's key names its rows rather than a column,
// and its field must be a slice of the child's row type.
func tableProblems(t *testing.T, pool *pgxpool.Pool, table string, typ reflect.Type, children []child,
	spare []string) []string {
	t.Helper()
	// A numeric column's type includes its precision and scale, which a
	// scaled decimal type depends on.
	rows, err := pool.Query(t.Context(), `SELECT column_name,
			CASE WHEN data_type = 'numeric' THEN format('numeric(%s,%s)', numeric_precision, numeric_scale)
				ELSE data_type END,
			is_nullable = 'YES'
		FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1`, table)
	if err != nil {
		t.Fatalf("read %s columns: %v", table, err)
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
			t.Fatalf("scan %s columns: %v", table, err)
		}
		columns[name] = c
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read %s columns: %v", table, err)
	}
	if len(columns) == 0 {
		return []string{"no table " + table}
	}
	var problems []string
	held := map[string]child{}
	for _, c := range children {
		held[c.key] = c
	}
	unseen := maps.Clone(held)
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		for f := range typ.Fields() {
			if f.Anonymous {
				walk(f.Type)
				continue
			}
			key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if c, ok := held[key]; ok {
				delete(unseen, key)
				if want := reflect.SliceOf(c.row); f.Type != want {
					problems = append(problems, fmt.Sprintf("%s.%s: Go %v, want %v", table, key, f.Type, want))
				}
				continue
			}
			c, ok := columns[key]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s has no column %s", table, key))
				continue
			}
			delete(columns, key)
			goType, pointer := f.Type, f.Type.Kind() == reflect.Pointer
			if pointer {
				goType = goType.Elem()
			}
			if pointer != c.nullable {
				problems = append(problems, fmt.Sprintf("%s.%s: Go pointer %t, but the column allows NULL %t", table, key, pointer, c.nullable))
			}
			want := columnType(goType)
			integer := want == "integer type" && (c.kind == "smallint" || c.kind == "integer" || c.kind == "bigint")
			if c.kind != want && !integer {
				problems = append(problems, fmt.Sprintf("%s.%s: Go %v belongs in %s, but the column is %s", table, key, f.Type, want, c.kind))
			}
		}
	}
	walk(typ)
	for key, c := range unseen {
		problems = append(problems, fmt.Sprintf("%v has no field %s for its %s rows", typ, key, c.table))
	}
	for name := range columns {
		if !slices.Contains(spare, name) {
			problems = append(problems, fmt.Sprintf("%s.%s is a column no Go field holds", table, name))
		}
	}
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
		// Lines holds a row type other than its child table's.
		Lines []driftLine `json:"lines"`
		// Plate is a file's digest, but its column is text.
		Plate files.Digest `json:"plate"`
	}
	// driftFile is embedded beside the Fields, as a document's File is.
	driftFile struct {
		// Size lacks a scaled decimal's methods.
		Size driftCount `json:"size"`
	}
	driftLine struct {
		// Quantity is a plain integer, which loses its scale, and a value,
		// but its column is a nullable numeric.
		Quantity int64 `json:"quantity"`
		// CostCents is a quantity, but its column holds cents.
		CostCents *workrecord.Quantity `json:"cost_cents"`
		// Unit lacks a scaled decimal's methods, and its column is text.
		Unit driftCount `json:"unit"`
	}
	// driftCount is a named integer, as a scaled decimal is, without its
	// methods.
	driftCount int64

	drift struct {
		ID int64 `json:"id"`
		driftFields
		driftFile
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
	r := record{stored: reflect.TypeFor[drift](), fields: reflect.TypeFor[driftFields](), table: "vehicles",
		children: []child{
			{key: "lines", table: "work_record_lines", parent: "work_record_id", row: reflect.TypeFor[workrecord.Line]()},
			{key: "jobs", table: "nowhere", parent: "drift_id", row: reflect.TypeFor[driftLine]()},
		}}
	types := strings.Join(typeProblems(r), "\n")
	for _, want := range []string{
		"repeats a JSON key", "implements fmt.Stringer",
		"want its Fields' keys and [id import_source created_at updated_at]",
		"store_test.driftLine.Unit is a store_test.driftCount, which decimals doesn't list",
		"store_test.driftFile.Size is a store_test.driftCount, which decimals doesn't list",
		"store_test.driftCount doesn't implement driver.Valuer", "*store_test.driftCount doesn't implement sql.Scanner",
	} {
		if !strings.Contains(types, want) {
			t.Errorf("typeProblems() = %q, want one about %q", types, want)
		}
	}
	schema := strings.Join(schemaProblems(t, dbtest.NewPool(t), r), "\n")
	for _, want := range []string{
		"vehicles.name: Go pointer true, but the column allows NULL false",
		"vehicles.make: Go int belongs in integer type, but the column is text",
		"vehicles.plate: Go files.Digest belongs in bytea, but the column is text",
		"vehicles has no column nothing",
		"vehicles.vin is a column no Go field holds",
		"vehicles.lines: Go []store_test.driftLine, want []workrecord.Line",
		"store_test.drift has no field jobs for its nowhere rows",
		"no table nowhere",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("schemaProblems() =\n%s\nwant %q", schema, want)
		}
	}
	lines := strings.Join(tableProblems(t, dbtest.NewPool(t), "work_record_lines", reflect.TypeFor[driftLine](), nil,
		[]string{"id", "work_record_id"}), "\n")
	for _, want := range []string{
		"work_record_lines.quantity: Go pointer false, but the column allows NULL true",
		"work_record_lines.quantity: Go int64 belongs in integer type, but the column is numeric(10,3)",
		"work_record_lines.cost_cents: Go *workrecord.Quantity belongs in numeric(10,3), but the column is bigint",
		"work_record_lines.unit: Go store_test.driftCount belongs in integer type, but the column is text",
		"work_record_lines.job is a column no Go field holds",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("tableProblems() =\n%s\nwant %q", lines, want)
		}
	}
	if strings.Contains(lines, "work_record_lines.id ") || strings.Contains(lines, "work_record_id is a column") {
		t.Errorf("tableProblems() =\n%s\nwant no problem with the spare columns", lines)
	}
}
