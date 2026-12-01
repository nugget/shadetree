package paperless_test

import (
	"bytes"
	"crypto/rand"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/paperless"
)

// TestScanRefusesOriginalsItCantTake checks the originals that a pass
// refuses: one that doesn't hash to its checksum fails and leaves nothing
// behind, and is tried again; one listed without a valid checksum fails
// without a request; and one past the size limit, declared or not, and one
// that isn't a PDF, JPEG, or PNG, whether its bytes or its label say so,
// are skipped and never downloaded again.
func TestScanRefusesOriginalsItCantTake(t *testing.T) {
	t.Parallel()
	const limit = 64
	mismatch, declared, undeclared, gif, labeled, good := pdfDoc(7), pdfDoc(9), pdfDoc(12), pdfDoc(14), pdfDoc(16), pdfDoc(18)
	unsummed, upper := pdfDoc(20), pdfDoc(22)
	mismatch.checksum = checksumOf("bytes that paperless-ngx never serves")
	declared.original = append(slices.Clip(pdf), strings.Repeat("x", limit)...)
	undeclared.original = append(slices.Clip(pdf), strings.Repeat("y", limit)...)
	gif.original = []byte("GIF89a synthetic, listed as a PDF")
	labeled.original, labeled.mimeType = []byte("GIF89a synthetic, labeled"), "image/gif"
	unsummed.checksum = "-"
	upper.checksum = strings.ToUpper(upper.digest().String())
	r := newRig(t, mismatch, declared, undeclared, gif, labeled, good, unsummed, upper)
	paperless.SetMaxBytes(r.scanner, limit)
	r.archive.update(func(a *archive) {
		a.hook = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != "/api/documents/12/download/" {
				return false
			}
			chunked(undeclared.original).ServeHTTP(w, req)
			return true
		}
	})
	mark := r.mark()
	want := paperless.Report{Visible: 8, InScope: 8, Taken: 1, Skipped: 4, Failed: 3, Bytes: int64(len(good.original) + len(good.text)), Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("first Scan() = %+v, want %+v", got, want)
	}
	downloads := []string{"/api/documents/7/download/", "/api/documents/9/download/", "/api/documents/12/download/",
		"/api/documents/14/download/", "/api/documents/18/download/"}
	if got := r.downloadsSince(mark); !slices.Equal(got, downloads) {
		t.Errorf("the first pass downloaded %q, want %q", got, downloads)
	}
	failed := r.log.named(t, "paperless document failed")
	byFailure := byID(failed)
	for id, reason := range map[int64]string{7: "checksum_mismatch", 20: "bad_response", 22: "bad_response"} {
		if e, ok := byFailure[id]; !ok || e["reason"] != reason || e.int("status") != 0 {
			t.Errorf("document %d's failure = %v, want %s", id, e, reason)
		}
	}
	if len(failed) != 3 {
		t.Errorf("paperless document failed = %v, want documents 7, 20, and 22 alone", failed)
	}
	skips := byID(r.log.named(t, "paperless document skipped"))
	for id, reason := range map[int64]string{9: "too_large", 12: "too_large", 14: "unsupported_type", 16: "unsupported_type"} {
		if skips[id]["reason"] != reason {
			t.Errorf("document %d's skip = %v, want %s", id, skips[id], reason)
		}
	}
	if stored := r.documents(t); len(stored) != 1 || paperlessID(stored[0]) != 18 {
		t.Errorf("the store holds %+v, want document 18 alone", stored)
	}
	if r.stored(t, mismatch.digest()) != nil || len(r.listDir(t, "sha256")) != 2 || len(r.listDir(t, "tmp")) != 0 {
		t.Errorf("the store holds %q and tmp/ %q, want document 18's two files alone", r.listDir(t, "sha256"), r.listDir(t, "tmp"))
	}

	mark = r.mark()
	want = paperless.Report{Visible: 8, InScope: 8, Held: 1, Skipped: 4, Failed: 3, Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}
	if got := r.downloadsSince(mark); !slices.Equal(got, downloads[:1]) {
		t.Errorf("the second pass downloaded %q, want document 7's alone, to try it again", got)
	}
	for _, request := range r.requestsSince(0) {
		if strings.HasPrefix(request, "/api/documents/20/") || strings.HasPrefix(request, "/api/documents/22/") {
			t.Errorf("a pass sent %s for a document listed without a valid checksum", request)
		}
	}
	if skipped := r.log.named(t, "paperless document skipped"); len(skipped) != 4 {
		t.Errorf("%d skips logged after two passes, want each refusal logged once", len(skipped))
	}
}

// TestScanLeavesOutTextItCantKeep checks that text past its cap, or in a
// detail past its own, is left out while the original is taken in, and
// that the event says what became of each text.
func TestScanLeavesOutTextItCantKeep(t *testing.T) {
	t.Parallel()
	long, huge, none, kept := pdfDoc(7), pdfDoc(9), pdfDoc(12), pdfDoc(14)
	long.text = strings.Repeat("x", 1001)
	// JSON escapes each newline in two bytes, so this detail passes its
	// cap though the text alone would fit.
	huge.text = strings.Repeat("\n", 1000)
	none.text = ""
	r := newRig(t, long, huge, none, kept)
	limits := paperless.DefaultLimits()
	limits.TextBytes, limits.DetailBytes = 1000, 2000
	paperless.SetLimits(r.client, limits)
	var size int64
	for _, d := range []doc{long, huge, none, kept} {
		size += int64(len(d.original))
	}
	size += int64(len(kept.text))
	if got, want := r.scan(t), (paperless.Report{Visible: 4, InScope: 4, Taken: 4, Bytes: size, Version: "3.5.1"}); got != want {
		t.Errorf("Scan() = %+v, want %+v", got, want)
	}
	taken := byID(r.log.named(t, "document taken in"))
	for id, text := range map[int64]string{7: "too_large", 9: "too_large", 12: "none", 14: "stored"} {
		if taken[id]["text"] != text {
			t.Errorf("document %d taken in = %v, want its text %s", id, taken[id], text)
		}
	}
	stored := r.documents(t)
	if len(stored) != 4 || stored[0].TextSHA256 != nil || stored[1].TextSHA256 != nil || stored[2].TextSHA256 != nil ||
		stored[3].TextSHA256 == nil || *stored[3].TextSHA256 != textOf(kept.text) {
		t.Errorf("the store holds %+v, want text for document 14 alone", stored)
	}
	if detail := r.requestsSince(0); !slices.Contains(detail, "/api/documents/9/?fields=id,tags,versions") {
		t.Errorf("the pass sent %q, want document 9 read again without its text", detail)
	}
}

