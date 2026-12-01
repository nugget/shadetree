package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/decimal"
)

// ErrReadOnly is returned, unwrapped, by the methods that replace or delete
// vehicles and work records, for a row an importer wrote: such rows change
// only through their importer until its cutover. Test for it with
// [errors.Is].
var ErrReadOnly = errors.New("imported record is read-only")

// ValidationError reports input to a write method that breaks a rule. Write
// methods return it as a *ValidationError, which [errors.As] finds.
type ValidationError struct {
	// Field names the input field in the API's JSON terms, such as
	// "occurred_on" or "lines[2].kind".
	Field string
	// Problem says what is wrong without repeating the value, so the error
	// is safe to return to a client and to log.
	Problem string
}

// Error returns the field and the problem, as "odometer: must not be negative".
func (e *ValidationError) Error() string { return e.Field + ": " + e.Problem }

// Work record and line enumerations, which Go validates rather than the
// database.
var (
	workStatuses = []string{"planned", "in_progress", "done"}
	workKinds    = []string{"service", "repair", "upgrade", "inspection", "expense", "baseline"}
	lineKinds    = []string{"part", "labor", "fee", "tax", "discount", "other"}
)

// Input limits. Text limits count characters, not bytes.
const (
	maxShortText = 500
	maxNotes     = 20000
	maxLines     = 1000
	// quantityScale is the decimal places of work_record_lines.quantity,
	// numeric(10, 3), which holds values below 10^7.
	quantityScale = 3
	maxQuantity   = 10_000_000*1000 - 1
	// earliestYear rejects dates such as 0204-03-01, a likely typo, while
	// allowing paperwork for historic vehicles.
	earliestYear = 1900
)

