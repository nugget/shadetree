package paperless

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// Interval is the time from the end of one pass to the start of the next,
// so passes never overlap. A pass with nothing new to copy sends two small
// requests.
const Interval = 15 * time.Minute

// The bounds on one pass.
const (
	// maxFailuresInARow ends a pass once that many documents have failed
	// one after another, since a paperless-ngx that fails them all, or
	// hangs on each until its time runs out, fails the rest too, and an
	// original that doesn't hash to its checksum costs a full download. A
	// document that paperless-ngx answered without failing ends the run.
	// One that cost no request, such as a held document, a remembered
	// refusal, or a listing entry without a valid checksum, leaves the run
	// as it is, since it says nothing of how paperless-ngx is doing.
	maxFailuresInARow = 3
	// staleAfter is how old a temporary file in the file store must be
	// before a pass removes it. A write that a crash or a kill interrupted
	// leaves one behind, and no write takes anywhere near this long, so a
	// file that another process may still be writing is spared.
	staleAfter = 24 * time.Hour
)

// Records is where a [Scanner] records the documents it takes in.
// *[github.com/nugget/shadetree/internal/store.Store] is one.
type Records interface {
	// Documents returns every document Shadetree holds.
	Documents(ctx context.Context) ([]document.Document, error)
	// CreateDocument records a document for files already committed to the
	// file store, as actor (0 for none), and reports whether it did. When a
	// document already holds file.SHA256, it changes nothing and returns
	// that document and false.
	CreateDocument(ctx context.Context, actor int64, f document.Fields, file document.File) (document.Document, bool, error)
}

// Files is the file store that a [Scanner] copies files into. *[files.Store]
// is one.
type Files interface {
	// Create starts a file of at most limit bytes, which nothing names
	// until its Writer commits it.
	Create(limit int64) (*files.Writer, error)
	// Size returns the size of stored file d, or an error wrapping
	// [io/fs.ErrNotExist] when the store lacks it.
	Size(d files.Digest) (int64, error)
	// RemoveStale removes the temporary files last modified before cutoff.
	RemoveStale(cutoff time.Time) (int, error)
}

// Clock is the time as a [Scanner] reads it, so a test can run passes
// without waiting for them.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// After returns a channel that receives once d has passed.
	After(d time.Duration) <-chan time.Time
}

// Scanner copies documents from paperless-ngx into Shadetree's file store
// and records them, through a [Client] whose token can see the tagged
// documents alone. Each pass lists those documents and copies the original,
// and its text, of each one whose checksum names no document yet, as
// [Scanner.Scan] describes. It keeps no cursor: the files that Shadetree
// holds are its memory, so a pass also finds a new version, a newly tagged
// document, and a file that Shadetree lost. A Scanner runs one pass at a
// time: call [Scanner.Run], or Scan from one goroutine.
type Scanner struct {
	client  *Client
	records Records
	files   Files
	clock   Clock
	logger  *slog.Logger
	// maxBytes is the largest original a pass takes in:
	// [document.MaxBytes], which only tests lower.
	maxBytes int64
	// passTime bounds a pass, so a slow paperless-ngx can't hold the
	// scanner for hours: an hour, which only tests lower. A pass cut short
	// loses nothing: each document commits on its own, and the next pass
	// lists everything again.
	passTime time.Duration
	// refused holds the checksums of originals refused for their type or
	// size. Bytes with a checksum can't change, so each is downloaded at
	// most once while the process runs, and logged once.
	refused map[files.Digest]bool
	// failing holds, for each paperless-ngx ID whose last attempt in this
	// process failed, the number of the pass that attempted it. A pass tries
	// these documents after the others, the longest untried first, so
	// documents that fail on every pass can't stop each pass before it
	// reaches a newer one, nor keep a pass that stops among them from ever
	// reaching the rest. passes counts the passes begun.
	failing map[int64]uint64
	passes  uint64
}

// NewScanner returns a Scanner that copies from client into fileStore and
// records, telling time by clock and logging to logger. It sends nothing
// until a pass runs.
func NewScanner(client *Client, records Records, fileStore Files, clock Clock, logger *slog.Logger) *Scanner {
	return &Scanner{
		client: client, records: records, files: fileStore, clock: clock, logger: logger,
		maxBytes: document.MaxBytes, passTime: time.Hour,
		refused: make(map[files.Digest]bool), failing: make(map[int64]uint64),
	}
}

// Run scans until ctx is done: the first pass at once, then each later
// pass [Interval] after the previous one ends. It logs "paperless scanner
// on" first, with the tags and the interval. A pass that panics is
// recovered and logged as "paperless scan failed", with the panic and its
// stack, and the next pass still runs, so a bug in one pass costs that pass
// alone rather than the server it runs in. Canceling ctx cancels the
// request in flight; Run returns once the pass in progress has ended.
func (s *Scanner) Run(ctx context.Context) {
	s.logger.InfoContext(ctx, "paperless scanner on", "tags", s.client.tags, "interval", Interval.String())
	for ctx.Err() == nil {
		s.scanSafely(ctx)
		select {
		case <-ctx.Done():
		case <-s.clock.After(Interval):
		}
	}
}

