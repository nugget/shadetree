package paperless

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/nugget/shadetree/internal/files"
)

// Detail is what [Client.Detail] reads of one document, as paperless-ngx
// holds it now.
type Detail struct {
	// ID is the document's paperless-ngx ID, as asked for.
	ID int64
	// Tagged reports whether the document still carries any of the
	// configured tags.
	Tagged bool
	// Checksum is the SHA-256 that paperless-ngx records for the original
	// of the document's newest version. It is never the zero Digest.
	Checksum files.Digest
	// Text is paperless-ngx's text for that version, such as its OCR, in
	// valid UTF-8: any invalid UTF-8 in it has become U+FFFD. The text and
	// Checksum come from one answer, so the text belongs to the file that
	// Checksum names. Text is "" when paperless-ngx has none, and when
	// TextTooLarge. It never belongs in a log or an error.
	Text string
	// TextTooLarge reports text that Detail left out for its size: text of
	// more than [document.MaxTextBytes], or an answer past its 32 MiB cap.
	TextTooLarge bool
}

// LogValue logs d without its text, as the text's length alone, so a
// Detail can't carry a document's text into a log.
func (d Detail) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Int64("id", d.ID),
		slog.Bool("tagged", d.Tagged),
		slog.String("checksum", d.Checksum.String()),
		slog.Int("text_bytes", len(d.Text)),
		slog.Bool("text_too_large", d.TextTooLarge),
	)
}

// Detail reads document id as paperless-ngx holds it now: whether it still
// carries a configured tag, its newest version's checksum, and that
// version's text. A caller compares the checksum with the listed one before
// it downloads, since a document can change after it is listed.
//
// Text longer than [document.MaxTextBytes] is left out, and so is text in
// an answer past its 32 MiB cap: Detail then reads the document again
// without its text, under a 1 MiB cap, and checks that answer the same way.
// Either way TextTooLarge is set.
//
// A document that went to the trash after it was listed, or that the token
// can no longer see, is a [*StatusError] with status 404. Other errors wrap
// a [*StatusError], [ErrBadResponse], or the failure to reach paperless-ngx.
// An answer for another document, or without a SHA-256 for the newest
// version, is a bad response. Each request has a minute, within ctx.
func (c *Client) Detail(ctx context.Context, id int64) (Detail, error) {
	if id < 1 {
		return Detail{}, fmt.Errorf("read document %d: document IDs are positive", id)
	}
	d, err := c.detail(ctx, id, true)
	if errors.Is(err, errOverCap) {
		// The text is what makes a detail large, so the document is read
		// again without it.
		d, err = c.detail(ctx, id, false)
		d.TextTooLarge = true
	}
	if err != nil {
		return Detail{}, err
	}
	return d, nil
}

// detail reads document id once, with its text or without it.
func (c *Client) detail(ctx context.Context, id int64, withText bool) (Detail, error) {
	what, fields, limit := fmt.Sprintf("read document %d", id), "id,tags,versions,content", c.limits.detail
	if !withText {
		what, fields, limit = fmt.Sprintf("read document %d without its text", id), "id,tags,versions", c.limits.slimDetail
	}
	ctx, cancel := context.WithTimeout(ctx, c.limits.detailTime)
	defer cancel()
	var answer struct {
		ID       int64         `json:"id"`
		Tags     []int64       `json:"tags"`
		Versions []versionInfo `json:"versions"`
		// Content is a pointer, so an answer without it is refused rather
		// than read as a document without text, whose text would then never
		// be copied.
		Content *string `json:"content"`
	}
	ref := &url.URL{Path: "api/documents/" + strconv.FormatInt(id, 10) + "/", RawQuery: "fields=" + fields}
	if _, err := c.getJSON(ctx, ref, limit, &answer); err != nil {
		return Detail{}, fmt.Errorf("%s: %w", what, err)
	}
	checksum := newest(answer.Versions)
	switch {
	case answer.ID != id:
		return Detail{}, fmt.Errorf("%s: %w: the answer is for another document", what, ErrBadResponse)
	case checksum.IsZero():
		return Detail{}, fmt.Errorf("%s: %w: the newest version has no SHA-256 checksum", what, ErrBadResponse)
	case withText && answer.Content == nil:
		return Detail{}, fmt.Errorf("%s: %w: the answer has no text field", what, ErrBadResponse)
	}
	d := Detail{ID: id, Tagged: c.tagged(answer.Tags), Checksum: checksum}
	if withText {
		if len(*answer.Content) > c.limits.text {
			d.TextTooLarge = true
		} else {
			d.Text = *answer.Content
		}
	}
	return d, nil
}

