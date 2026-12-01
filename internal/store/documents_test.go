package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/store"
)

// digestOf names a synthetic file with content, as a caller that committed
// it to the file store would. The store itself never reads the file store.
func digestOf(content string) files.Digest { return files.Digest(sha256.Sum256([]byte(content))) }

// scanOf is what intake measures from a synthetic PDF holding content.
func scanOf(content string) document.File {
	return document.File{SHA256: digestOf(content), ContentType: document.PDF, ByteSize: int64(len(content))}
}

// documentWrites counts the documents and their events.
func documentWrites(t *testing.T, pool *pgxpool.Pool) (stored, recorded int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM documents),
		(SELECT count(*) FROM events WHERE entity_type = 'documents')`).Scan(&stored, &recorded); err != nil {
		t.Fatalf("count documents: %v", err)
	}
	return stored, recorded
}

func TestDocumentLifecycle(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	ctx := t.Context()
	var user int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('alice') RETURNING id`).Scan(&user); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	s := store.New(pool)
	if none, err := s.Documents(ctx); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("Documents() with none = %#v, %v; want an empty slice", none, err)
	}

	// A scan copied from paperless-ngx with its OCR text, as the scanner
	// records it: by no user.
	text := digestOf("INVOICE 1001\nOil change\n")
	invoice := scanOf("%PDF-1.4\n%synthetic invoice\n%%EOF\n")
	invoice.TextSHA256 = &text
	first, created, err := s.CreateDocument(ctx, 0, document.Fields{PaperlessID: ptr(int64(7))}, invoice)
	if err != nil || !created {
		t.Fatalf("CreateDocument() = %+v, %t, %v; want a new document", first, created, err)
	}
	if first.ID == 0 || first.PaperlessID == nil || *first.PaperlessID != 7 || !reflect.DeepEqual(first.File, invoice) ||
		first.CreatedAt.IsZero() || first.CreatedAt.Location() != time.UTC || !first.UpdatedAt.Equal(first.CreatedAt) {
		t.Fatalf("CreateDocument() = %+v", first)
	}
	// The event holds the document exactly as stored, which names its text
	// by digest and so never copies it.
	if got := events(t, pool, "documents", first.ID); len(got) != 1 || got[0].Action != "document_created" ||
		got[0].UserID != nil || got[0].Data["before"] != nil || !sameJSON(t, got[0].Data["after"], recordJSON(t, first)) {
		t.Errorf("events after create = %+v", got)
	}

	// A photo from anywhere else, without text, taken in by a person.
	photo := document.File{SHA256: digestOf("synthetic photo"), ContentType: document.PNG, ByteSize: 15}
	second, created, err := s.CreateDocument(ctx, user, document.Fields{}, photo)
	if err != nil || !created || second.ID <= first.ID || second.PaperlessID != nil ||
		!reflect.DeepEqual(second.File, photo) {
		t.Fatalf("CreateDocument(photo) = %+v, %t, %v; want a new document", second, created, err)
	}
	if got := events(t, pool, "documents", second.ID); len(got) != 1 || got[0].UserID == nil || *got[0].UserID != user {
		t.Errorf("events after the second create = %+v", got)
	}
	for _, want := range []struct {
		id     int64
		author *int64
	}{{first.ID, nil}, {second.ID, &user}} {
		var createdBy, updatedBy *int64
		err := pool.QueryRow(ctx, `SELECT created_by, updated_by FROM documents WHERE id = $1`, want.id).Scan(
			&createdBy, &updatedBy)
		if err != nil || !reflect.DeepEqual(createdBy, want.author) || !reflect.DeepEqual(updatedBy, want.author) {
			t.Errorf("document %d created_by, updated_by = %v, %v, %v; want %v", want.id, createdBy, updatedBy, err,
				want.author)
		}
	}

	// The invoice's bytes again, under another paperless-ngx ID and with
	// other measurements, change nothing: the first arrival stands.
	again := invoice
	again.ContentType, again.ByteSize, again.TextSHA256 = document.JPEG, 1, nil
	held, created, err := s.CreateDocument(ctx, user, document.Fields{PaperlessID: ptr(int64(8))}, again)
	if err != nil || created || !sameJSON(t, recordJSON(t, held), recordJSON(t, first)) {
		t.Fatalf("CreateDocument() with a held file = %+v, %t, %v; want the first document and false", held, created, err)
	}
	if stored, recorded := documentWrites(t, pool); stored != 2 || recorded != 2 {
		t.Errorf("after a held file: %d documents and %d events, want 2 and 2", stored, recorded)
	}

	all, err := s.Documents(ctx)
	if err != nil || !sameJSON(t, recordJSON(t, all), recordJSON(t, []document.Document{first, second})) {
		t.Fatalf("Documents() = %+v, %v; want the two documents in order", all, err)
	}
}