// TestScanRestoresLostFiles loses files that held documents name, then
// checks that the next pass puts back each one that paperless-ngx still
// serves, without a new record or event, and reports the rest as missing.
func TestScanRestoresLostFiles(t *testing.T) {
	t.Parallel()
	deleted, truncated, lostText, changedText, unlisted := pdfDoc(7), pdfDoc(9), pdfDoc(12), pdfDoc(14), pdfDoc(16)
	r := newRig(t, deleted, truncated, lostText, changedText, unlisted)
	if got := r.scan(t); got.Taken != 5 {
		t.Fatalf("first Scan() = %+v, want 5 taken", got)
	}
	docs, events := r.documents(t), r.events(t)
	for _, name := range []string{r.path(deleted.digest()), r.path(textOf(lostText.text)), r.path(textOf(changedText.text)),
		r.path(unlisted.digest())} {
		if err := os.Remove(name); err != nil {
			t.Fatalf("remove a stored file: %v", err)
		}
	}
	if err := os.WriteFile(r.path(truncated.digest()), truncated.original[:5], 0o600); err != nil {
		t.Fatalf("truncate a stored file: %v", err)
	}
	// paperless-ngx reads one document's text again, and no longer lists
	// another.
	r.archive.update(func(a *archive) {
		a.docs[3].text += " read again"
		a.docs = a.docs[:4]
	})

	mark := r.mark()
	want := paperless.Report{Visible: 4, InScope: 4, Held: 1, Restored: 3, MissingFiles: 2,
		Bytes: int64(len(deleted.original) + len(truncated.original) + len(lostText.text)), Version: "3.5.1"}
	if got := r.scan(t); got != want {
		t.Errorf("second Scan() = %+v, want %+v", got, want)
	}
	if !bytes.Equal(r.stored(t, deleted.digest()), deleted.original) || !bytes.Equal(r.stored(t, truncated.digest()), truncated.original) ||
		string(r.stored(t, textOf(lostText.text))) != lostText.text {
		t.Error("the pass didn't restore every file that paperless-ngx still serves")
	}
	if r.stored(t, textOf(changedText.text)) != nil || r.stored(t, unlisted.digest()) != nil {
		t.Error("the pass stored a file that paperless-ngx no longer serves")
	}
	if got := r.downloadsSince(mark); !slices.Equal(got, []string{"/api/documents/7/download/", "/api/documents/9/download/"}) {
		t.Errorf("the pass downloaded %q, want the two lost originals", got)
	}
	if got := r.documents(t); !reflect.DeepEqual(got, docs) || r.events(t) != events {
		t.Errorf("restoring changed the documents or their events: %+v", got)
	}
	restored := byID(r.log.named(t, "document file restored"))
	for i, id := range []int64{7, 9, 12} {
		if e, ok := restored[id]; !ok || e.int("document_id") != docs[i].ID {
			t.Errorf("document file restored for %d = %v, want document %d", id, e, docs[i].ID)
		}
	}
	missing := r.log.named(t, "stored file missing")
	if len(missing) != 2 ||
		missing[0].int("document_id") != docs[3].ID || missing[0]["file_sha256"] != textOf(changedText.text).String() ||
		missing[1].int("document_id") != docs[4].ID || missing[1]["file_sha256"] != unlisted.digest().String() ||
		missing[0]["level"] != "ERROR" {
		t.Errorf("stored file missing = %v, want document 14's text and document 16's original, at ERROR", missing)
	}
	if scans := r.log.named(t, "paperless scan"); scans[len(scans)-1]["level"] != "WARN" {
		t.Errorf("the pass that found files missing logged %v, want it at WARN", scans[len(scans)-1])
	}
}

// TestScanRemovesStaleTemporaryFiles checks that each pass removes the
// temporary files that interrupted writes left more than a day before, and
// spares a newer one, which another process may still be writing.
func TestScanRemovesStaleTemporaryFiles(t *testing.T) {
	t.Parallel()
	r := newRigWith(t, noDocuments{noRecords{t}})
	stale, fresh := rand.Text(), rand.Text()
	for _, name := range []string{stale, fresh} {
		if err := os.WriteFile(filepath.Join(r.dir, "tmp", name), []byte("an interrupted write"), 0o600); err != nil {
			t.Fatalf("write a temporary file: %v", err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(filepath.Join(r.dir, "tmp", stale), old, old); err != nil {
		t.Fatalf("age a temporary file: %v", err)
	}
	r.scan(t)
	if got := r.listDir(t, "tmp"); !slices.Equal(got, []string{fresh}) {
		t.Errorf("tmp/ holds %q after a pass, want the fresh file %s alone", got, fresh)
	}
}
