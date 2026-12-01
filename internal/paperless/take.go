package paperless

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// takeIn copies listed, a document whose checksum names no document yet:
// it reads the document's detail, downloads its original and checks it,
// commits its text and then the original to the file store, and only then
// records the document, so the record never names a file that a crash
// could lose. A failure at any step leaves at most a stored file that
// nothing names, which the next pass adopts when it takes the document in.
func (p *pass) takeIn(ctx context.Context, listed Document) (o outcome) {
	detail, o, ok := p.detail(ctx, listed)
	if !ok {
		return o
	}
	original, contentType, o, ok := p.download(ctx, listed)
	if !ok {
		return o
	}
	defer func() { o = closeWriter(listed.ID, original, o) }()
	var text *files.Digest
	textState := textNone
	if detail.TextTooLarge {
		textState = textTooLarge
	}
	if detail.Text != "" {
		d, size, _, err := p.storeText(detail.Text, nil)
		if err != nil {
			return failure(reasonFileStore, 0, fmt.Errorf("document %d: store its text: %w", listed.ID, err))
		}
		text, textState = &d, textStored
		p.report.Bytes += size
	}
	if _, err := original.Commit(); err != nil {
		return failure(reasonFileStore, 0, fmt.Errorf("document %d: store its original: %w", listed.ID, err))
	}
	p.report.Bytes += original.Size()
	id := listed.ID
	doc, created, err := p.records.CreateDocument(ctx, 0, document.Fields{PaperlessID: &id}, document.File{
		SHA256: listed.Checksum, ContentType: contentType, ByteSize: original.Size(), TextSHA256: text,
	})
	if err != nil {
		return failure(reasonDatabase, 0, fmt.Errorf("document %d: record it: %w", listed.ID, err))
	}
	// A later document with the same bytes is held, not downloaded again.
	p.byFile[doc.SHA256] = doc
	p.present[doc.SHA256] = true
	if text != nil {
		p.present[*text] = true
	}
	if !created {
		// Another writer recorded the file first, so it was held.
		return outcome{kind: kindHeld, run: endsRun}
	}
	return outcome{kind: kindTaken, doc: doc, text: textState, run: endsRun}
}

// restore puts back the files that doc, a document Shadetree holds, names
// and the store lacks, from listed, the same original in paperless-ngx:
// the original by downloading it again, and the text when paperless-ngx's
// still hashes to doc's. The record stays as it is, so no event is written.
// A text that changed since stays missing, for reportMissing to report;
// when nothing else was missing, the document counts as held, since its
// original is.
func (p *pass) restore(ctx context.Context, listed Document, doc document.Document) (o outcome) {
	detail, o, ok := p.detail(ctx, listed)
	if !ok {
		return o
	}
	var original *files.Writer
	if !p.present[doc.SHA256] {
		w, _, refusal, ok := p.download(ctx, listed)
		if !ok {
			return refusal
		}
		original = w
		defer func() { o = closeWriter(listed.ID, original, o) }()
	}
	put := false
	if doc.TextSHA256 != nil && !p.present[*doc.TextSHA256] && detail.Text != "" {
		_, size, committed, err := p.storeText(detail.Text, doc.TextSHA256)
		if err != nil {
			return failure(reasonFileStore, 0, fmt.Errorf("document %d: restore its text: %w", listed.ID, err))
		}
		if committed {
			p.present[*doc.TextSHA256], put = true, true
			p.report.Bytes += size
		}
	}
	if original != nil {
		if _, err := original.Commit(); err != nil {
			return failure(reasonFileStore, 0, fmt.Errorf("document %d: restore its original: %w", listed.ID, err))
		}
		p.present[doc.SHA256], put = true, true
		p.report.Bytes += original.Size()
	}
	if !put {
		return outcome{kind: kindHeld, run: endsRun}
	}
	return outcome{kind: kindRestored, doc: doc, run: endsRun}
}

// detail reads listed's detail, which must still carry a configured tag
// and give the listed checksum, since the text it holds belongs to the
// version that checksum names. ok is false when it doesn't, or the request
// fails, and o then says what became of the document.
func (p *pass) detail(ctx context.Context, listed Document) (_ Detail, o outcome, ok bool) {
	detail, err := p.client.Detail(ctx, listed.ID)
	switch {
	case err != nil:
		return Detail{}, outcomeOf(err), false
	case !detail.Tagged:
		return Detail{}, outcome{kind: kindSkipped, reason: reasonLeftScope, run: endsRun}, false
	case detail.Checksum != listed.Checksum:
		return Detail{}, outcome{kind: kindSkipped, reason: reasonChanged, run: endsRun}, false
	}
	return detail, outcome{}, true
}