// scanSafely runs one pass and recovers a panic in it. A pass runs at every
// start, so a panic that ended the process would end it again each time it
// restarted, and the API with it.
func (s *Scanner) scanSafely(ctx context.Context) {
	defer func() {
		if v := recover(); v != nil {
			s.logger.ErrorContext(ctx, "paperless scan failed", "error", "the pass panicked", "panic", fmt.Sprint(v),
				"stack", string(debug.Stack()))
		}
	}()
	// Scan logs whatever went wrong, so its error has nothing more to say.
	_, _ = s.Scan(ctx)
}

// Report is what one pass found and did, as the "paperless scan" event
// logs it.
type Report struct {
	// Visible is how many documents the token sees, and InScope how many
	// carry a configured tag.
	Visible, InScope int
	// Held, Taken, Restored, Skipped, and Failed count the in-scope
	// documents by what became of them. A pass that wasn't stopped puts
	// each in exactly one.
	Held, Taken, Restored, Skipped, Failed int
	// MissingFiles counts the stored files that documents name and that the
	// file store still lacks when the pass ends.
	MissingFiles int
	// Bytes is how many bytes of originals and text the pass stored.
	Bytes int64
	// Duration is how long the pass took.
	Duration time.Duration
	// Stopped reports a pass that ended before it reached every in-scope
	// document: after too many failures in a row, when its time ran out, or
	// when its context was canceled.
	Stopped bool
	// Version is paperless-ngx's version, or "" when it didn't say.
	Version string
}

// Scan runs one pass. It removes stale temporary files from the file
// store, lists the in-scope documents, which [Client.List] checks, and then
// takes each in, document by document in ID order, except that the
// documents whose last attempt in this process failed come after the rest,
// in ID order too:
//
//   - A document whose checksum names a document whose files the store
//     holds is held, and costs no request.
//   - A new one is read with [Client.Detail], which must still show a
//     configured tag and the listed checksum, then downloaded. Its original
//     must hash to the checksum and be a PDF, JPEG, or PNG by its first
//     bytes. Its text is committed to the file store first, then the
//     original, and only then is the document recorded, so a document
//     always names durable files. A new checksum under a known ID is a new
//     document, and identical bytes under two IDs are one.
//   - A held document whose original or text the store lacks is read and
//     downloaded again, and the file put back, but its text only when
//     paperless-ngx's still hashes to it. Its record stays as it was.
//
// A document that fails, such as for a network error or a digest that
// doesn't match, fails alone. The next pass tries it again after the
// documents that didn't fail, the longest untried first, so a document that
// fails on every pass can't hold back a newer one or another that failed.
// The pass stops after three failures in a row. A document that
// paperless-ngx answered without failing ends such a run, and one that
// cost no request, such as a held document, a remembered refusal, or a
// listing entry without a valid checksum, leaves it as it is. A document
// refused for its type or size is remembered by checksum and never
// downloaded again while the process runs. A pass has an hour, within ctx.
//
// Scan logs each document taken in, restored, skipped, or failed, and each
// stored file still missing at the end, then the "paperless scan" event,
// at Warn when nothing is in scope or anything failed or is missing. It
// returns what the pass did, and a non-nil error only when the pass didn't
// run to its end: a [*ScopeError] when the listing is refused, logged as
// "paperless scan refused" with nothing downloaded, ctx's error when ctx
// ended the pass, which logs no failure, and any other failure to list,
// read the documents Shadetree holds, or check its files, logged as
// "paperless scan failed".
func (s *Scanner) Scan(ctx context.Context) (Report, error) {
	started := s.clock.Now()
	passCtx, cancel := context.WithTimeoutCause(ctx, s.passTime, errPassTime)
	defer cancel()
	s.passes++
	p := &pass{Scanner: s, number: s.passes}
	err := p.run(passCtx)
	p.report.Duration = s.clock.Now().Sub(started)
	if err == nil {
		s.logReport(ctx, p.report)
		return p.report, ctx.Err()
	}
	if ctx.Err() != nil {
		// Canceled before the pass had anything to report.
		return p.report, ctx.Err()
	}
	if scopeErr, ok := errors.AsType[*ScopeError](err); ok {
		p.report.Visible, p.report.InScope = scopeErr.Visible, scopeErr.InScope
		s.logger.ErrorContext(ctx, "paperless scan refused", "reason", scopeErr.Reason, "visible", scopeErr.Visible,
			"in_scope", scopeErr.InScope, "error", err)
		return p.report, err
	}
	s.logger.ErrorContext(ctx, "paperless scan failed", "error", err)
	return p.report, err
}

// logReport logs r as the "paperless scan" event.
func (s *Scanner) logReport(ctx context.Context, r Report) {
	level := slog.LevelInfo
	if r.InScope == 0 || r.Failed > 0 || r.MissingFiles > 0 {
		level = slog.LevelWarn
	}
	s.logger.Log(ctx, level, "paperless scan", "in_scope", r.InScope, "visible", r.Visible, "held", r.Held,
		"taken", r.Taken, "restored", r.Restored, "skipped", r.Skipped, "failed", r.Failed,
		"missing_files", r.MissingFiles, "bytes", r.Bytes, "duration_ms", r.Duration.Milliseconds(),
		"stopped", r.Stopped, "paperless_version", r.Version)
}
