package paperless_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/paperless"
)

// filesFirst records documents in Records, but first fails the test unless
// the file store holds every file that the document names, since a record
// must never name a file that a crash could still lose.
type filesFirst struct {
	paperless.Records
	t     *testing.T
	files paperless.Files
}

// CreateDocument checks the store for the document's files, then records
// it.
func (f filesFirst) CreateDocument(ctx context.Context, actor int64, fields document.Fields, file document.File) (document.Document, bool, error) {
	if size, err := f.files.Size(file.SHA256); err != nil || size != file.ByteSize {
		f.t.Errorf("CreateDocument() for %s while the store holds %d bytes of it, %v; want all %d", file.SHA256, size, err, file.ByteSize)
	}
	if file.TextSHA256 != nil {
		if _, err := f.files.Size(*file.TextSHA256); err != nil {
			f.t.Errorf("CreateDocument() for %s while the store lacks its text: %v", file.SHA256, err)
		}
	}
	return f.Records.CreateDocument(ctx, actor, fields, file)
}

// TestScanTakesDocumentsInOnce runs a first pass, which takes three
// documents in, each with its paperless-ngx ID and its text, and records
// each only once the store holds its files, and a second, which must send
// the two listing requests alone and leave the documents, their events,
// and their files exactly as they were.
func TestScanTakesDocumentsInOnce(t *testing.T) {
	t.Parallel()
	docs := []doc{pdfDoc(7), pdfDoc(9), pdfDoc(12)}
	r := newRig(t, docs...)
	r.newScanner(filesFirst{Records: r.records, t: t, files: r.files}, r.files)
	var size int64
	for _, d := range docs {
		size += int64(len(d.original) + len(d.text))
	}
	if got, want := r.scan(t), (paperless.Report{Visible: 3, InScope: 3, Taken: 3, Bytes: size, Version: "3.5.1"}); got != want {
		t.Errorf("first Scan() = %+v, want %+v", got, want)
	}
	taken := r.documents(t)
	if len(taken) != len(docs) {
		t.Fatalf("the store holds %d documents, want %d", len(taken), len(docs))
	}
	logged := byID(r.log.named(t, "document taken in"))
	for i, d := range docs {
		got, text := taken[i], textOf(d.text)
		if got.PaperlessID == nil || *got.PaperlessID != d.id || got.SHA256 != d.digest() || got.ContentType != document.PDF ||
			got.ByteSize != int64(len(d.original)) || got.TextSHA256 == nil || *got.TextSHA256 != text {
			t.Errorf("document %d = %+v, want paperless-ngx's %d, with its original and its text", i, got, d.id)
		}
		if !bytes.Equal(r.stored(t, d.digest()), d.original) || string(r.stored(t, text)) != d.text {
			t.Errorf("the store lacks document %d's original or text", d.id)
		}
		if e := logged[d.id]; e.int("document_id") != got.ID || e["content_type"] != "application/pdf" ||
			e.int("byte_size") != got.ByteSize || e["text"] != "stored" {
			t.Errorf("document taken in = %v, want document %d's, with its text stored", e, got.ID)
		}
	}
	if tmp := r.listDir(t, "tmp"); len(tmp) != 0 {
		t.Errorf("tmp/ holds %q after the first pass, want nothing", tmp)
	}
	events, stored := r.events(t), r.snapshot(t)
	if events != 3 || len(stored) != 6 {
		t.Fatalf("after the first pass: %d events and %d stored files, want 3 and 6", events, len(stored))
	}

	mark := r.mark()
	if got, want := r.scan(t), (paperless.Report{Visible: 3, InScope: 3, Held: 3, Version: "3.5.1"}); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}
	requests := r.requestsSince(mark)
	if len(requests) != 2 || !strings.HasPrefix(requests[0], "/api/documents/?page_size=1&") ||
		!strings.HasPrefix(requests[1], "/api/documents/?tags__id__in=") {
		t.Errorf("the second pass sent %q, want the two listings alone", requests)
	}
	if got := r.documents(t); !reflect.DeepEqual(got, taken) {
		t.Errorf("after the second pass the documents are %+v, want %+v", got, taken)
	}
	if got := r.events(t); got != events {
		t.Errorf("the second pass left %d events, want %d", got, events)
	}
	after := r.snapshot(t)
	for name, info := range stored {
		if again, ok := after[name]; !ok || !os.SameFile(info, again) || !again.ModTime().Equal(info.ModTime()) {
			t.Errorf("the second pass rewrote or removed stored file %s", name)
		}
	}
	if len(after) != len(stored) {
		t.Errorf("the second pass left %d stored files, want %d", len(after), len(stored))
	}
	scans := r.log.named(t, "paperless scan")
	if len(scans) != 2 || scans[1]["level"] != "INFO" || scans[1].int("held") != 3 || scans[1].int("in_scope") != 3 ||
		scans[1].int("visible") != 3 || scans[1]["stopped"] != false || scans[1]["paperless_version"] != "3.5.1" {
		t.Errorf("paperless scan events = %v, want the second at INFO with all 3 held", scans)
	}
}

