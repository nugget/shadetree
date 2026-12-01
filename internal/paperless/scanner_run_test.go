package paperless_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/paperless"
	"github.com/nugget/shadetree/internal/store"
)

// failDocuments returns a hook that answers every request for a document,
// but not the listings, with a 500 full of sentinels while fail is set.
func failDocuments(fail *atomic.Bool) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, req *http.Request) bool {
		if !fail.Load() || req.URL.Path == "/api/documents/" {
			return false
		}
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "<h1>"+sentinelTitle+"</h1><p>"+sentinelText+"</p>")
		return true
	}
}

func TestScanStopsAfterThreeFailuresInARow(t *testing.T) {
	t.Parallel()
	docs := []doc{pdfDoc(3), pdfDoc(5), pdfDoc(7), pdfDoc(9)}
	r := newRig(t, docs...)
	var failing atomic.Bool
	failing.Store(true)
	r.archive.update(func(a *archive) { a.hook = failDocuments(&failing) })
	mark := r.mark()
	if got, want := r.scan(t), (paperless.Report{Visible: 4, InScope: 4, Failed: 3, Stopped: true, Version: "3.5.1"}); got != want {
		t.Errorf("first Scan() = %+v, want %+v", got, want)
	}
	for _, request := range r.requestsSince(mark) {
		if strings.HasPrefix(request, "/api/documents/9/") {
			t.Errorf("the pass asked for document 9 after three failures in a row: %s", request)
		}
	}
	failed := r.log.named(t, "paperless document failed")
	for i, e := range failed {
		if e.int("paperless_id") != docs[i].id || e["reason"] != "status" || e.int("status") != http.StatusInternalServerError || e["level"] != "WARN" {
			t.Errorf("paperless document failed = %v, want document %d's 500 at WARN", e, docs[i].id)
		}
	}
	if scans := r.log.named(t, "paperless scan"); len(failed) != 3 || len(scans) != 1 || scans[0]["level"] != "WARN" || scans[0]["stopped"] != true {
		t.Errorf("%d failures and paperless scan %v, want 3 and a stopped pass at WARN", len(failed), scans)
	}

	failing.Store(false)
	var size int64
	for _, d := range docs {
		size += int64(len(d.original) + len(d.text))
	}
	if got, want := r.scan(t), (paperless.Report{Visible: 4, InScope: 4, Taken: 4, Bytes: size, Version: "3.5.1"}); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}
}

// TestScanCanceledMidDownloadLeavesNothing cancels a pass while it
// downloads an original. The download must stop, its temporary file go,
// and no record name it, while the document taken in before stays.
func TestScanCanceledMidDownloadLeavesNothing(t *testing.T) {
	t.Parallel()
	seven, nine := pdfDoc(7), pdfDoc(9)
	r := newRig(t, seven, nine)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.archive.update(func(a *archive) {
		a.hook = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != "/api/documents/9/download/" {
				return false
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(nine.original)))
			_, _ = w.Write(nine.original[:10])
			flush(w)
			cancel()
			<-req.Context().Done()
			return true
		}
	})
	report, err := r.scanner.Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Scan() error = %v, want context.Canceled", err)
	}
	report.Duration = 0
	if want := (paperless.Report{Visible: 2, InScope: 2, Taken: 1, Bytes: int64(len(seven.original) + len(seven.text)), Stopped: true,
		Version: "3.5.1"}); report != want {
		t.Errorf("Scan() = %+v, want %+v", report, want)
	}
	if tmp := r.listDir(t, "tmp"); len(tmp) != 0 {
		t.Errorf("tmp/ holds %q after the canceled download, want nothing", tmp)
	}
	if stored := r.documents(t); len(stored) != 1 || paperlessID(stored[0]) != 7 || r.stored(t, nine.digest()) != nil {
		t.Errorf("the store holds %+v, want document 7 alone", stored)
	}
	if failed := r.log.named(t, "paperless document failed"); len(failed) != 0 {
		t.Errorf("the canceled download logged %v, want no failure", failed)
	}
	if scans := r.log.named(t, "paperless scan"); len(scans) != 1 || scans[0]["stopped"] != true || scans[0].int("taken") != 1 {
		t.Errorf("paperless scan = %v, want the stopped pass, with document 7 taken", scans)
	}
}

