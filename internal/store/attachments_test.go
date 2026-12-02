package store_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/workrecord"
)

// seedOwners adds the work record fixtures, then a work record and a
// registration on vehicle 1, all synthetic, and returns the user's ID and
// the two records' IDs.
func seedOwners(t *testing.T, pool *pgxpool.Pool) (user, record, registration int64) {
	t.Helper()
	user = seedWorkRecordFixtures(t, pool)
	created, err := store.New(pool).CreateWorkRecord(t.Context(), user,
		workrecord.Fields{VehicleID: 1, OccurredOn: day("2024-02-13"), InvoiceNumber: "1234"})
	if err != nil {
		t.Fatalf("CreateWorkRecord() error = %v", err)
	}
	if err := pool.QueryRow(t.Context(), `INSERT INTO registrations (vehicle_id, jurisdiction, issued_on)
		VALUES (1, 'US-TX', '2024-01-30') RETURNING id`).Scan(&registration); err != nil {
		t.Fatalf("seed registration: %v", err)
	}
	return user, created.ID, registration
}

// pdfFile is what a caller measured from a synthetic PDF.
var pdfFile = attachment.File{ContentType: document.PDF, ByteSize: 1234}

func TestAttachmentLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	alice, record, registration := seedOwners(t, pool)
	s := store.New(pool)
	if none, err := s.Attachments(ctx, "", 0); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("Attachments() with none = %#v, %v; want an empty slice", none, err)
	}

	invoice := attachment.Fields{OwnerType: attachment.OwnerWorkRecord, OwnerID: record,
		FileSHA256: digestOf("synthetic invoice"), Title: "  Repair order 1234  ", Notes: "Both pages",
		PaperlessID: ptr(int64(18))}
	first, err := s.CreateAttachment(ctx, alice, invoice, pdfFile)
	if err != nil {
		t.Fatalf("CreateAttachment() error = %v", err)
	}
	invoice.Title = "Repair order 1234"
	if first.ID == 0 || !reflect.DeepEqual(first.Fields, invoice) || first.File != pdfFile || first.CreatedAt.IsZero() ||
		first.CreatedAt.Location() != time.UTC || !first.UpdatedAt.Equal(first.CreatedAt) {
		t.Fatalf("CreateAttachment() = %+v", first)
	}
	// One file on three records: the same scan on the vehicle and on the
	// registration too.
	onVehicle := invoice
	onVehicle.OwnerType, onVehicle.OwnerID = attachment.OwnerVehicle, 1
	second, err := s.CreateAttachment(ctx, alice, onVehicle, pdfFile)
	if err != nil {
		t.Fatalf("CreateAttachment(on a vehicle) error = %v", err)
	}
	onRegistration := invoice
	onRegistration.OwnerType, onRegistration.OwnerID, onRegistration.PaperlessID = attachment.OwnerRegistration,
		registration, nil
	third, err := s.CreateAttachment(ctx, 0, onRegistration, pdfFile)
	if err != nil {
		t.Fatalf("CreateAttachment(on a registration) error = %v", err)
	}

	for _, list := range []struct {
		ownerType attachment.OwnerType
		ownerID   int64
		want      []attachment.Attachment
	}{
		{"", 0, []attachment.Attachment{first, second, third}},
		{attachment.OwnerWorkRecord, record, []attachment.Attachment{first}},
		{attachment.OwnerVehicle, 1, []attachment.Attachment{second}},
		{attachment.OwnerVehicle, 2, []attachment.Attachment{}},
		{attachment.OwnerRegistration, 1 + registration, []attachment.Attachment{}},
	} {
		got, err := s.Attachments(ctx, list.ownerType, list.ownerID)
		if err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, list.want)) {
			t.Errorf("Attachments(%q, %d) = %+v, %v; want %+v", list.ownerType, list.ownerID, got, err, list.want)
		}
	}

	// A replace may move an attachment to another record.
	moved := invoice
	moved.OwnerType, moved.OwnerID, moved.Title, moved.PaperlessID = attachment.OwnerVehicle, 2, "Moved", nil
	replaced, err := s.ReplaceAttachment(ctx, alice, first.ID, moved, attachment.File{ContentType: document.PDF,
		ByteSize: 99})
	if err != nil || replaced.ID != first.ID || !reflect.DeepEqual(replaced.Fields, moved) || replaced.ByteSize != 99 ||
		!replaced.CreatedAt.Equal(first.CreatedAt) || !replaced.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("ReplaceAttachment() = %+v, %v", replaced, err)
	}
	if got, err := s.Attachment(ctx, first.ID); err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, replaced)) {
		t.Fatalf("Attachment() after a replace = %+v, %v; want %+v", got, err, replaced)
	}

	if err := s.DeleteAttachment(ctx, alice, second.ID); err != nil {
		t.Fatalf("DeleteAttachment() error = %v", err)
	}
	if _, err := s.Attachment(ctx, second.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Attachment() of a deleted attachment error = %v, want ErrNotFound", err)
	}
	if got, err := s.Attachments(ctx, attachment.OwnerVehicle, 1); err != nil || len(got) != 0 {
		t.Errorf("Attachments() of the vehicle after its delete = %+v, %v; want none", got, err)
	}
	for _, again := range []error{
		s.DeleteAttachment(ctx, alice, second.ID),
		func() error { _, err := s.ReplaceAttachment(ctx, alice, second.ID, onVehicle, pdfFile); return err }(),
	} {
		if !errors.Is(again, store.ErrNotFound) {
			t.Errorf("a write to a deleted attachment error = %v, want ErrNotFound", again)
		}
	}

	// Each change wrote an event holding the attachment as the API shows it.
	for _, want := range []struct {
		id      int64
		actions []string
		before  []any
		after   []any
	}{
		{first.ID, []string{"attachment_created", "attachment_updated"}, []any{nil, first}, []any{first, replaced}},
		{second.ID, []string{"attachment_created", "attachment_deleted"}, []any{nil, second}, []any{second, nil}},
		{third.ID, []string{"attachment_created"}, []any{nil}, []any{third}},
	} {
		got := events(t, pool, "attachments", want.id)
		if len(got) != len(want.actions) {
			t.Fatalf("events of attachment %d = %+v, want %v", want.id, got, want.actions)
		}
		for i, e := range got {
			if e.Action != want.actions[i] || !sameSide(t, e.Data["before"], want.before[i]) ||
				!sameSide(t, e.Data["after"], want.after[i]) {
				t.Errorf("event %d of attachment %d = %s %s", i, want.id, e.Action, e.Data)
			}
		}
	}
	if got := events(t, pool, "attachments", third.ID); got[0].UserID != nil {
		t.Errorf("event by no user names user %d", *got[0].UserID)
	}
}