// TestScanRefusesListingsThatDontAddUp checks that a listing the client
// refuses stops the pass before it reads Shadetree's documents or asks
// paperless-ngx for anything else, and that the refusal logs both counts.
func TestScanRefusesListingsThatDontAddUp(t *testing.T) {
	t.Parallel()
	seven, untagged := pdfDoc(7), pdfDoc(12)
	untagged.tags = []int64{unconfiguredTag}
	one := listed(7, tagsJSON(t, configTags[0]), `"`+seven.digest().String()+`"`)
	tagged := func(body string) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if !r.URL.Query().Has("tags__id__in") {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
			return true
		}
	}
	tests := []struct {
		name string
		docs []doc
		// sees is how many documents the token sees, when it isn't
		// len(docs), and hook answers in the archive's place.
		sees int
		hook func(http.ResponseWriter, *http.Request) bool
		// reason is the refusal's, and visible and inScope the counts it
		// must give.
		reason           string
		visible, inScope int
	}{
		{name: "a document without a configured tag", docs: []doc{seven, untagged}, reason: paperless.ReasonUntagged, visible: 2, inScope: 2},
		{name: "a repeated ID", docs: []doc{seven, seven}, reason: paperless.ReasonRepeatedID, visible: 2, inScope: 2},
		{name: "an ID that isn't positive", docs: []doc{pdfDoc(0), seven}, reason: paperless.ReasonBadID, visible: 2, inScope: 2},
		{name: "a token that sees more than the tags", docs: []doc{seven, pdfDoc(9)}, sees: 3, reason: paperless.ReasonOutsideScope,
			visible: 3, inScope: 2},
		{name: "a next page", docs: []doc{seven}, reason: paperless.ReasonNextPage, visible: 1, inScope: 1,
			hook: tagged(`{"count":1,"next":"https://example.com/api/documents/?page=2","previous":null,"results":[` + one + `]}`)},
		{name: "a count that doesn't match", docs: []doc{seven}, reason: paperless.ReasonCountMismatch, visible: 1, inScope: 2,
			hook: tagged(`{"count":2,"next":null,"previous":null,"results":[` + one + `]}`)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := newRigWith(t, noRecords{t}, test.docs...)
			r.archive.update(func(a *archive) {
				a.hook = test.hook
				if test.sees != 0 {
					a.visible = test.sees
				}
			})
			report, err := r.scanner.Scan(t.Context())
			if scopeErr, ok := errors.AsType[*paperless.ScopeError](err); !ok || scopeErr.Reason != test.reason {
				t.Fatalf("Scan() error = %v, want a *ScopeError for %s", err, test.reason)
			}
			if report.Visible != test.visible || report.InScope != test.inScope || report.Taken+report.Held != 0 {
				t.Errorf("Scan() = %+v, want %d visible and %d in scope, and nothing taken", report, test.visible, test.inScope)
			}
			refused := r.log.named(t, "paperless scan refused")
			if len(refused) != 1 || refused[0]["level"] != "ERROR" || refused[0]["reason"] != test.reason ||
				refused[0].int("visible") != int64(test.visible) || refused[0].int("in_scope") != int64(test.inScope) {
				t.Errorf("paperless scan refused = %v, want one at ERROR for %s with both counts", refused, test.reason)
			}
			if scans := r.log.named(t, "paperless scan"); len(scans) != 0 {
				t.Errorf("a refused pass logged %v", scans)
			}
			for _, request := range r.requestsSince(0) {
				if !strings.HasPrefix(request, "/api/documents/?") {
					t.Errorf("the refused pass sent %s, want the listings alone", request)
				}
			}
			if stored := r.listDir(t, "sha256"); len(stored) != 0 {
				t.Errorf("the refused pass stored %q", stored)
			}
		})
	}
}