// TestDocumentsInIDOrder reads documents stored out of ID order, with
// digests that PostgreSQL computed, and checks that a malformed digest fails
// the read rather than naming a file.
func TestDocumentsInIDOrder(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `
		INSERT INTO documents (id, paperless_id, file_sha256, content_type, byte_size, text_sha256)
		OVERRIDING SYSTEM VALUE VALUES
			(3, NULL, sha256('c'), 'image/png', 3, NULL),
			(1, 41, sha256('a'), 'application/pdf', 1, sha256('a text')),
			(2, NULL, sha256('b'), 'image/jpeg', 2, NULL)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := store.New(pool)
	got, err := s.Documents(ctx)
	if err != nil {
		t.Fatalf("Documents() error = %v", err)
	}
	for i := range got {
		if got[i].CreatedAt.IsZero() || got[i].UpdatedAt.IsZero() {
			t.Fatalf("document %d has no timestamps: %+v", got[i].ID, got[i])
		}
		got[i].CreatedAt, got[i].UpdatedAt = time.Time{}, time.Time{}
	}
	text := digestOf("a text")
	want := []document.Document{
		{ID: 1, Fields: document.Fields{PaperlessID: ptr(int64(41))},
			File: document.File{SHA256: digestOf("a"), ContentType: document.PDF, ByteSize: 1, TextSHA256: &text}},
		{ID: 2, File: document.File{SHA256: digestOf("b"), ContentType: document.JPEG, ByteSize: 2}},
		{ID: 3, File: document.File{SHA256: digestOf("c"), ContentType: document.PNG, ByteSize: 3}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Documents() = %+v, want %+v", got, want)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO documents (id, file_sha256, content_type, byte_size)
		OVERRIDING SYSTEM VALUE VALUES (4, '\x0102', 'application/pdf', 1)`); err != nil {
		t.Fatalf("seed a 2-byte digest: %v", err)
	}
	if docs, err := s.Documents(ctx); err == nil {
		t.Fatalf("Documents() with a 2-byte digest = %+v, want an error", docs)
	}
}

// TestCreateDocumentValidation checks that a create applies
// document.Fields.Normalize and document.File.Check, and that a refusal
// writes nothing. Package document tests the rules themselves.
func TestCreateDocumentValidation(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	s := store.New(pool)
	valid := scanOf("%PDF-1.4\n%synthetic\n%%EOF\n")
	gif := valid
	gif.ContentType = "image/gif"
	zeroText := valid
	zeroText.TextSHA256 = &files.Digest{}
	tests := []struct {
		name   string
		fields document.Fields
		file   document.File
		field  string
	}{
		{name: "a paperless-ngx ID of 0", fields: document.Fields{PaperlessID: ptr(int64(0))}, file: valid,
			field: "paperless_id"},
		{name: "a type intake doesn't take", file: gif, field: "content_type"},
		{name: "a zero text digest", file: zeroText, field: "text_sha256"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := s.CreateDocument(t.Context(), 0, tt.fields, tt.file)
			var invalid *check.Error
			if !errors.As(err, &invalid) || invalid.Field != tt.field {
				t.Fatalf("CreateDocument() error = %v, want a check.Error for %s", err, tt.field)
			}
			// Every case is refused, so nothing is ever written.
			if stored, recorded := documentWrites(t, pool); stored != 0 || recorded != 0 {
				t.Fatalf("after a refusal: %d documents and %d events, want none", stored, recorded)
			}
		})
	}
}

