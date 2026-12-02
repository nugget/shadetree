package paperless

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
)

// The headers that every request carries besides the token.
const (
	// accept asks for version 10 of paperless-ngx's REST API, whose answers
	// this package reads. A paperless-ngx that no longer speaks it answers
	// 406.
	accept = "application/json; version=10"
	// identity asks for every body as it is stored. paperless-ngx would
	// otherwise gzip a PDF, which would then no longer match its checksum.
	identity = "identity"
)

// errOverCap marks an answer refused for its size. [Client.Detail] asks
// again without the text when a detail is refused for it.
var errOverCap = errors.New("over its cap")

// get sends a GET for ref, a path and query relative to the base URL, with
// the headers that every request carries. The caller closes the answer's
// body. An error never holds the URL, whose query names the tags, nor
// anything the answer said.
func (c *Client) get(ctx context.Context, ref *url.URL) (*http.Response, error) {
	// connected is set once the request has its connection, dialed and
	// through TLS. A failure before then is a failure to reach
	// paperless-ngx, which keeps Go's description; one after it may be an
	// answer that Go would quote.
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.ResolveReference(ref).String(), nil)
	if err != nil {
		return nil, withoutURL(err)
	}
	request.Header.Set("Authorization", c.authorization)
	request.Header.Set("Accept", accept)
	request.Header.Set("Accept-Encoding", identity)
	response, err := c.http.Do(request)
	switch {
	case err == nil:
		return response, nil
	case connected.Load():
		return nil, withoutAnswer(err)
	}
	return nil, withoutURL(err)
}

// getJSON sends a GET for ref and decodes its answer, which must be JSON of
// at most limit bytes, into dst. It returns the answer's header.
func (c *Client) getJSON(ctx context.Context, ref *url.URL, limit int64, dst any) (header http.Header, err error) {
	response, err := c.get(ctx, ref)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := response.Body.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close the answer: %w", withoutAnswer(closeErr)))
		}
	}()
	if err := checkAnswer(response); err != nil {
		return nil, err
	}
	if mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		return nil, fmt.Errorf("%w: the answer is not JSON", ErrBadResponse)
	}
	body, err := readCapped(response, limit)
	if err != nil {
		return nil, err
	}
	// Invalid UTF-8 becomes U+FFFD, so a document's text is always valid
	// UTF-8. A repeated key is refused.
	if err := jsonv2.Unmarshal(body, dst, jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrBadResponse, describeJSONError(err))
	}
	return response.Header, nil
}

// checkAnswer refuses an answer whose status isn't 200 OK, and one whose
// body is encoded, which the request asked it not to be. Every coding on
// every Content-Encoding line counts, since a gzip can follow an identity.
func checkAnswer(response *http.Response) error {
	if response.StatusCode != http.StatusOK {
		return &StatusError{StatusCode: response.StatusCode}
	}
	for _, line := range response.Header.Values("Content-Encoding") {
		for coding := range strings.SplitSeq(line, ",") {
			if coding = strings.TrimSpace(coding); coding != "" && !strings.EqualFold(coding, identity) {
				return fmt.Errorf("%w: the answer is encoded, though the request asked for its body as stored", ErrBadResponse)
			}
		}
	}
	return nil
}

// readCapped reads the whole body of response, refusing one of more than
// limit bytes: before reading any of it when its declared length is over
// the cap, and otherwise at the first byte past the cap.
func readCapped(response *http.Response, limit int64) ([]byte, error) {
	if response.ContentLength > limit {
		return nil, fmt.Errorf("%w: the answer is %w of %d bytes", ErrBadResponse, errOverCap, limit)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err == nil {
		err = cutShort(response.Request.Context())
	}
	if err != nil {
		return nil, fmt.Errorf("read the answer: %w", withoutAnswer(err))
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: the answer is %w of %d bytes", ErrBadResponse, errOverCap, limit)
	}
	return body, nil
}

// cutShort returns why ctx, a request's context, ended, or nil while it is
// live. When a request's own deadline or cancellation cuts its answer short,
// net/http can end the body as though it were whole: the server sees the
// request go, ends its answer, and the client reads that end before it
// stops reading. So a body that ends once its request's context is done is
// never taken as whole.
func cutShort(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return context.Cause(ctx)
}

// describeJSONError says what was wrong with JSON that didn't decode: at
// most where it went wrong, as a JSON pointer such as /results/3/id. A
// pointer holds only this package's own field names and array indexes,
// because decoding goes into no field the package doesn't declare. The
// decoder's own message can quote what paperless-ngx sent, so it is never
// used.
func describeJSONError(err error) string {
	if semantic, ok := errors.AsType[*jsonv2.SemanticError](err); ok {
		if semantic.JSONPointer == "" {
			return "unexpected JSON"
		}
		return "unexpected JSON at " + string(semantic.JSONPointer)
	}
	return "malformed JSON"
}

// withoutURL drops the *url.Error that net/http wraps around a failed
// request, whose text repeats the URL and so its query, and keeps the
// failure itself: a dial or TLS error, a timeout, or a cancellation, which
// name an address or a host name at most.
func withoutURL(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return urlErr.Err
	}
	return err
}

// errMalformed stands in for a failure that Go would describe by quoting
// the answer.
var errMalformed = fmt.Errorf("%w: the answer is malformed HTTP", ErrBadResponse)

// withoutAnswer returns err, a failure once a request had its connection,
// without the request's URL, when Go describes it from what happened on
// this side alone: a cancellation or a time limit, a network error, or an
// answer cut short. Any other failure becomes errMalformed, because
// net/http describes an answer it can't parse by quoting it, and a header
// or trailer line can hold a file name made from a document's title.
func withoutAnswer(err error) error {
	err = withoutURL(err)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return err
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return err
	}
	return errMalformed
}

// maxVersionLength is the longest X-Version that [version] keeps.
const maxVersionLength = 32

// version returns paperless-ngx's version from an answer's X-Version
// header, which paperless-ngx sets on every answer to a request with a
// valid token. It returns "" when the header is missing, or holds more
// than a version's letters, digits, dots, hyphens and plus signs, so a log
// that repeats it can't repeat anything else.
func version(header http.Header) string {
	v := header.Get("X-Version")
	if len(v) > maxVersionLength {
		return ""
	}
	for _, r := range v {
		if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && !strings.ContainsRune(".-+", r) {
			return ""
		}
	}
	return v
}