// download streams listed's original into a new file in the store and
// checks it: it must hash to the listed checksum, and be a type that intake
// takes by its first bytes. It returns the Writer uncommitted, with the
// file's type, for the caller to commit and close. ok is false when the
// document was skipped or failed, as o says; download has then closed the
// Writer, which removed the file.
func (p *pass) download(ctx context.Context, listed Document) (_ *files.Writer, _ document.ContentType, o outcome, ok bool) {
	original, err := p.client.Download(ctx, listed.ID, p.maxBytes)
	if err != nil {
		return nil, "", outcomeOf(err), false
	}
	w, err := p.files.Create(p.maxBytes)
	if err != nil {
		err = &storeError{err: fmt.Errorf("document %d: start a file for its original: %w", listed.ID, err)}
		return nil, "", outcomeOf(errors.Join(err, original.Close())), false
	}
	_, err = io.Copy(storeWriter{w: w}, original)
	err = errors.Join(err, original.Close())
	contentType, sniffed := document.Sniff(w.Head())
	switch {
	case err != nil:
		o = outcomeOf(err)
	case w.Digest() != listed.Checksum:
		o = failure(reasonChecksumMismatch, 0,
			fmt.Errorf("document %d: its original's SHA-256 is not the checksum paperless-ngx lists for it", listed.ID))
	case !sniffed:
		o = outcome{kind: kindSkipped, reason: reasonUnsupportedType, refuse: true, run: endsRun}
	default:
		return w, contentType, outcome{}, true
	}
	return nil, "", closeWriter(listed.ID, w, o), false
}

// storeText writes text to a new file in the store, and commits it unless
// want is set and the text doesn't hash to it. It returns the digest and
// size of the text, and whether it committed it.
func (p *pass) storeText(text string, want *files.Digest) (files.Digest, int64, bool, error) {
	w, err := p.files.Create(document.MaxTextBytes)
	if err != nil {
		return files.Digest{}, 0, false, err
	}
	_, err = io.WriteString(w, text)
	d, committed := w.Digest(), false
	if err == nil && (want == nil || d == *want) {
		_, err = w.Commit()
		committed = err == nil
	}
	if err := errors.Join(err, w.Close()); err != nil {
		return files.Digest{}, 0, false, err
	}
	return d, w.Size(), committed, nil
}

// closeWriter closes w, which removes its file unless it was committed, and
// returns o, the outcome of document id, unless the close fails: a file may
// then be left in tmp/, until a later pass removes it as stale, and the
// document fails as the file store's.
func closeWriter(id int64, w *files.Writer, o outcome) outcome {
	if err := w.Close(); err != nil {
		return failure(reasonFileStore, 0, errors.Join(o.err, fmt.Errorf("document %d: close a file: %w", id, err)))
	}
	return o
}

// outcomeOf says what became of a document whose request to paperless-ngx,
// or the copy of the answer into the store, failed with err.
func outcomeOf(err error) outcome {
	statusErr, isStatus := errors.AsType[*StatusError](err)
	_, isStore := errors.AsType[*storeError](err)
	switch {
	case errors.Is(err, files.ErrTooLarge):
		return outcome{kind: kindSkipped, reason: reasonTooLarge, refuse: true, run: endsRun}
	case isStatus && statusErr.StatusCode == http.StatusNotFound:
		return outcome{kind: kindSkipped, reason: reasonGone, run: endsRun}
	case isStatus:
		return failure(reasonStatus, statusErr.StatusCode, err)
	case isStore:
		return failure(reasonFileStore, 0, err)
	case errors.Is(err, ErrBadResponse):
		return failure(reasonBadResponse, 0, err)
	}
	return failure(reasonNetwork, 0, err)
}

// storeWriter writes to a file in the store, marking its failures as the
// store's, so a copy that fails tells them from the download's. Passing
// the limit stays [files.ErrTooLarge], the original's own failure.
type storeWriter struct{ w *files.Writer }

// Write writes b to the file.
func (s storeWriter) Write(b []byte) (int, error) {
	n, err := s.w.Write(b)
	if err != nil && !errors.Is(err, files.ErrTooLarge) {
		err = &storeError{err: err}
	}
	return n, err
}

// storeError marks a failure of the file store.
type storeError struct{ err error }

// Error returns the store's own error text.
func (e *storeError) Error() string { return e.err.Error() }

// Unwrap returns the store's error.
func (e *storeError) Unwrap() error { return e.err }
