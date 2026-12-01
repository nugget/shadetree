package paperless

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// The reasons that "paperless document skipped" and "paperless document
// failed" give, for logs.
const (
	// A document is skipped when it went to the trash after it was listed,
	// lost its last configured tag, or changed between its listing and its
	// detail, which the next pass sees. One whose original passes the size
	// limit or is of a type intake doesn't take is skipped and remembered.
	reasonGone            = "gone"
	reasonLeftScope       = "left_scope"
	reasonChanged         = "changed"
	reasonTooLarge        = "too_large"
	reasonUnsupportedType = "unsupported_type"
	// A document fails when paperless-ngx answers with another status than
	// 200 or 404, or with an answer its API doesn't give; when a request
	// doesn't complete, for the network or a time limit; when its bytes
	// don't hash to their checksum; or when the file store or the database
	// fails it.
	reasonStatus           = "status"
	reasonBadResponse      = "bad_response"
	reasonNetwork          = "network"
	reasonChecksumMismatch = "checksum_mismatch"
	reasonFileStore        = "file_store"
	reasonDatabase         = "database"
)

// What "document taken in" says of a document's text.
const (
	textStored   = "stored"
	textNone     = "none"
	textTooLarge = "too_large"
)

// pass is one run of [Scanner.Scan]: what Shadetree holds, and what the
// pass has counted.
type pass struct {
	*Scanner
	// number is the pass's number among the Scanner's passes, from 1.
	number uint64
	report Report
	// docs are the documents Shadetree held when the pass began, in ID
	// order, and byFile each document by its original's digest, which grows
	// as the pass takes documents in.
	docs   []document.Document
	byFile map[files.Digest]document.Document
	// present reports, for each stored file that a document names, whether
	// the store holds it: an original at its recorded size, and a text at
	// all.
	present map[files.Digest]bool
	// inARow is the run of failures so far, as each outcome's [runEffect]
	// counts it.
	inARow int
}

// run is Scan's pass, within ctx. It returns an error when the pass can't
// begin; once the documents are being taken in, each one's failure is its
// own, and a pass that ends early says so in its report.
func (p *pass) run(ctx context.Context) error {
	if _, err := p.files.RemoveStale(p.clock.Now().Add(-staleAfter)); err != nil {
		return fmt.Errorf("remove stale temporary files: %w", err)
	}
	listing, err := p.client.List(ctx)
	if err != nil {
		return err
	}
	p.report.Visible, p.report.InScope, p.report.Version = listing.Visible, len(listing.Documents), listing.Version
	if p.docs, err = p.records.Documents(ctx); err != nil {
		return fmt.Errorf("read the documents Shadetree holds: %w", err)
	}
	if err := p.checkFiles(); err != nil {
		return err
	}
	for _, listed := range p.order(listing.Documents) {
		if ctx.Err() != nil || p.inARow >= maxFailuresInARow {
			p.report.Stopped = true
			break
		}
		o := p.document(ctx, listed)
		if o.kind == kindFailed && canceled(ctx) {
			// The pass was canceled under the document, which didn't fail.
			p.report.Stopped = true
			break
		}
		p.count(ctx, listed, o)
	}
	if !canceled(ctx) {
		p.reportMissing(ctx)
	}
	return nil
}

// errPassTime is the cause of a pass's context ending when the pass runs out
// of time. It wraps [context.DeadlineExceeded], as the end of any other time
// limit does, so the client reports a request that it cut short as a time
// limit, and the document fails for the network rather than for an answer
// that the client couldn't read.
var errPassTime = fmt.Errorf("the pass ran out of time: %w", context.DeadlineExceeded)

// canceled reports whether ctx, a pass's context, ended before the pass ran
// out of time: whoever runs the pass canceled it, so a request that it cut
// short is no document's failure.
func canceled(ctx context.Context) bool {
	return ctx.Err() != nil && !errors.Is(context.Cause(ctx), errPassTime)
}

// order returns documents, which are in ID order, with the ones whose last
// attempt failed moved after the rest. Those go the longest untried first,
// then in ID order, so when a run of failures stops a pass among them, the
// ones it didn't reach come first in the next pass.
func (p *pass) order(documents []Document) []Document {
	ordered := make([]Document, 0, len(documents))
	var failing []Document
	for _, d := range documents {
		if _, failed := p.failing[d.ID]; failed {
			failing = append(failing, d)
			continue
		}
		ordered = append(ordered, d)
	}
	slices.SortStableFunc(failing, func(a, b Document) int { return cmp.Compare(p.failing[a.ID], p.failing[b.ID]) })
	return append(ordered, failing...)
}

// checkFiles finds which of the stored files that the held documents name
// the store holds. A failure other than a missing file is the store's, and
// ends the pass, since every document would fail on it.
func (p *pass) checkFiles() error {
	p.byFile = make(map[files.Digest]document.Document, len(p.docs))
	p.present = make(map[files.Digest]bool, 2*len(p.docs))
	for _, doc := range p.docs {
		p.byFile[doc.SHA256] = doc
		size, found, err := p.stored(doc.SHA256)
		if err != nil {
			return fmt.Errorf("check document %d's original: %w", doc.ID, err)
		}
		p.present[doc.SHA256] = found && size == doc.ByteSize
		if doc.TextSHA256 == nil {
			continue
		}
		// Two documents can share a text, which only one need check.
		if _, checked := p.present[*doc.TextSHA256]; !checked {
			_, found, err := p.stored(*doc.TextSHA256)
			if err != nil {
				return fmt.Errorf("check document %d's text: %w", doc.ID, err)
			}
			p.present[*doc.TextSHA256] = found
		}
	}
	return nil
}

