package paperless_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/paperless"
)

// The ways that failByID answers a document's requests.
const (
	// dropped ends the connection without an answer.
	dropped = "dropped"
	// erred answers 500.
	erred = "500"
	// garbled answers 200 with a body that isn't JSON.
	garbled = "garbled"
	// stalled answers nothing until the request ends.
	stalled = "stalled"
	// trashed answers 404, as for a document that went to the trash.
	trashed = "404"
	// untagged answers a detail without a configured tag, and changed one
	// for other bytes than the listing named.
	untagged = "untagged"
	changed  = "changed"
	// oversized declares an original larger than any limit, and sends none
	// of it.
	oversized = "oversized"
)

// failByID returns a hook that answers every request for document id as
// fails[id] says, and leaves the rest to the archive.
func failByID(fails map[int64]string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, req *http.Request) bool {
		rest, _ := strings.CutPrefix(req.URL.Path, "/api/documents/")
		id, _, _ := strings.Cut(rest, "/")
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return false
		}
		download := strings.HasSuffix(req.URL.Path, "/download/")
		switch how := fails[n]; {
		case (how == untagged || how == changed) && !download:
			tag := configTags[0]
			if how == untagged {
				tag = unconfiguredTag
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":%d,"tags":[%d],"versions":[{"checksum":%q}],"content":""}`, n, tag,
				checksumOf("bytes that the listing never named"))
			return true
		case how == oversized && download:
			w.Header().Set("Content-Length", strconv.FormatInt(1<<40, 10))
			w.WriteHeader(http.StatusOK)
			return true
		}
		switch fails[n] {
		case dropped:
			raw("")(w, req)
		case erred:
			http.Error(w, sentinelTitle, http.StatusInternalServerError)
		case garbled:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<p>"+sentinelText+"</p>")
		case stalled:
			<-req.Context().Done()
		case trashed:
			http.Error(w, `{"detail":"No Document matches the given query."}`, http.StatusNotFound)
		default:
			return false
		}
		return true
	}
}

// detailsSince returns, in order, the IDs of the documents whose details
// the archive was asked for since mark.
func (r *rig) detailsSince(t *testing.T, mark int) []int64 {
	t.Helper()
	var ids []int64
	for _, s := range r.server.requests()[mark:] {
		rest, ok := strings.CutPrefix(s.path, "/api/documents/")
		if !ok || rest == "" || strings.HasSuffix(rest, "/download/") {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimSuffix(rest, "/"), 10, 64)
		if err != nil {
			t.Fatalf("a request for %s names no document", s.path)
		}
		ids = append(ids, id)
	}
	return ids
}

// TestScanTriesFailingDocumentsLast checks that documents that fail on
// every pass can't hold back a newer one. Three that fail, with held
// documents between them, stop the first pass that lists them before it
// reaches a newer document, since held documents leave the run of failures
// as it is. The next pass tries them after the rest, and so takes the
// newer one in. A document whose attempt no longer fails takes its place in
// ID order again.
func TestScanTriesFailingDocumentsLast(t *testing.T) {
	t.Parallel()
	five, nine, newer := pdfDoc(5), pdfDoc(9), pdfDoc(13)
	r := newRig(t, five, nine)
	if got := r.scan(t); got.Taken != 2 {
		t.Fatalf("first Scan() = %+v, want documents 5 and 9 taken in", got)
	}
	r.archive.update(func(a *archive) {
		a.docs = []doc{pdfDoc(3), five, pdfDoc(7), nine, pdfDoc(11), newer}
		a.hook = failByID(map[int64]string{3: erred, 7: erred, 11: erred})
	})
	want := paperless.Report{Visible: 6, InScope: 6, Held: 2, Failed: 3, Stopped: true, Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}

	mark := r.mark()
	want = paperless.Report{Visible: 6, InScope: 6, Held: 2, Taken: 1, Failed: 3, Bytes: int64(len(newer.original) + len(newer.text)),
		Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("third Scan() = %+v, want %+v, with document 13 taken in", got, want)
	}
	if got := r.detailsSince(t, mark); !slices.Equal(got, []int64{13, 3, 7, 11}) {
		t.Errorf("the third pass read documents %v, want 13, then the failing 3, 7, and 11", got)
	}
	if stored := r.documents(t); len(stored) != 3 || paperlessID(stored[2]) != 13 {
		t.Errorf("the store holds %+v, want documents 5, 9, and 13", stored)
	}

	// Document 7 goes to the trash, a skip, which clears its failure.
	r.archive.update(func(a *archive) { a.hook = failByID(map[int64]string{3: erred, 7: trashed, 11: erred}) })
	if got := r.scan(t); got.Skipped != 1 || got.Failed != 2 {
		t.Errorf("fourth Scan() = %+v, want document 7 skipped and two failures", got)
	}
	mark = r.mark()
	if got := r.scan(t); got.Skipped != 1 || got.Failed != 2 {
		t.Errorf("fifth Scan() = %+v, want document 7 skipped and two failures", got)
	}
	if got := r.detailsSince(t, mark); !slices.Equal(got, []int64{7, 3, 11}) {
		t.Errorf("the fifth pass read documents %v, want 7 in its place, then the failing 3 and 11", got)
	}
}