// documentResult is what one CreateDocument call returned.
type documentResult struct {
	doc     document.Document
	created bool
	err     error
}

// TestCreateDocumentRace takes one file in from ten goroutines at once, each
// with its own paperless-ngx ID, and checks that exactly one creates the
// document and its event, and that every other returns that document.
func TestCreateDocumentRace(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	s := store.New(pool)
	const writers = 10
	results := make([]documentResult, writers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			<-start
			r := &results[i]
			r.doc, r.created, r.err = s.CreateDocument(t.Context(), 0, document.Fields{PaperlessID: ptr(int64(i + 1))},
				scanOf("%PDF-1.4\n%raced\n%%EOF\n"))
		})
	}
	close(start)
	wg.Wait()
	created := 0
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("writer %d: error = %v", i, r.err)
		}
		if r.created {
			created++
		}
		if !sameJSON(t, recordJSON(t, r.doc), recordJSON(t, results[0].doc)) {
			t.Errorf("writer %d got %+v, writer 0 got %+v; want one document", i, r.doc, results[0].doc)
		}
	}
	if stored, recorded := documentWrites(t, pool); created != 1 || stored != 1 || recorded != 1 {
		t.Fatalf("%d of %d writers created the document, leaving %d documents and %d events; want 1 of each",
			created, writers, stored, recorded)
	}
}

// TestCreateDocumentWaitsForAHolder holds a new document's row in an open
// transaction while CreateDocument takes in the same file, then commits it.
// The create must wait for that commit and return the holder, though the
// server's default isolation, REPEATABLE READ here, would hide the commit
// from a snapshot taken before it.
func TestCreateDocumentWaitsForAHolder(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	// pgx sends unrecognized URL parameters as session settings.
	pool := dbtest.OpenPool(t, dbtest.WithSetting(t, dbtest.NewDatabase(t), "default_transaction_isolation",
		"repeatable read"))
	if err := database.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	file := scanOf("%PDF-1.4\n%held\n%%EOF\n")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() {
		if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("roll back: %v", err)
		}
	}()
	var holder int64
	if err := tx.QueryRow(ctx, `INSERT INTO documents (paperless_id, file_sha256, content_type, byte_size)
		VALUES (1, $1, $2, $3) RETURNING id`, file.SHA256, file.ContentType, file.ByteSize).Scan(&holder); err != nil {
		t.Fatalf("hold a document: %v", err)
	}
	done := make(chan documentResult, 1)
	go func() {
		var r documentResult
		fields := document.Fields{PaperlessID: ptr(int64(2))}
		r.doc, r.created, r.err = store.New(pool).CreateDocument(ctx, 0, fields, file)
		done <- r
	}()
	// Once the create reaches the held row, it waits on the transaction that
	// holds it.
	for waiting := false; !waiting; {
		select {
		case r := <-done:
			t.Fatalf("CreateDocument() = %+v, %t, %v before the holder committed", r.doc, r.created, r.err)
		case <-time.After(10 * time.Millisecond):
		}
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatalf("watch for the create to wait: %v", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit the held document: %v", err)
	}
	r := <-done
	if r.err != nil || r.created || r.doc.ID != holder || r.doc.PaperlessID == nil || *r.doc.PaperlessID != 1 {
		t.Fatalf("CreateDocument() = %+v, %t, %v; want document %d from paperless-ngx 1, and false", r.doc, r.created,
			r.err, holder)
	}
	if stored, recorded := documentWrites(t, pool); stored != 1 || recorded != 0 {
		t.Fatalf("%d documents and %d events, want the holder alone", stored, recorded)
	}
}
