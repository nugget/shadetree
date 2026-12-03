package web_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/reading"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/web"
	"github.com/nugget/shadetree/internal/workrecord"
)

// Synthetic files: a PDF and a PNG as their first bytes show them, and OCR
// text, which no attachment can be.
const (
	scanBytes  = "%PDF-1.4\nsynthetic invoice\n%%EOF\n"
	photoBytes = "\x89PNG\r\n\x1a\nsynthetic photo"
	ocrBytes   = "INVOICE 1001 synthetic text"
)

func ptr[T any](v T) *T { return &v }

// keep commits content to fileStore and returns its digest.
func keep(t *testing.T, fileStore *files.Store, content string) files.Digest {
	t.Helper()
	w, err := fileStore.Create(int64(len(content)))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatalf("Write() error = %v", errors.Join(err, w.Close()))
	}
	d, err := w.Commit()
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	return d
}

// recordFixture is one synthetic vehicle's records and paperwork, and a
// handler with a session that can see them.
type recordFixture struct {
	handler                   http.Handler
	session                   string
	vehicle, record, orphaned int64
	registration              int64
	scanFile, photoFile       int64
	orphanFile                int64
	scan, photo, ocr          files.Digest
	// goneRecord and goneRegistration belong to a vehicle since deleted.
	goneRecord, goneRegistration int64
}