// WorkRecord is a visit to the shop or the driveway, or a purchase such as a
// parts order, with the lines it charged. One record holds one invoice. Its
// JSON form, with snake_case keys, is what change events record.
type WorkRecord struct {
	// ID is the record's database identity.
	ID int64 `json:"id"`
	// VehicleID is the vehicle the work was done on.
	VehicleID int64 `json:"vehicle_id"`
	// Status is "planned", "in_progress", or "done". Only done records count
	// toward maintenance schedules.
	Status string `json:"status"`
	// Kind is "service", "repair", "upgrade", "inspection", "expense", or
	// "baseline", for work known only secondhand.
	Kind string `json:"kind"`
	// OccurredOn is the calendar day as YYYY-MM-DD, or empty when unknown,
	// as it may be for planned work. It is a date, not an instant, so it
	// never shifts with a timezone.
	OccurredOn string `json:"occurred_on"`
	// Odometer is a reading in whole units of the vehicle's DistanceUnit, or
	// nil when unknown.
	Odometer *int64 `json:"odometer"`
	// Description, Vendor, InvoiceNumber, and Notes are free text, empty
	// when unrecorded. InvoiceNumber is the shop's invoice or repair order
	// number.
	Description   string `json:"description"`
	Vendor        string `json:"vendor"`
	InvoiceNumber string `json:"invoice_number"`
	// CostCents is the total paid in cents, tax included, or nil when
	// unknown. Lines are detail and need not add up to it.
	CostCents *int64 `json:"cost_cents"`
	Notes     string `json:"notes"`
	// Details is a JSON object holding what else the paperwork says while
	// its shape settles, such as the shop's jobs with their own totals. It
	// is never empty: a record without details has {}.
	Details json.RawMessage `json:"details"`
	// Lines are the parts, labor, fees, taxes, and discounts it charged, in
	// the order they were given. It is empty, not nil, when there are none.
	Lines []WorkRecordLine `json:"lines"`
	// ImportSource names the importer and source row of an imported record,
	// and is empty for one entered in Shadetree.
	ImportSource string `json:"import_source,omitempty"`
	// CreatedAt and UpdatedAt are when the record was created and last
	// changed.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// WorkRecordLine is one thing a work record used or charged.
type WorkRecordLine struct {
	// Kind is "part", "labor", "fee", "tax", "discount", or "other".
	Kind string `json:"kind"`
	// Description, PartNumber, and Unit are free text, empty when
	// unrecorded.
	Description string `json:"description"`
	PartNumber  string `json:"part_number"`
	// Quantity is a non-negative decimal with at most three places, such as
	// "1.5", or empty when unknown. It is read back without trailing zeros.
	Quantity string `json:"quantity"`
	Unit     string `json:"unit"`
	// CostCents is the line's charge in cents, negative for a discount or a
	// credit, or nil when unknown.
	CostCents *int64 `json:"cost_cents"`
	// Job is the shop's label for the job the line belongs to, such as "B"
	// on a repair order that letters its jobs, or empty.
	Job string `json:"job"`
}

// WorkRecordInput is a work record as a client writes it. The zero value of
// a field means unrecorded, except as noted.
type WorkRecordInput struct {
	// VehicleID must name a vehicle that has not been deleted.
	VehicleID int64
	// Status defaults to "done" and Kind to "service" when empty.
	Status string
	Kind   string
	// OccurredOn is YYYY-MM-DD with a year from 1900 on, and is required
	// when Status is "done".
	OccurredOn string
	// Odometer, when not nil, is from 0 to 2147483647.
	Odometer *int64
	// Description, Vendor, InvoiceNumber, and each line's text fields are
	// trimmed of surrounding white space and hold at most 500 characters
	// with no control characters. Notes hold at most 20000 characters and
	// may contain line breaks and tabs.
	Description   string
	Vendor        string
	InvoiceNumber string
	// CostCents, when not nil, must not be negative.
	CostCents *int64
	Notes     string
	// Details must be a JSON object, or empty for {}, that PostgreSQL can
	// store as jsonb: its text holds no NUL characters (\u0000), unpaired
	// surrogates, or invalid UTF-8, and its numbers are within the range of
	// PostgreSQL's numeric type.
	Details json.RawMessage
	// Lines holds at most 1000 lines. A line's Kind defaults to "part".
	Lines []WorkRecordLine
}

// WorkRecords returns the work records that have not been deleted, with
// their lines: every vehicle's when vehicleID is 0, and otherwise that
// vehicle's alone, which is empty for an unknown vehicle. Records without a
// date come first, then the most recent; a tie goes to the newer record.
// Records and lines come from one snapshot, so a change that commits during
// the read is either wholly in the result or wholly absent.
func (s *Store) WorkRecords(ctx context.Context, vehicleID int64) ([]WorkRecord, error) {
	query := `SELECT ` + workRecordColumns + ` FROM work_records WHERE deleted_at IS NULL`
	var args []any
	if vehicleID != 0 {
		query += ` AND vehicle_id = $1`
		args = append(args, vehicleID)
	}
	var records []WorkRecord
	err := s.inTx(ctx, snapshot, func(tx pgx.Tx) error {
		var err error
		records, err = readWorkRecords(ctx, tx, query+` ORDER BY occurred_on DESC NULLS FIRST, id DESC`, args...)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list work records: %w", err)
	}
	return records, nil
}

// WorkRecord returns the work record with the given ID and its lines, read
// from one snapshot as [Store.WorkRecords] reads them. It returns
// [ErrNotFound] if no such record exists or it has been deleted, and a
// wrapped error if the query fails.
func (s *Store) WorkRecord(ctx context.Context, id int64) (WorkRecord, error) {
	var record WorkRecord
	err := s.inTx(ctx, snapshot, func(tx pgx.Tx) error {
		var err error
		record, err = readWorkRecord(ctx, tx, id)
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return WorkRecord{}, fmt.Errorf("read work record %d: %w", id, err)
	}
	return record, err
}

// CreateWorkRecord validates in and saves it as a new record, with actor as
// the user who created it, and records a "work_record_created" event. An
// actor of 0 records no user. It returns the record as saved. Invalid input,
// including a vehicle that does not exist, returns a *[ValidationError] and
// changes nothing.
func (s *Store) CreateWorkRecord(ctx context.Context, actor int64, in WorkRecordInput) (WorkRecord, error) {
	if err := in.normalize(); err != nil {
		return WorkRecord{}, err
	}
	var created WorkRecord
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireVehicle(ctx, tx, in.VehicleID); err != nil {
			return err
		}
		if err := checkDetails(ctx, tx, in.Details); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO work_records (vehicle_id, status, kind, occurred_on, odometer,
				description, vendor, invoice_number, cost_cents, notes, details, created_by, updated_by)
			VALUES ($1, $2, $3, NULLIF($4, '')::date, $5, $6, $7, $8, $9, $10, $11::jsonb, NULLIF($12::bigint, 0), NULLIF($12::bigint, 0))
			RETURNING id`, in.VehicleID, in.Status, in.Kind, in.OccurredOn, in.Odometer, in.Description, in.Vendor,
			in.InvoiceNumber, in.CostCents, in.Notes, string(in.Details), actor).Scan(&id); err != nil {
			return fmt.Errorf("create work record: %w", database.Redact(err))
		}
		after, err := saveLines(ctx, tx, id, in.Lines)
		if err != nil {
			return err
		}
		created = after
		return writeEvent(ctx, tx, actor, "work_records", id, "work_record_created", nil, after)
	})
	if err != nil {
		return WorkRecord{}, err
	}
	return created, nil
}

// ReplaceWorkRecord validates in and makes it the whole of record id,
// replacing its lines, with actor as the user who changed it, and records a
// "work_record_updated" event holding the record before and after. An actor
// of 0 records no user. It returns the record as saved. It returns
// [ErrNotFound] for a record that does not exist or has been deleted,
// [ErrReadOnly] for an imported one, and a *[ValidationError] for invalid
// input; each changes nothing.
func (s *Store) ReplaceWorkRecord(ctx context.Context, actor, id int64, in WorkRecordInput) (WorkRecord, error) {
	if err := in.normalize(); err != nil {
		return WorkRecord{}, err
	}
	var replaced WorkRecord
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockWorkRecord(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireVehicle(ctx, tx, in.VehicleID); err != nil {
			return err
		}
		if err := checkDetails(ctx, tx, in.Details); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_records SET vehicle_id = $2, status = $3, kind = $4,
				occurred_on = NULLIF($5, '')::date, odometer = $6, description = $7, vendor = $8, invoice_number = $9,
				cost_cents = $10, notes = $11, details = $12::jsonb, updated_by = NULLIF($13::bigint, 0), updated_at = now()
			WHERE id = $1`, id, in.VehicleID, in.Status, in.Kind, in.OccurredOn, in.Odometer, in.Description,
			in.Vendor, in.InvoiceNumber, in.CostCents, in.Notes, string(in.Details), actor); err != nil {
			return fmt.Errorf("update work record %d: %w", id, database.Redact(err))
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_record_lines WHERE work_record_id = $1`, id); err != nil {
			return fmt.Errorf("replace work record %d lines: %w", id, database.Redact(err))
		}
		after, err := saveLines(ctx, tx, id, in.Lines)
		if err != nil {
			return err
		}
		replaced = after
		return writeEvent(ctx, tx, actor, "work_records", id, "work_record_updated", before, after)
	})
	if err != nil {
		return WorkRecord{}, err
	}
	return replaced, nil
}

// DeleteWorkRecord marks record id deleted, with actor as the user who
// deleted it, and records a "work_record_deleted" event holding the record
// as it was. An actor of 0 records no user. The row stays in the database,
// and the record no longer counts toward schedules. It returns [ErrNotFound]
// for a record that does not exist or is already deleted, and [ErrReadOnly]
// for an imported one; each changes nothing.
func (s *Store) DeleteWorkRecord(ctx context.Context, actor, id int64) error {
	return s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockWorkRecord(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_records SET deleted_at = now(), updated_at = now(),
				updated_by = NULLIF($2::bigint, 0) WHERE id = $1`, id, actor); err != nil {
			return fmt.Errorf("delete work record %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "work_records", id, "work_record_deleted", before, nil)
	})
}

// snapshot is for reads that span statements, such as a record and then its
// lines. At READ COMMITTED, PostgreSQL's default, each statement sees what
// has committed when it starts, so a write committing between the two would
// pair one version's fields with another's lines. At REPEATABLE READ every
// statement sees the snapshot the first one took.
var snapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// inTx runs fn in a transaction with opts, as [pgx.BeginTxFunc] does. Only
// beginning the transaction can open a connection, so redacting its error
// here covers every connection failure the methods using it can see. fn's
// own errors carry their context and pass through unchanged.
func (s *Store) inTx(ctx context.Context, opts pgx.TxOptions, fn func(pgx.Tx) error) error {
	return database.Redact(pgx.BeginTxFunc(ctx, s.db, opts, fn))
}

// querier runs a query; *pgxpool.Pool and pgx.Tx satisfy it.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// workRecordColumns are the columns scanWorkRecord reads, in its order.
const workRecordColumns = `id, vehicle_id, status, kind, coalesce(to_char(occurred_on, 'YYYY-MM-DD'), ''), odometer,
	description, vendor, invoice_number, cost_cents, notes, details, coalesce(import_source, ''), created_at, updated_at`

func scanWorkRecord(row pgx.CollectableRow) (WorkRecord, error) {
	var w WorkRecord
	err := row.Scan(&w.ID, &w.VehicleID, &w.Status, &w.Kind, &w.OccurredOn, &w.Odometer, &w.Description, &w.Vendor,
		&w.InvoiceNumber, &w.CostCents, &w.Notes, &w.Details, &w.ImportSource, &w.CreatedAt, &w.UpdatedAt)
	return w, err
}

// readWorkRecords runs query, which selects workRecordColumns, and attaches
// each record's lines. Its errors are redacted and carry no context of their
// own.
func readWorkRecords(ctx context.Context, q querier, query string, args ...any) ([]WorkRecord, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, database.Redact(err)
	}
	records, err := pgx.CollectRows(rows, scanWorkRecord)
	if err != nil {
		return nil, database.Redact(err)
	}
	if len(records) == 0 {
		return []WorkRecord{}, nil
	}
	ids := make([]int64, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	rows, err = q.Query(ctx, `SELECT work_record_id, kind, description, part_number, (quantity * 1000)::bigint,
			coalesce(unit, ''), cost_cents, job
		FROM work_record_lines WHERE work_record_id = ANY($1) ORDER BY work_record_id, id`, ids)
	if err != nil {
		return nil, database.Redact(err)
	}
	type lineRow struct {
		recordID int64
		line     WorkRecordLine
	}
	lineRows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (lineRow, error) {
		var r lineRow
		var quantity *int64
		err := row.Scan(&r.recordID, &r.line.Kind, &r.line.Description, &r.line.PartNumber, &quantity,
			&r.line.Unit, &r.line.CostCents, &r.line.Job)
		if quantity != nil {
			r.line.Quantity = formatQuantity(*quantity)
		}
		return r, err
	})
	if err != nil {
		return nil, database.Redact(err)
	}
	lines := map[int64][]WorkRecordLine{}
	for _, r := range lineRows {
		lines[r.recordID] = append(lines[r.recordID], r.line)
	}
	for i := range records {
		records[i].Lines = lines[records[i].ID]
		if records[i].Lines == nil {
			records[i].Lines = []WorkRecordLine{}
		}
	}
	return records, nil
}

// readWorkRecord returns record id, or [ErrNotFound] when it does not exist
// or has been deleted.
func readWorkRecord(ctx context.Context, q querier, id int64) (WorkRecord, error) {
	records, err := readWorkRecords(ctx, q, `SELECT `+workRecordColumns+` FROM work_records
		WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return WorkRecord{}, err
	}
	if len(records) == 0 {
		return WorkRecord{}, ErrNotFound
	}
	return records[0], nil
}

// lockWorkRecord locks record id for the rest of tx and returns it as it is
// now. It returns [ErrNotFound] for a record that does not exist or has been
// deleted, and [ErrReadOnly] for an imported one.
func lockWorkRecord(ctx context.Context, tx pgx.Tx, id int64) (WorkRecord, error) {
	var imported bool
	err := tx.QueryRow(ctx, `SELECT import_source IS NOT NULL FROM work_records
		WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&imported)
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkRecord{}, ErrNotFound
	}
	if err != nil {
		return WorkRecord{}, fmt.Errorf("lock work record %d: %w", id, database.Redact(err))
	}
	if imported {
		return WorkRecord{}, ErrReadOnly
	}
	record, err := readWorkRecord(ctx, tx, id)
	if err != nil {
		return WorkRecord{}, fmt.Errorf("read work record %d: %w", id, err)
	}
	return record, nil
}