// TestScanTakesTurnsAmongFailingDocuments checks that documents that fail
// on every pass can't keep a pass that stops among them from ever reaching
// the other failing documents: each pass tries first the failing documents
// it tried longest ago, so one whose failure has passed is taken in.
func TestScanTakesTurnsAmongFailingDocuments(t *testing.T) {
	t.Parallel()
	r := newRigWith(t, &memRecords{}, pdfDoc(3), pdfDoc(5), pdfDoc(7), pdfDoc(9), pdfDoc(11))
	r.archive.update(func(a *archive) {
		a.hook = failByID(map[int64]string{3: erred, 5: erred, 7: erred, 9: erred, 11: erred})
	})
	passes := []struct {
		read  []int64
		taken int
	}{
		{read: []int64{3, 5, 7}},
		{read: []int64{9, 11, 3}},
		// Document 11 no longer fails, but 5 and 7 were tried longest ago.
		{read: []int64{5, 7, 3}},
		{read: []int64{9, 11, 3, 5, 7}, taken: 1},
	}
	for i, pass := range passes {
		if i == 2 {
			r.archive.update(func(a *archive) { a.hook = failByID(map[int64]string{3: erred, 5: erred, 7: erred, 9: erred}) })
		}
		mark := r.mark()
		got := r.scan(t)
		if read := r.detailsSince(t, mark); !slices.Equal(read, pass.read) || got.Taken != pass.taken {
			t.Errorf("pass %d read documents %v and took %d in, want %v and %d", i+1, read, got.Taken, pass.read, pass.taken)
		}
	}
	if stored := r.documents(t); len(stored) != 1 || paperlessID(stored[0]) != 11 {
		t.Errorf("the store holds %+v, want document 11 alone", stored)
	}
}

// TestScanKeepsTheRunAtARememberedRefusal checks that a document refused in
// an earlier pass, which costs no request, leaves the run of failures as it
// is, so three failures around it still stop the pass.
func TestScanKeepsTheRunAtARememberedRefusal(t *testing.T) {
	t.Parallel()
	gif := pdfDoc(5)
	gif.original = []byte("GIF89a synthetic image\n")
	r := newRigWith(t, &memRecords{}, gif)
	if got := r.scan(t); got.Skipped != 1 {
		t.Fatalf("first Scan() = %+v, want document 5 refused for its bytes", got)
	}
	r.archive.update(func(a *archive) {
		a.docs = []doc{pdfDoc(3), gif, pdfDoc(7), pdfDoc(9), pdfDoc(11)}
		a.hook = failByID(map[int64]string{3: dropped, 7: dropped, 9: dropped})
	})
	want := paperless.Report{Visible: 5, InScope: 5, Skipped: 1, Failed: 3, Stopped: true, Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("second Scan() = %+v, want %+v: the refusal between the failures ends no run", got, want)
	}
}