// TestScanRunsOutOfTimeMidDownload cuts a pass off while it downloads an
// original, with a document after it. The download fails for the network,
// as any time limit does, its temporary file goes, and the pass reports
// that it stopped before the document after it. Running out of time isn't
// shutting down, so the pass still logs the stored files it found missing.
func TestScanRunsOutOfTimeMidDownload(t *testing.T) {
	t.Parallel()
	seven, nine, twelve := pdfDoc(7), pdfDoc(9), pdfDoc(12)
	r := newRig(t, seven, twelve)
	if got := r.scan(t); got.Taken != 2 {
		t.Fatalf("first Scan() = %+v, want documents 7 and 12 taken in", got)
	}
	if err := os.Remove(r.path(twelve.digest())); err != nil {
		t.Fatal(err)
	}
	r.archive.update(func(a *archive) {
		a.docs = []doc{seven, nine, twelve}
		a.hook = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != "/api/documents/9/download/" {
				return false
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(nine.original)))
			_, _ = w.Write(nine.original[:10])
			flush(w)
			<-req.Context().Done()
			return true
		}
	})
	paperless.SetPassTime(r.scanner, 2*time.Second)
	mark := r.mark()
	want := paperless.Report{Visible: 3, InScope: 3, Held: 1, Failed: 1, MissingFiles: 1, Stopped: true, Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}
	if failed := r.log.named(t, "paperless document failed"); len(failed) != 1 || failed[0].int("paperless_id") != 9 ||
		failed[0]["reason"] != "network" {
		t.Errorf("paperless document failed = %v, want document 9's download cut off, for the network", failed)
	}
	if tmp := r.listDir(t, "tmp"); len(tmp) != 0 {
		t.Errorf("tmp/ holds %q after the pass ran out of time, want nothing", tmp)
	}
	for _, request := range r.requestsSince(mark) {
		if strings.HasPrefix(request, "/api/documents/12/") {
			t.Errorf("the pass asked for document 12 after its time ran out: %s", request)
		}
	}
	if missing := r.log.named(t, "stored file missing"); len(missing) != 1 || missing[0]["file_sha256"] != twelve.digest().String() {
		t.Errorf("stored file missing = %v, want document 12's original", missing)
	}
	if scans := r.log.named(t, "paperless scan"); scans[len(scans)-1]["stopped"] != true {
		t.Errorf("paperless scan = %v, want the pass that ran out of time stopped", scans[len(scans)-1])
	}
}