// checkDetails has PostgreSQL parse details as jsonb, which refuses some JSON
// that Go accepts: a NUL character (\u0000), an unpaired surrogate, invalid
// UTF-8, or a number beyond the range of PostgreSQL's numeric type. It returns
// a *ValidationError for any such data exception, SQLSTATE class 22, so the
// write never sees it. A refusal aborts tx, so return it without running
// anything else there.
func checkDetails(ctx context.Context, tx pgx.Tx, details json.RawMessage) error {
	_, err := tx.Exec(ctx, `SELECT $1::jsonb`, string(details))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
		return &ValidationError{Field: "details",
			Problem: "must not contain NUL characters, unpaired surrogates, invalid UTF-8, or numbers beyond PostgreSQL's numeric range"}
	}
	if err != nil {
		return fmt.Errorf("check details: %w", database.Redact(err))
	}
	return nil
}

// requireVehicle returns a *ValidationError unless vehicle id exists and has
// not been deleted.
func requireVehicle(ctx context.Context, tx pgx.Tx, id int64) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vehicles WHERE id = $1 AND deleted_at IS NULL)`,
		id).Scan(&exists); err != nil {
		return fmt.Errorf("check vehicle %d: %w", id, database.Redact(err))
	}
	if !exists {
		return &ValidationError{Field: "vehicle_id", Problem: "no such vehicle"}
	}
	return nil
}

// saveLines inserts lines, in order, for record id, and returns the record
// as it now reads.
func saveLines(ctx context.Context, tx pgx.Tx, id int64, lines []WorkRecordLine) (WorkRecord, error) {
	for i, l := range lines {
		var quantity *int64
		if l.Quantity != "" {
			// normalize has already parsed it, so this cannot fail.
			scaled, err := decimal.ParseScaled(l.Quantity, quantityScale)
			if err != nil {
				return WorkRecord{}, fmt.Errorf("work record %d line %d quantity: %w", id, i, err)
			}
			quantity = &scaled
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_record_lines (work_record_id, kind, description, part_number,
				quantity, unit, cost_cents, job)
			VALUES ($1, $2, $3, $4, $5::numeric / 1000, NULLIF($6, ''), $7, $8)`,
			id, l.Kind, l.Description, l.PartNumber, quantity, l.Unit, l.CostCents, l.Job); err != nil {
			return WorkRecord{}, fmt.Errorf("save work record %d line %d: %w", id, i, database.Redact(err))
		}
	}
	record, err := readWorkRecord(ctx, tx, id)
	if err != nil {
		return WorkRecord{}, fmt.Errorf("read work record %d: %w", id, err)
	}
	return record, nil
}