// memRecords holds documents in memory, as the store would, for tests of a
// pass that don't look at the database.
type memRecords struct{ docs []document.Document }

// Documents returns the documents recorded so far.
func (m *memRecords) Documents(context.Context) ([]document.Document, error) {
	return slices.Clone(m.docs), nil
}

// CreateDocument records a document for file, unless one already holds it.
func (m *memRecords) CreateDocument(_ context.Context, _ int64, f document.Fields, file document.File) (document.Document, bool, error) {
	for _, d := range m.docs {
		if d.SHA256 == file.SHA256 {
			return d, false, nil
		}
	}
	d := document.Document{ID: int64(len(m.docs) + 1), Fields: f, File: file}
	m.docs = append(m.docs, d)
	return d, true, nil
}

// brokenRecords holds no documents and fails to record one, as a database
// that went away would.
type brokenRecords struct{}

// Documents returns no documents.
func (brokenRecords) Documents(context.Context) ([]document.Document, error) {
	return []document.Document{}, nil
}

// CreateDocument fails.
func (brokenRecords) CreateDocument(context.Context, int64, document.Fields, document.File) (document.Document, bool, error) {
	return document.Document{}, false, errors.New("synthetic database failure")
}

// brokenFiles is a file store that can't start a file, as a full volume
// can't.
type brokenFiles struct{ paperless.Files }

// Create fails.
func (brokenFiles) Create(int64) (*files.Writer, error) {
	return nil, errors.New("synthetic file store failure")
}