// stored returns the size of stored file d, and whether the store holds
// it. Its error is the store failing, never the file missing.
func (p *pass) stored(d files.Digest) (int64, bool, error) {
	size, err := p.files.Size(d)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	return size, true, nil
}

// whole reports whether the store holds every file that doc names.
func (p *pass) whole(doc document.Document) bool {
	return p.present[doc.SHA256] && (doc.TextSHA256 == nil || p.present[*doc.TextSHA256])
}

// document takes in, or restores, one listed document, and says what became
// of it.
func (p *pass) document(ctx context.Context, listed Document) outcome {
	doc, known := p.byFile[listed.Checksum]
	switch {
	case listed.Checksum.IsZero():
		o := failure(reasonBadResponse, 0,
			fmt.Errorf("document %d: %w: the listing gives no SHA-256 checksum for its original", listed.ID, ErrBadResponse))
		// It cost no request, so it says nothing of how paperless-ngx is
		// doing now.
		o.run = keepsRun
		return o
	case known && p.whole(doc):
		return outcome{kind: kindHeld}
	case known:
		return p.restore(ctx, listed, doc)
	case p.refused[listed.Checksum]:
		return outcome{kind: kindSkipped, quiet: true}
	case listed.MimeType != "" && !document.ContentType(listed.MimeType).Valid():
		// paperless-ngx's type is only a label, but one it gives for other
		// bytes rules the document out without a request.
		return outcome{kind: kindSkipped, reason: reasonUnsupportedType, refuse: true}
	}
	return p.takeIn(ctx, listed)
}

// outcomeKind is what became of one listed document.
type outcomeKind int

// The kinds of outcome, each counted under its name in a [Report].
const (
	kindHeld outcomeKind = iota
	kindTaken
	kindRestored
	kindSkipped
	kindFailed
)

// runEffect is what one document's outcome does to the pass's run of
// failures, which stops the pass at [maxFailuresInARow].
type runEffect int

// The effects an outcome can have on the run of failures.
const (
	// keepsRun leaves the run as it is: the outcome cost no request, so it
	// says nothing of how paperless-ngx is doing.
	keepsRun runEffect = iota
	// endsRun ends the run: paperless-ngx answered, and the document didn't
	// fail, whether it was taken in or skipped.
	endsRun
	// addsToRun adds to the run: the document failed after it cost a
	// request.
	addsToRun
)

// outcome is what became of one listed document, and what its log event
// says.
type outcome struct {
	kind outcomeKind
	// reason says why a document was skipped or failed, and status is the
	// HTTP status that failed it, or 0.
	reason string
	status int
	err    error
	// refuse marks a skipped document whose checksum is remembered, and
	// quiet one that was remembered before, which is counted but not
	// logged again.
	refuse, quiet bool
	// run is what the outcome does to the run of failures.
	run runEffect
	// doc is the document taken in or restored, and text what became of
	// the text of one taken in.
	doc  document.Document
	text string
}

// failure returns the outcome of a document that failed after it cost a
// request, which adds to the run of failures.
func failure(reason string, status int, err error) outcome {
	return outcome{kind: kindFailed, reason: reason, status: status, err: err, run: addsToRun}
}

// count adds o, the outcome of listed, to the report and to the run of
// failures, remembers whether listed failed, and logs the outcome.
func (p *pass) count(ctx context.Context, listed Document, o outcome) {
	switch o.run {
	case addsToRun:
		p.inARow++
	case endsRun:
		p.inARow = 0
	}
	if o.kind == kindFailed {
		p.failing[listed.ID] = p.number
	} else {
		delete(p.failing, listed.ID)
	}
	switch o.kind {
	case kindHeld:
		p.report.Held++
	case kindTaken:
		p.report.Taken++
		p.logger.InfoContext(ctx, "document taken in", "document_id", o.doc.ID, "paperless_id", listed.ID,
			"content_type", string(o.doc.ContentType), "byte_size", o.doc.ByteSize, "text", o.text)
	case kindRestored:
		p.report.Restored++
		p.logger.InfoContext(ctx, "document file restored", "document_id", o.doc.ID, "paperless_id", listed.ID)
	case kindSkipped:
		p.report.Skipped++
		if o.refuse {
			p.refused[listed.Checksum] = true
		}
		if !o.quiet {
			p.logger.WarnContext(ctx, "paperless document skipped", "paperless_id", listed.ID, "reason", o.reason)
		}
	case kindFailed:
		p.report.Failed++
		p.logger.WarnContext(ctx, "paperless document failed", "paperless_id", listed.ID, "reason", o.reason,
			"status", o.status, "error", o.err)
	}
}

// reportMissing logs each stored file that a held document names and the
// store still lacks, once, under the first document that names it. A file
// that paperless-ngx no longer serves stays missing until it is copied
// back from the backups.
func (p *pass) reportMissing(ctx context.Context) {
	reported := make(map[files.Digest]bool)
	for _, doc := range p.docs {
		names := []files.Digest{doc.SHA256}
		if doc.TextSHA256 != nil {
			names = append(names, *doc.TextSHA256)
		}
		for _, name := range names {
			if p.present[name] || reported[name] {
				continue
			}
			reported[name] = true
			p.report.MissingFiles++
			p.logger.ErrorContext(ctx, "stored file missing", "document_id", doc.ID, "file_sha256", name.String())
		}
	}
}