func newRecordFixture(t *testing.T) recordFixture {
	t.Helper()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	s := store.New(pool)
	fileStore, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatalf("files.Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := fileStore.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	var f recordFixture
	f.scan, f.photo, f.ocr = keep(t, fileStore, scanBytes), keep(t, fileStore, photoBytes), keep(t, fileStore, ocrBytes)
	v, err := s.CreateVehicle(ctx, 0, vehicle.Fields{Name: "Example Coupe", ModelYear: ptr(2020), Make: "Example",
		Model: "Coupe", VIN: "EXAMPLEVIN0001", DistanceUnit: vehicle.Miles, VolumeUnit: vehicle.USGallons,
		Details: json.RawMessage(`{"paint": "Example Green"}`)})
	if err != nil {
		t.Fatalf("CreateVehicle() error = %v", err)
	}
	day := civil.MustParse("2026-03-11")
	rec, err := s.CreateWorkRecord(ctx, 0, workrecord.Fields{VehicleID: v.ID, OccurredOn: &day, Odometer: ptr(int64(50532)),
		Description: "Annual service", Vendor: "Example Motors", InvoiceNumber: "1001", CostCents: ptr(int64(10999)),
		Lines: []workrecord.Line{
			{Kind: workrecord.LinePart, Description: "Oil filter", PartNumber: "EX-123", CostCents: ptr(int64(4000)),
				Quantity: ptr(workrecord.Quantity(1500)), Unit: "each", Job: "A"},
			{Kind: workrecord.LineLabor, Description: "Labor <b>one</b>", CostCents: ptr(int64(5999)), Job: "A"},
		}})
	if err != nil {
		t.Fatalf("CreateWorkRecord() error = %v", err)
	}
	gone, err := s.CreateWorkRecord(ctx, 0, workrecord.Fields{VehicleID: v.ID, OccurredOn: &day, Description: "Mistake"})
	if err != nil {
		t.Fatalf("CreateWorkRecord(mistake) error = %v", err)
	}
	starts, expires := civil.MustParse("2026-02-01"), civil.MustParse("2027-01-31")
	reg, err := s.CreateRegistration(ctx, 0, registration.Fields{VehicleID: v.ID, Jurisdiction: "US-TX",
		StartsOn: starts, ExpiresOn: &expires, CostCents: ptr(int64(7550))})
	if err != nil {
		t.Fatalf("CreateRegistration() error = %v", err)
	}
	attach := func(kind attachment.OwnerType, owner int64, d files.Digest, title string, t2 document.ContentType,
		size int) int64 {
		at, err := s.CreateAttachment(ctx, 0, attachment.Fields{OwnerType: kind, OwnerID: owner, FileSHA256: d,
			Title: title, PaperlessID: ptr(int64(42))}, attachment.File{ContentType: t2, ByteSize: int64(size)})
		if err != nil {
			t.Fatalf("CreateAttachment(%s) error = %v", title, err)
		}
		return at.ID
	}
	f.vehicle, f.record, f.orphaned, f.registration = v.ID, rec.ID, gone.ID, reg.ID
	f.scanFile = attach(attachment.OwnerWorkRecord, rec.ID, f.scan, "Invoice 1001", document.PDF, len(scanBytes))
	f.photoFile = attach(attachment.OwnerRegistration, reg.ID, f.photo, "", document.PNG, len(photoBytes))
	attach(attachment.OwnerVehicle, v.ID, f.photo, "Front", document.PNG, len(photoBytes))
	f.orphanFile = attach(attachment.OwnerWorkRecord, gone.ID, f.scan, "Mistaken scan", document.PDF, len(scanBytes))
	if err := s.DeleteWorkRecord(ctx, 0, gone.ID); err != nil {
		t.Fatalf("DeleteWorkRecord() error = %v", err)
	}
	sold, err := s.CreateVehicle(ctx, 0, vehicle.Fields{Name: "Sold Wagon", DistanceUnit: vehicle.Kilometers,
		VolumeUnit: vehicle.Liters})
	if err != nil {
		t.Fatalf("CreateVehicle(sold) error = %v", err)
	}
	soldRecord, err := s.CreateWorkRecord(ctx, 0, workrecord.Fields{VehicleID: sold.ID, OccurredOn: &day,
		Odometer: ptr(int64(81000)), Description: "Tires", CostCents: ptr(int64(10000)), Lines: []workrecord.Line{
			{Description: "Tire", CostCents: ptr(int64(10000))}, {Description: "Valve stem"}}})
	if err != nil {
		t.Fatalf("CreateWorkRecord(sold) error = %v", err)
	}
	soldRegistration, err := s.CreateRegistration(ctx, 0, registration.Fields{VehicleID: sold.ID,
		Jurisdiction: "US-TX", StartsOn: starts})
	if err != nil {
		t.Fatalf("CreateRegistration(sold) error = %v", err)
	}
	if err := s.DeleteVehicle(ctx, 0, sold.ID); err != nil {
		t.Fatalf("DeleteVehicle() error = %v", err)
	}
	f.goneRecord, f.goneRegistration = soldRecord.ID, soldRegistration.ID
	for _, fields := range []reading.Fields{
		{Reader: "paperless-ngx", Result: json.RawMessage(`{"text": "INVOICE 1001\n<b>bold</b>"}`)},
		{Reader: "example-model", Prompt: "Read every page.", Result: json.RawMessage(`{"invoice_number": "1001"}`)},
	} {
		if _, err := s.CreateReading(ctx, 0, f.scan, fields); err != nil {
			t.Fatalf("CreateReading() error = %v", err)
		}
	}
	accounts := account.New(pool, account.Options{CheapHashes: true})
	f.session = signedIn(t, accounts)
	f.handler, err = web.New(s, accounts, web.Options{Garage: "Example Garage", Location: time.UTC, Files: fileStore},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return f
}

// signedIn adds alice, gives her password, signs her in, and returns the
// session's secret.
func signedIn(t *testing.T, accounts *account.Service) string {
	t.Helper()
	ctx := t.Context()
	if _, err := accounts.AddUser(ctx, "alice", "", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	link, err := accounts.CreatePasswordLink(ctx, "alice")
	if err != nil {
		t.Fatalf("CreatePasswordLink() error = %v", err)
	}
	if _, err := accounts.SetPassword(ctx, link.Secret, password); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	started, err := accounts.SignIn(ctx, "alice", password)
	if err != nil {
		t.Fatalf("SignIn() error = %v", err)
	}
	return started.Secret
}

// get sends a GET for path, with the fixture's session unless anonymous,
// and returns the status, the header, and the body.
func (f recordFixture) get(t *testing.T, path string, anonymous bool) (int, http.Header, string) {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if !anonymous {
		request.Header.Set("Cookie", "__Host-shadetree="+f.session)
	}
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	response := recorder.Result()
	body, err := io.ReadAll(response.Body)
	if err := errors.Join(err, response.Body.Close()); err != nil {
		t.Fatalf("read body: %v", err)
	}
	return response.StatusCode, response.Header, string(body)
}

func TestRecordPages(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	id := func(n int64) string { return strconv.FormatInt(n, 10) }
	tests := []struct {
		name, path string
		status     int
		want       []string // in this order
		wantNot    []string
	}{
		{name: "vehicle", path: "/vehicles/" + id(f.vehicle), status: http.StatusOK, want: []string{
			"<dt>VIN</dt><dd>EXAMPLEVIN0001</dd>", "&#34;paint&#34;: &#34;Example Green&#34;",
			`<a href="/work-records/` + id(f.record) + `">2026-03-11</a>`, "50,532 mi", "Annual service",
			"Example Motors", "1001", "109.99", `<td class="num">1</td>`,
			`<a href="/registrations/` + id(f.registration) + `">2026-02-01 to 2027-01-31</a>`, "US-TX", "75.50",
			"<h2>Paperwork</h2>", ">Front</a>", "PNG, " + strconv.Itoa(len(photoBytes)) + " bytes", "<h2>Fuel</h2>",
			"No fuel recorded.",
		}, wantNot: []string{"Mistake"}},
		{name: "work record", path: "/work-records/" + id(f.record), status: http.StatusOK, want: []string{
			`<a href="/vehicles/` + id(f.vehicle) + `">Example Coupe</a>`, "<h1>Annual service</h1>",
			"<dt>Shop</dt><dd>Example Motors</dd>", "<dt>Total</dt><dd>109.99</dd>",
			"Oil filter", "EX-123", "1.5 each", "40.00", "Labor &lt;b&gt;one&lt;/b&gt;", "59.99",
			"The lines add up to 99.99. They differ from the total by -10.00.",
			`<a href="/attachments/` + id(f.scanFile) + `">Invoice 1001</a>`, "PDF, " + strconv.Itoa(len(scanBytes)) + " bytes",
		}},
		{name: "registration", path: "/registrations/" + id(f.registration), status: http.StatusOK, want: []string{
			"<h1>US-TX registration, 2026-02-01 to 2027-01-31</h1>", "<dt>Starts</dt><dd>2026-02-01</dd>",
			"<dt>Cost</dt><dd>75.50</dd>", `<a href="/attachments/` + id(f.photoFile) + `">Attachment ` + id(f.photoFile),
		}},
		{name: "scan beside its readings", path: "/attachments/" + id(f.scanFile), status: http.StatusOK, want: []string{
			`<a href="/work-records/` + id(f.record) + `">Annual service</a>`, "<h1>Invoice 1001</h1>",
			"<dt>paperless-ngx</dt><dd>document 42</dd>", "<dt>SHA-256</dt><dd>" + f.scan.String(),
			`<iframe src="/files/` + f.scan.String() + `"`, "<h3>paperless-ngx</h3>", "OCR text",
			"INVOICE 1001\n&lt;b&gt;bold&lt;/b&gt;", "<h3>example-model</h3>", "<summary>Prompt</summary><pre>Read every page.</pre>",
			"&#34;invoice_number&#34;: &#34;1001&#34;",
		}, wantNot: []string{"<b>bold</b>"}},
		{name: "photo", path: "/attachments/" + id(f.photoFile), status: http.StatusOK, want: []string{
			`<img src="/files/` + f.photo.String() + `"`, "Nothing has read this file yet.",
		}},
		{name: "a deleted record's file", path: "/attachments/" + id(f.orphanFile), status: http.StatusOK,
			want: []string{`<p class="crumb">a deleted work record</p>`}},
		// Deleting a vehicle leaves its records, whose units are then unknown.
		{name: "a deleted vehicle's work record", path: "/work-records/" + id(f.goneRecord), status: http.StatusOK,
			want: []string{`<p class="crumb">a deleted vehicle</p>`, "<dt>Odometer</dt><dd>81,000</dd>",
				"One line has no cost, so the lines can&#39;t be checked against the total."},
			wantNot: []string{"They match the total", "81,000 mi", "81,000 km"}},
		{name: "a deleted vehicle's registration", path: "/registrations/" + id(f.goneRegistration),
			status: http.StatusOK, want: []string{`<p class="crumb">a deleted vehicle</p>`}},
		{name: "deleted work record", path: "/work-records/" + id(f.orphaned), status: http.StatusNotFound,
			want: []string{"There is no such work record."}},
		{name: "unknown registration", path: "/registrations/999", status: http.StatusNotFound,
			want: []string{"There is no such registration."}},
		{name: "attachment ID with a leading zero", path: "/attachments/0" + id(f.scanFile), status: http.StatusNotFound},
		{name: "unknown file", path: "/files/" + strings.Repeat("0", 64), status: http.StatusNotFound,
			want: []string{"There is no such file."}},
		{name: "malformed digest", path: "/files/ABC", status: http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			status, _, body := f.get(t, test.path, false)
			if status != test.status {
				t.Fatalf("GET %s = %d, want %d; body:\n%s", test.path, status, test.status, body)
			}
			rest := body
			for _, want := range test.want {
				i := strings.Index(rest, want)
				if i < 0 {
					t.Fatalf("body lacks %q after the earlier expectations; body:\n%s", want, body)
				}
				rest = rest[i+len(want):]
			}
			for _, unwanted := range test.wantNot {
				if strings.Contains(body, unwanted) {
					t.Errorf("body contains %q", unwanted)
				}
			}
		})
	}
}

func TestFileBytes(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	for _, test := range []struct {
		name        string
		digest      files.Digest
		contentType string
		download    bool
		body        string
	}{
		{"a scan", f.scan, "application/pdf", false, scanBytes},
		{"a photo", f.photo, "image/png", false, photoBytes},
		{"OCR text", f.ocr, "application/octet-stream", true, ocrBytes},
	} {
		status, header, body := f.get(t, "/files/"+test.digest.String(), false)
		if status != http.StatusOK || body != test.body || header.Get("Content-Type") != test.contentType ||
			header.Get("ETag") != `"`+test.digest.String()+`"` || header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s = %d %v, want %s's bytes as %s", test.name, status, header, test.name,
				test.contentType)
		}
		// A browser's PDF viewer won't run under the pages' policy.
		if header.Get("Content-Security-Policy") != "" {
			t.Errorf("GET %s has a Content-Security-Policy", test.name)
		}
		if got := header.Get("Content-Disposition") == "attachment"; got != test.download {
			t.Errorf("GET %s downloads %v, want %v", test.name, got, test.download)
		}
	}
	if status, _, _ := f.get(t, "/files/"+f.scan.String(), true); status != http.StatusSeeOther {
		t.Errorf("GET a file without a session = %d, want 303 to sign in", status)
	}
}

// TestFilesWithoutAStore checks that a server keeping no files says so
// with a 404 rather than failing.
func TestFilesWithoutAStore(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	accounts := account.New(pool, account.Options{CheapHashes: true})
	handler, err := web.New(store.New(pool), accounts, web.Options{Garage: "Example Garage", Location: time.UTC},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	f := recordFixture{handler: handler, session: signedIn(t, accounts)}
	if status, _, body := f.get(t, "/files/"+strings.Repeat("0", 64), false); status != http.StatusNotFound ||
		!strings.Contains(body, "There is no such file.") {
		t.Fatalf("GET a file without a store = %d, want 404", status)
	}
}