// Original is a document's original file as [Client.Download] streams it.
// It belongs to one goroutine: read it to the end, then Close it.
type Original struct {
	// Size is the size that paperless-ngx declared for the file, which is
	// at most the limit Download was given, or -1 when it declared none.
	// A body shorter than its declared size fails to read.
	Size int64

	id     int64
	body   io.ReadCloser
	cancel context.CancelFunc
	// request is the download's request, whose context tells a body that
	// ended from one that its time limit or cancellation cut short.
	request *http.Request
	// left is how many more bytes may be read before the limit.
	left int64
	// err is what every later Read returns: io.EOF at the end, or the
	// failure that ended the stream.
	err    error
	closed bool
}

// Download starts streaming document id's original, the file that the
// newest version's checksum describes, for the caller to hash and store.
// The caller checks what it read against the checksum, and Closes the
// Original even when Read fails.
//
// An original that declares more than limit bytes is refused before any
// of it is read, with an error wrapping [files.ErrTooLarge], and one that
// goes past limit without declaring its size fails the same way at the
// first byte past it. So a [files.Writer] with the same limit never sees
// more than it takes. Other errors wrap a [*StatusError], [ErrBadResponse]
// for an encoded or malformed answer, or the failure to reach
// paperless-ngx. The download, its body included, has 10 minutes, within
// ctx.
func (c *Client) Download(ctx context.Context, id, limit int64) (*Original, error) {
	what := fmt.Sprintf("download document %d's original", id)
	switch {
	case id < 1:
		return nil, fmt.Errorf("%s: document IDs are positive", what)
	case limit < 0:
		return nil, fmt.Errorf("%s: the limit must not be negative", what)
	}
	ctx, cancel := context.WithTimeout(ctx, c.limits.downloadTime)
	// original=true must be spelled exactly so: paperless-ngx serves its
	// archived copy for any other value.
	response, err := c.get(ctx, &url.URL{Path: "api/documents/" + strconv.FormatInt(id, 10) + "/download/", RawQuery: "original=true"})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	err = checkAnswer(response)
	if err == nil && response.ContentLength > limit {
		err = fmt.Errorf("it declares %d bytes, over the %d-byte limit: %w", response.ContentLength, limit, files.ErrTooLarge)
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", what, err)
		if closeErr := response.Body.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("%s: close the answer: %w", what, withoutAnswer(closeErr)))
		}
		cancel()
		return nil, err
	}
	return &Original{
		Size: response.ContentLength, id: id, body: response.Body, cancel: cancel, request: response.Request, left: limit,
	}, nil
}

// Read reads the original's next bytes. It returns io.EOF itself at the
// end, unless the download's time ran out or its context was canceled
// first: net/http can end a body cut short as though it were whole, so the
// end then fails with the context's error. Past the limit that Download
// was given, it returns the bytes up to the limit and an error wrapping
// [files.ErrTooLarge]. Any other failure, such as the download's time
// running out, or an [ErrBadResponse] for a body that net/http can't
// parse, says which download failed. After an error or Close, every Read
// returns an error.
func (o *Original) Read(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	// One byte more than the limit allows shows whether the file goes past
	// it. Comparing with left, not left+1, can't overflow.
	if int64(len(p)) > o.left {
		p = p[:o.left+1]
	}
	n, err := o.body.Read(p)
	if int64(n) > o.left {
		o.err = fmt.Errorf("download document %d's original: it is larger than its limit: %w", o.id, files.ErrTooLarge)
		n, o.left = int(o.left), 0
		return n, o.err
	}
	o.left -= int64(n)
	switch {
	case err == nil:
		return n, nil
	case errors.Is(err, io.EOF):
		o.err = io.EOF
		if cut := cutShort(o.request.Context()); cut != nil {
			o.err = fmt.Errorf("download document %d's original: %w", o.id, withoutAnswer(cut))
		}
	default:
		o.err = fmt.Errorf("download document %d's original: %w", o.id, withoutAnswer(err))
	}
	return n, o.err
}

// Close ends the download and frees its connection. It is safe to call
// more than once; only the first call does anything.
func (o *Original) Close() error {
	if o.closed {
		return nil
	}
	o.closed = true
	if o.err == nil || errors.Is(o.err, io.EOF) {
		o.err = fmt.Errorf("download document %d's original: %w", o.id, fs.ErrClosed)
	}
	err := o.body.Close()
	o.cancel()
	if err != nil {
		return fmt.Errorf("download document %d's original: close the answer: %w", o.id, withoutAnswer(err))
	}
	return nil
}