// writeEvent records action by actor on row id of table entity, with the row
// before and after it. A nil side is left out, so pass nil itself, never a
// typed nil pointer.
func writeEvent(ctx context.Context, tx pgx.Tx, actor int64, entity string, id int64, action string, before, after any) error {
	data := map[string]any{}
	if before != nil {
		data["before"] = before
	}
	if after != nil {
		data["after"] = after
	}
	if _, err := tx.Exec(ctx, `INSERT INTO events (user_id, entity_type, entity_id, action, data)
		VALUES (NULLIF($1::bigint, 0), $2, $3, $4, $5)`, actor, entity, id, action, data); err != nil {
		return fmt.Errorf("record %s event: %w", action, database.Redact(err))
	}
	return nil
}

// normalize applies in's defaults, trims its text, and checks every rule in
// [WorkRecordInput]'s documentation except that its vehicle exists. It
// returns the first problem as a *ValidationError.
func (in *WorkRecordInput) normalize() error {
	if in.VehicleID <= 0 {
		return &ValidationError{Field: "vehicle_id", Problem: "is required"}
	}
	in.Status = cmp.Or(in.Status, "done")
	if !slices.Contains(workStatuses, in.Status) {
		return &ValidationError{Field: "status", Problem: "must be one of " + strings.Join(workStatuses, ", ")}
	}
	in.Kind = cmp.Or(in.Kind, "service")
	if !slices.Contains(workKinds, in.Kind) {
		return &ValidationError{Field: "kind", Problem: "must be one of " + strings.Join(workKinds, ", ")}
	}
	if err := checkDate("occurred_on", in.OccurredOn); err != nil {
		return err
	}
	if in.OccurredOn == "" && in.Status == "done" {
		return &ValidationError{Field: "occurred_on", Problem: "is required when status is done"}
	}
	if in.Odometer != nil && (*in.Odometer < 0 || *in.Odometer > math.MaxInt32) {
		return &ValidationError{Field: "odometer", Problem: fmt.Sprintf("must be from 0 to %d", math.MaxInt32)}
	}
	if in.CostCents != nil && *in.CostCents < 0 {
		return &ValidationError{Field: "cost_cents", Problem: "must not be negative"}
	}
	for _, f := range []struct {
		name string
		text *string
	}{{"description", &in.Description}, {"vendor", &in.Vendor}, {"invoice_number", &in.InvoiceNumber}} {
		if err := checkShortText(f.name, f.text); err != nil {
			return err
		}
	}
	if err := checkNotes(in.Notes); err != nil {
		return err
	}
	if err := normalizeDetails(&in.Details); err != nil {
		return err
	}
	if len(in.Lines) > maxLines {
		return &ValidationError{Field: "lines", Problem: fmt.Sprintf("must hold at most %d lines", maxLines)}
	}
	// The lines are normalized in a copy, so the caller's slice is left as
	// it was.
	in.Lines = append([]WorkRecordLine{}, in.Lines...)
	for i := range in.Lines {
		if err := in.Lines[i].normalize(fmt.Sprintf("lines[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

// normalize applies a line's defaults, trims its text, and checks it; field
// prefixes the names in its errors.
func (l *WorkRecordLine) normalize(field string) error {
	l.Kind = cmp.Or(l.Kind, "part")
	if !slices.Contains(lineKinds, l.Kind) {
		return &ValidationError{Field: field + ".kind", Problem: "must be one of " + strings.Join(lineKinds, ", ")}
	}
	for _, f := range []struct {
		name string
		text *string
	}{{"description", &l.Description}, {"part_number", &l.PartNumber}, {"unit", &l.Unit}, {"job", &l.Job}} {
		if err := checkShortText(field+"."+f.name, f.text); err != nil {
			return err
		}
	}
	if l.Quantity == "" {
		return nil
	}
	_, fraction, _ := strings.Cut(l.Quantity, ".")
	scaled, err := decimal.ParseScaled(l.Quantity, quantityScale)
	if err != nil || len(fraction) > quantityScale || scaled > maxQuantity {
		return &ValidationError{Field: field + ".quantity",
			Problem: "must be a non-negative decimal below 10000000 with at most 3 places"}
	}
	l.Quantity = formatQuantity(scaled)
	return nil
}

// checkDate requires text to be empty or a YYYY-MM-DD date from earliestYear
// on.
func checkDate(field, text string) error {
	if text == "" {
		return nil
	}
	day, err := time.Parse(time.DateOnly, text)
	if err != nil || day.Year() < earliestYear {
		return &ValidationError{Field: field, Problem: fmt.Sprintf("must be a date as YYYY-MM-DD from %d on", earliestYear)}
	}
	return nil
}

// checkShortText trims *text and requires it to be at most maxShortText
// characters of valid text without control characters.
func checkShortText(field string, text *string) error {
	*text = strings.TrimSpace(*text)
	if !utf8.ValidString(*text) || utf8.RuneCountInString(*text) > maxShortText {
		return &ValidationError{Field: field, Problem: fmt.Sprintf("must be at most %d characters of valid text", maxShortText)}
	}
	if strings.ContainsFunc(*text, unicode.IsControl) {
		return &ValidationError{Field: field, Problem: "must not contain control characters"}
	}
	return nil
}

// checkNotes requires notes to be at most maxNotes characters of valid text
// whose only control characters are line breaks and tabs.
func checkNotes(notes string) error {
	if !utf8.ValidString(notes) || utf8.RuneCountInString(notes) > maxNotes {
		return &ValidationError{Field: "notes", Problem: fmt.Sprintf("must be at most %d characters of valid text", maxNotes)}
	}
	if strings.ContainsFunc(notes, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
		return &ValidationError{Field: "notes", Problem: "must not contain control characters other than line breaks and tabs"}
	}
	return nil
}

// normalizeDetails sets empty details to {} and requires anything else to be
// a JSON object.
func normalizeDetails(details *json.RawMessage) error {
	trimmed := strings.TrimSpace(string(*details))
	if trimmed == "" {
		*details = json.RawMessage("{}")
		return nil
	}
	if !json.Valid([]byte(trimmed)) || trimmed[0] != '{' {
		return &ValidationError{Field: "details", Problem: "must be a JSON object"}
	}
	*details = json.RawMessage(trimmed)
	return nil
}

// formatQuantity writes a quantity scaled by 10^quantityScale as decimal text
// without trailing zeros, such as "1.5" or "2".
func formatQuantity(scaled int64) string {
	text := decimal.FormatScaled(scaled, quantityScale)
	text = strings.TrimRight(text, "0")
	return strings.TrimSuffix(text, ".")
}