// TestScanCountsARunOfFailures checks which outcomes add to the run of
// failures that stops a pass after three, which end it, and which leave it
// as it is. Each case lists documents 3, 5, 7, and so on, which end with a
// document that nothing fails.
func TestScanCountsARunOfFailures(t *testing.T) {
	t.Parallel()
	const (
		// fine documents fail only as the case's records or files make
		// them.
		fine = ""
		// mismatched documents' originals don't hash to their checksums.
		mismatched = "mismatched"
		// unsummed documents are listed without a checksum.
		unsummed = "unsummed"
		// labeled documents are listed as GIFs, which are refused without
		// a request.
		labeled = "labeled"
		// sniffed documents are listed as PDFs, but their bytes are a GIF's.
		sniffed = "sniffed"
		// restorable documents are recorded, but the store lacks their
		// originals.
		restorable = "restorable"
	)
	tests := []struct {
		name string
		// how says how each document before the last fails.
		how []string
		// records and fileStore, when set, replace the rig's.
		records   paperless.Records
		fileStore func(paperless.Files) paperless.Files
		// stopped is whether the pass must stop before the last document;
		// otherwise it reaches that document and takes it in.
		stopped                          bool
		taken, restored, failed, skipped int
		// reason, when set, is every failure's.
		reason string
	}{
		{name: "dropped connections add to the run", how: []string{dropped, dropped, dropped}, stopped: true, failed: 3,
			reason: "network"},
		{name: "error statuses add to the run", how: []string{erred, erred, erred}, stopped: true, failed: 3, reason: "status"},
		{name: "malformed answers add to the run", how: []string{garbled, garbled, garbled}, stopped: true, failed: 3,
			reason: "bad_response"},
		{name: "time limits add to the run", how: []string{stalled, stalled, stalled}, stopped: true, failed: 3, reason: "network"},
		{name: "the file store's failures add to the run", how: []string{fine, fine, fine}, stopped: true, failed: 3,
			fileStore: func(f paperless.Files) paperless.Files { return brokenFiles{f} }, reason: "file_store"},
		{name: "the database's failures add to the run", how: []string{fine, fine, fine}, stopped: true, failed: 3,
			records: brokenRecords{}, reason: "database"},
		{name: "a checksum mismatch adds to the run", how: []string{mismatched, mismatched, mismatched}, stopped: true, failed: 3,
			reason: "checksum_mismatch"},
		{name: "a document taken in ends the run", how: []string{dropped, dropped, fine, dropped, dropped}, taken: 2, failed: 4},
		{name: "a restored document ends the run", how: []string{dropped, dropped, restorable, dropped, dropped},
			taken: 1, restored: 1, failed: 4},
		{name: "a document gone to the trash ends the run", how: []string{dropped, dropped, trashed, dropped, dropped},
			taken: 1, failed: 4, skipped: 1},
		{name: "a document that left the tags ends the run", how: []string{dropped, dropped, untagged, dropped, dropped},
			taken: 1, failed: 4, skipped: 1},
		{name: "a document that changed ends the run", how: []string{dropped, dropped, changed, dropped, dropped},
			taken: 1, failed: 4, skipped: 1},
		{name: "an original over the limit ends the run", how: []string{dropped, dropped, oversized, dropped, dropped},
			taken: 1, failed: 4, skipped: 1},
		{name: "an original refused for its bytes ends the run", how: []string{dropped, dropped, sniffed, dropped, dropped},
			taken: 1, failed: 4, skipped: 1},
		{name: "a listing entry without a checksum neither adds to the run nor ends it",
			how: []string{dropped, unsummed, dropped, unsummed, dropped}, stopped: true, failed: 5},
		{name: "a refusal without a request neither adds to the run nor ends it",
			how: []string{dropped, labeled, dropped, labeled, dropped}, stopped: true, failed: 3, skipped: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var docs []doc
			var recorded []document.Document
			fails := make(map[int64]string)
			for i, how := range append(slices.Clone(test.how), fine) {
				d := pdfDoc(int64(3 + 2*i))
				switch how {
				case mismatched:
					d.checksum = checksumOf("bytes that paperless-ngx never serves")
				case unsummed:
					d.checksum = "-"
				case labeled:
					d.mimeType = "image/gif"
				case sniffed:
					d.original = []byte("GIF89a synthetic image\n")
				case restorable:
					id := d.id
					recorded = append(recorded, document.Document{ID: int64(len(recorded) + 1), Fields: document.Fields{PaperlessID: &id},
						File: document.File{SHA256: d.digest(), ContentType: document.PDF, ByteSize: int64(len(d.original))}})
				default:
					fails[d.id] = how
				}
				docs = append(docs, d)
			}
			last := docs[len(docs)-1]
			records := test.records
			if records == nil {
				records = &memRecords{docs: recorded}
			}
			r := newRigWith(t, records, docs...)
			if test.fileStore != nil {
				r.newScanner(records, test.fileStore(r.files))
			}
			r.archive.update(func(a *archive) { a.hook = failByID(fails) })
			if slices.Contains(test.how, stalled) {
				// A stalled document waits out its detail's time limit,
				// which the test shortens so as not to wait a minute.
				limits := paperless.DefaultLimits()
				limits.DetailTime = 100 * time.Millisecond
				paperless.SetLimits(r.client, limits)
			}

			got := r.scan(t)
			if got.Stopped != test.stopped || got.Taken != test.taken || got.Restored != test.restored ||
				got.Failed != test.failed || got.Skipped != test.skipped {
				t.Errorf("Scan() = %+v, want %d taken, %d restored, %d failed, %d skipped, and stopped %t", got, test.taken,
					test.restored, test.failed, test.skipped, test.stopped)
			}
			for _, e := range r.log.named(t, "paperless document failed") {
				if test.reason != "" && e["reason"] != test.reason {
					t.Errorf("paperless document failed = %v, want the reason %s", e, test.reason)
				}
			}
			asked := slices.ContainsFunc(r.server.requests(), func(s seen) bool {
				return strings.HasPrefix(s.path, "/api/documents/"+strconv.FormatInt(last.id, 10)+"/")
			})
			if asked == test.stopped {
				t.Errorf("the pass asked for document %d: %t, want %t", last.id, asked, !test.stopped)
			}
		})
	}
}