// sameSide reports whether one side of an event's data holds record, or is
// absent when record is nil.
func sameSide(t *testing.T, side []byte, record any) bool {
	t.Helper()
	if record == nil {
		return side == nil
	}
	return side != nil && sameJSON(t, side, recordJSON(t, record))
}

func TestAttachmentRefusals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	alice, record, _ := seedOwners(t, pool)
	s := store.New(pool)
	good := attachment.Fields{OwnerType: attachment.OwnerWorkRecord, OwnerID: record,
		FileSHA256: digestOf("synthetic invoice")}
	tests := []struct {
		name   string
		change func(*attachment.Fields, *attachment.File)
		field  string
	}{
		{"no owner type", func(f *attachment.Fields, _ *attachment.File) { f.OwnerType = "" }, "owner_type"},
		{"an owner type of no record", func(f *attachment.Fields, _ *attachment.File) { f.OwnerType = "fuel_logs" },
			"owner_type"},
		{"no owner", func(f *attachment.Fields, _ *attachment.File) { f.OwnerID = 0 }, "owner_id"},
		{"a missing vehicle", func(f *attachment.Fields, _ *attachment.File) {
			f.OwnerType, f.OwnerID = attachment.OwnerVehicle, 99
		}, "owner_id"},
		{"a deleted vehicle", func(f *attachment.Fields, _ *attachment.File) {
			f.OwnerType, f.OwnerID = attachment.OwnerVehicle, 3
		}, "owner_id"},
		{"no file", func(f *attachment.Fields, _ *attachment.File) { f.FileSHA256 = [32]byte{} }, "file_sha256"},
		{"a long title", func(f *attachment.Fields, _ *attachment.File) {
			f.Title = strings.Repeat("x", check.MaxShortText+1)
		}, "title"},
		{"a control character in the notes", func(f *attachment.Fields, _ *attachment.File) { f.Notes = "a\x00b" },
			"notes"},
		{"a paperless ID of zero", func(f *attachment.Fields, _ *attachment.File) { f.PaperlessID = ptr(int64(0)) },
			"paperless_id"},
		{"a type that can't be attached", func(_ *attachment.Fields, file *attachment.File) {
			file.ContentType = "text/plain; charset=utf-8"
		}, "content_type"},
		{"an empty file", func(_ *attachment.Fields, file *attachment.File) { file.ByteSize = 0 }, "byte_size"},
		{"a file past the limit", func(_ *attachment.Fields, file *attachment.File) {
			file.ByteSize = attachment.MaxBytes + 1
		}, "byte_size"},
	}
	// Every kind of owner is checked, so a kind without its query fails
	// here rather than taking attachments for records that don't exist.
	for _, ownerType := range attachment.OwnerTypes() {
		tests = append(tests, struct {
			name   string
			change func(*attachment.Fields, *attachment.File)
			field  string
		}{"a missing " + string(ownerType) + " row", func(f *attachment.Fields, _ *attachment.File) {
			f.OwnerType, f.OwnerID = ownerType, 9999
		}, "owner_id"})
	}
	for _, test := range tests {
		f, file := good, pdfFile
		test.change(&f, &file)
		_, err := s.CreateAttachment(ctx, alice, f, file)
		var invalid *check.Error
		if !errors.As(err, &invalid) || invalid.Field != test.field {
			t.Errorf("CreateAttachment() with %s error = %v, want a check.Error for %s", test.name, err, test.field)
		}
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM attachments) +
		(SELECT count(*) FROM events WHERE entity_type = 'attachments')`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("after refusals: %d attachment rows and events, %v; want none", rows, err)
	}
	if _, err := s.ReplaceAttachment(ctx, alice, 1, good, pdfFile); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ReplaceAttachment() of a missing attachment error = %v, want ErrNotFound", err)
	}
	if err := s.DeleteAttachment(ctx, alice, 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("DeleteAttachment() of a missing attachment error = %v, want ErrNotFound", err)
	}
}