// TestScanSkipsDocumentsThatChangeOrLeave checks the documents that a pass
// skips once their detail shows what the listing didn't: another version,
// no configured tag, or no document at all. None is downloaded, and the
// next pass takes in the one that changed, as it is now.
func TestScanSkipsDocumentsThatChangeOrLeave(t *testing.T) {
	t.Parallel()
	docs := []doc{pdfDoc(7), pdfDoc(9), pdfDoc(12), pdfDoc(14)}
	r := newRig(t, docs...)
	changed, untagged := docs[1], docs[2]
	changed.checksum = checksumOf("a version that came after the listing")
	untagged.tags = []int64{unconfiguredTag}
	var changing atomic.Bool
	changing.Store(true)
	r.archive.update(func(a *archive) {
		a.hook = func(w http.ResponseWriter, req *http.Request) bool {
			fields := req.URL.Query().Get("fields")
			switch {
			case req.URL.Path == "/api/documents/9/" && changing.Load():
				writeJSON(w, changed.object(fields))
			case req.URL.Path == "/api/documents/12/":
				writeJSON(w, untagged.object(fields))
			case req.URL.Path == "/api/documents/14/":
				http.Error(w, `{"detail":"No Document matches the given query."}`, http.StatusNotFound)
			default:
				return false
			}
			return true
		}
	})
	mark := r.mark()
	want := paperless.Report{Visible: 4, InScope: 4, Taken: 1, Skipped: 3, Bytes: int64(len(docs[0].original) + len(docs[0].text)), Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("first Scan() = %+v, want %+v", got, want)
	}
	skips := byID(r.log.named(t, "paperless document skipped"))
	for id, reason := range map[int64]string{9: "changed", 12: "left_scope", 14: "gone"} {
		if e := skips[id]; e["reason"] != reason || e["level"] != "WARN" {
			t.Errorf("document %d's skip = %v, want one at WARN for %s", id, e, reason)
		}
	}
	if downloads := r.downloadsSince(mark); !slices.Equal(downloads, []string{"/api/documents/7/download/"}) {
		t.Errorf("the first pass downloaded %q, want document 7 alone", downloads)
	}

	changing.Store(false)
	want = paperless.Report{Visible: 4, InScope: 4, Held: 1, Taken: 1, Skipped: 2, Bytes: int64(len(docs[1].original) + len(docs[1].text)), Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}
	stored := r.documents(t)
	if len(stored) != 2 || paperlessID(stored[1]) != 9 || stored[1].SHA256 != docs[1].digest() {
		t.Errorf("the store holds %+v, want documents 7 and 9", stored)
	}
}