// TestRunWaitsTheIntervalAfterAPassEnds holds a pass in its listing: Run
// must ask for no wait while the pass runs, and the interval once it ends,
// so the 15 minutes start when a pass ends, however long it took.
func TestRunWaitsTheIntervalAfterAPassEnds(t *testing.T) {
	t.Parallel()
	r := newRigWith(t, noDocuments{noRecords{t}})
	listing, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.archive.update(func(a *archive) {
		a.hook = func(_ http.ResponseWriter, req *http.Request) bool {
			if req.URL.Query().Has("tags__id__in") {
				once.Do(func() { close(listing) })
				select {
				case <-release:
				case <-req.Context().Done():
				}
			}
			return false
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.scanner.Run(ctx)
	}()
	select {
	case <-listing:
	case <-time.After(30 * time.Second):
		t.Fatal("the pass never listed the tagged documents")
	}
	select {
	case wait := <-r.clock.waits:
		t.Fatalf("Run asked to wait %v while its pass still ran", wait)
	default:
	}
	close(release)
	select {
	case wait := <-r.clock.waits:
		if wait != paperless.Interval {
			t.Errorf("Run waited %v after the pass, want %v", wait, paperless.Interval)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run didn't wait for the next pass")
	}
	if scans := r.log.named(t, "paperless scan"); len(scans) != 1 {
		t.Errorf("paperless scan = %v when Run began to wait, want the pass ended", scans)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Run didn't return once its context was canceled")
	}
}

// panicOnce is a store whose first read of the documents panics, as a bug
// in a pass would.
type panicOnce struct {
	paperless.Records
	panicked atomic.Bool
}

// Documents panics the first time, and reads the documents after that.
func (p *panicOnce) Documents(ctx context.Context) ([]document.Document, error) {
	if p.panicked.CompareAndSwap(false, true) {
		panic("synthetic scanner bug")
	}
	return p.Records.Documents(ctx)
}

// TestRunRecoversFromAPanicAndScansAgain runs the scanner with a pass that
// panics: Run must log it, wait the interval, and run the next pass, which
// takes the document in, then stop once its context is canceled.
func TestRunRecoversFromAPanicAndScansAgain(t *testing.T) {
	t.Parallel()
	records := &panicOnce{Records: store.New(dbtest.NewPool(t))}
	r := newRigWith(t, records, pdfDoc(7))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.scanner.Run(ctx)
	}()
	r.log.waitFor(t, "paperless scan failed")
	select {
	case wait := <-r.clock.waits:
		if wait != paperless.Interval {
			t.Errorf("Run waited %v after a pass, want %v", wait, paperless.Interval)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run didn't wait for the next pass")
	}
	r.clock.ticks <- time.Now()
	r.log.waitFor(t, "paperless scan")
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Run didn't return once its context was canceled")
	}

	on := r.log.named(t, "paperless scanner on")
	tags := make([]any, len(configTags))
	for i, tag := range configTags {
		tags[i] = float64(tag)
	}
	if len(on) != 1 || !reflect.DeepEqual(on[0]["tags"], tags) || on[0]["interval"] != "15m0s" {
		t.Errorf("paperless scanner on = %v, want the tags and the interval", on)
	}
	failed := r.log.named(t, "paperless scan failed")
	if len(failed) != 1 || failed[0]["level"] != "ERROR" || failed[0]["panic"] != "synthetic scanner bug" ||
		!strings.Contains(fmt.Sprint(failed[0]["stack"]), "panicOnce") {
		t.Errorf("paperless scan failed = %v, want the panic, with its stack", failed)
	}
	if scans := r.log.named(t, "paperless scan"); len(scans) != 1 || scans[0].int("taken") != 1 {
		t.Errorf("paperless scan = %v, want the next pass, which took document 7 in", scans)
	}
}

// TestScannerKeepsDocumentsOutOfLogsAndNames runs passes through every
// outcome, against answers whose titles, text, correspondents, notes,
// file names, and bodies are sentinels, and checks that neither the log,
// nor an error, nor a name on disk repeats one.
func TestScannerKeepsDocumentsOutOfLogsAndNames(t *testing.T) {
	t.Parallel()
	taken, untagged, failing, mismatch := pdfDoc(7), pdfDoc(9), pdfDoc(12), pdfDoc(14)
	untagged.tags = []int64{unconfiguredTag}
	mismatch.checksum = checksumOf(sentinelTitle)
	r := newRig(t, taken, pdfDoc(9), failing, mismatch)
	var fail atomic.Bool
	fail.Store(true)
	failOne := failDocuments(&fail)
	r.archive.update(func(a *archive) {
		a.hook = func(w http.ResponseWriter, req *http.Request) bool {
			switch req.URL.Path {
			case "/api/documents/9/":
				writeJSON(w, untagged.object(req.URL.Query().Get("fields")))
				return true
			case "/api/documents/12/":
				return failOne(w, req)
			}
			return false
		}
	})
	if got := r.scan(t); got.Taken != 1 || got.Skipped != 1 || got.Failed != 2 {
		t.Fatalf("first Scan() = %+v, want one document of each outcome", got)
	}
	if err := os.Remove(r.path(taken.digest())); err != nil {
		t.Fatal(err)
	}
	if got := r.scan(t); got.Restored != 1 {
		t.Fatalf("second Scan() = %+v, want document 7 restored", got)
	}
	r.archive.update(func(a *archive) { a.visible = 10 })
	_, err := r.scanner.Scan(t.Context())
	if _, ok := errors.AsType[*paperless.ScopeError](err); !ok {
		t.Fatalf("third Scan() error = %v, want the listing refused", err)
	}

	for _, sentinel := range sentinels {
		if strings.Contains(r.log.String(), sentinel) || strings.Contains(err.Error(), sentinel) {
			t.Errorf("the log or an error repeats %q:\n%s", sentinel, r.log)
		}
	}
	for _, want := range []string{"document taken in", "paperless document skipped", "paperless document failed",
		"document file restored", "paperless scan refused"} {
		if len(r.log.named(t, want)) == 0 {
			t.Errorf("no %q event was logged, so the test checked less than it means to", want)
		}
	}
	err = filepath.WalkDir(r.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == r.dir {
			return err
		}
		name := entry.Name()
		if _, parseErr := files.ParseDigest(name); parseErr != nil && name != "sha256" && name != "tmp" {
			t.Errorf("the store holds %s, a name that is neither a digest nor one of its directories", name)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the store: %v", err)
	}
}