// TestScanTakesInNewVersionsAndSharedBytesOnce checks that a document's
// new original becomes a document of its own beside the first, and that
// identical bytes under two paperless-ngx IDs are one document, recorded
// with the first ID.
func TestScanTakesInNewVersionsAndSharedBytesOnce(t *testing.T) {
	t.Parallel()
	seven, nine, eleven := pdfDoc(7), pdfDoc(9), pdfDoc(11)
	eleven.original = nine.original
	r := newRig(t, seven, nine, eleven)
	size := int64(len(seven.original) + len(seven.text) + len(nine.original) + len(nine.text))
	if got, want := r.scan(t), (paperless.Report{Visible: 3, InScope: 3, Held: 1, Taken: 2, Bytes: size, Version: "3.5.1"}); got != want {
		t.Errorf("first Scan() = %+v, want %+v", got, want)
	}
	first := r.documents(t)
	if len(first) != 2 || paperlessID(first[1]) != 9 || first[1].SHA256 != nine.digest() {
		t.Fatalf("the store holds %+v, want one document for the shared bytes, under 9", first)
	}

	revised := seven
	revised.original = append(slices.Clip(seven.original), "revised"...)
	revised.text = seven.text + " revised"
	r.archive.update(func(a *archive) { a.docs[0] = revised })
	size = int64(len(revised.original) + len(revised.text))
	if got, want := r.scan(t), (paperless.Report{Visible: 3, InScope: 3, Held: 2, Taken: 1, Bytes: size, Version: "3.5.1"}); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}
	all := r.documents(t)
	if len(all) != 3 || !reflect.DeepEqual(all[:2], first) || paperlessID(all[2]) != 7 || all[2].SHA256 != revised.digest() ||
		all[2].TextSHA256 == nil || *all[2].TextSHA256 != textOf(revised.text) {
		t.Errorf("the store holds %+v, want the first two as they were, and document 7's new version", all)
	}
	if !bytes.Equal(r.stored(t, seven.digest()), seven.original) {
		t.Error("the store lost document 7's first original")
	}
}

// secondWriter records each document just before the scanner does, as
// another writer that got there first would.
type secondWriter struct{ paperless.Records }

// CreateDocument records the document as the other writer, then as the
// scanner asked, which finds it held.
func (s secondWriter) CreateDocument(ctx context.Context, actor int64, f document.Fields, file document.File) (document.Document, bool, error) {
	if _, _, err := s.Records.CreateDocument(ctx, actor, f, file); err != nil {
		return document.Document{}, false, err
	}
	return s.Records.CreateDocument(ctx, actor, f, file)
}

// TestScanCountsADocumentRecordedElsewhereAsHeld checks a document that
// another writer records between the scanner's download and its own
// record: the pass counts it as held, not taken, and logs no "document
// taken in", and only the other writer's record has an event.
func TestScanCountsADocumentRecordedElsewhereAsHeld(t *testing.T) {
	t.Parallel()
	seven := pdfDoc(7)
	r := newRig(t, seven)
	r.newScanner(secondWriter{r.records}, r.files)
	want := paperless.Report{Visible: 1, InScope: 1, Held: 1, Bytes: int64(len(seven.original) + len(seven.text)), Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("Scan() = %+v, want %+v", got, want)
	}
	var created int
	err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM events WHERE entity_type = 'documents' AND action = 'document_created'`).Scan(&created)
	if err != nil || created != 1 {
		t.Errorf("the store holds %d document_created events, %v; want the other writer's alone", created, err)
	}
	if taken := r.log.named(t, "document taken in"); len(taken) != 0 {
		t.Errorf("document taken in = %v, want none for a document another writer recorded", taken)
	}
}

func TestScanWarnsWhenNothingIsInScope(t *testing.T) {
	t.Parallel()
	r := newRigWith(t, noDocuments{noRecords{t}})
	if got, want := r.scan(t), (paperless.Report{Version: "3.5.1"}); got != want {
		t.Errorf("Scan() = %+v, want %+v", got, want)
	}
	scans := r.log.named(t, "paperless scan")
	if len(scans) != 1 || scans[0]["level"] != "WARN" || scans[0].int("in_scope") != 0 || scans[0].int("visible") != 0 {
		t.Errorf("paperless scan events = %v, want one at WARN with nothing in scope", scans)
	}
}
