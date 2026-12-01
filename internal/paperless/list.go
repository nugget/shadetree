package paperless

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/nugget/shadetree/internal/files"
)

// pageSize is how many documents the tagged documents' listing asks for, in
// its one page, and so the most that [Client.List] can list.
const pageSize = 10000

// Listing is what [Client.List] found, once its checks passed.
type Listing struct {
	// Visible is how many documents the token can see. It was counted
	// before the documents were listed, so it is less than len(Documents)
	// only when documents became visible in between.
	Visible int
	// Documents are the documents that carry any of the configured tags,
	// in ascending ID order, each listed once.
	Documents []Document
	// Version is paperless-ngx's version, such as 3.5.1, or "" when the
	// listing didn't say or said something unlike a version.
	Version string
}

// Document is one document in a [Listing]: what a caller needs to decide
// whether to take it in before it asks for more.
type Document struct {
	// ID is the document's paperless-ngx ID, which is positive.
	ID int64
	// MimeType is the type paperless-ngx gives the original, such as
	// application/pdf, or "" when it gave none. It is only a label: the
	// bytes say what a file is.
	MimeType string
	// Checksum is the SHA-256 that paperless-ngx records for the original
	// of the document's newest version, which is what [Client.Download]
	// serves. It is the zero Digest when paperless-ngx gave none, or gave
	// something other than 64 lowercase hex digits; such a document can't
	// be checked, so a caller fails it without downloading it.
	Checksum files.Digest
}

// The reasons a [ScopeError] gives, for logs.
const (
	// ReasonOutsideScope is a token that sees more documents than carry
	// the configured tags.
	ReasonOutsideScope = "outside_scope"
	// ReasonUntagged is a listed document that carries none of the
	// configured tags.
	ReasonUntagged = "untagged_document"
	// ReasonNextPage is a listing with more than one page: one with a next
	// page, or one whose page holds more documents than it asked for.
	ReasonNextPage = "next_page"
	// ReasonCountMismatch is a listing whose count differs from the number
	// of documents it holds.
	ReasonCountMismatch = "count_mismatch"
	// ReasonBadID is a listed ID that isn't positive.
	ReasonBadID = "bad_id"
	// ReasonRepeatedID is a document listed twice.
	ReasonRepeatedID = "repeated_id"
)

// ScopeError reports a listing that [Client.List] refuses, so that nothing
// is downloaded: one that doesn't add up, so its scope can't be trusted, or
// one that shows the token can see documents outside the configured tags.
// It holds counts and at most one document ID, never anything a document
// says.
type ScopeError struct {
	// Reason says which check failed: one of the Reason constants.
	Reason string
	// Visible is how many documents the token sees, and InScope how many
	// the tagged documents' listing counted.
	Visible, InScope int
	// ID is the document that the check failed on, or 0 when the check
	// concerns the whole listing or an ID that isn't positive.
	ID int64
}

// Error says what the check found, with the counts it concerns.
func (e *ScopeError) Error() string {
	const refused = "listing refused: "
	switch e.Reason {
	case ReasonOutsideScope:
		return fmt.Sprintf(refused+"the token sees %d documents, but only %d carry the configured tags; paperless-ngx must show it the tagged documents alone", e.Visible, e.InScope)
	case ReasonUntagged:
		return fmt.Sprintf(refused+"document %d carries none of the configured tags, so paperless-ngx may have ignored the tag filter", e.ID)
	case ReasonNextPage:
		return fmt.Sprintf(refused+"the tagged documents fill more than one page of %d", pageSize)
	case ReasonCountMismatch:
		return fmt.Sprintf(refused+"it counts %d documents but holds another number of them", e.InScope)
	case ReasonBadID:
		return refused + "it holds a document ID that isn't positive"
	case ReasonRepeatedID:
		return fmt.Sprintf(refused+"it holds document %d twice", e.ID)
	}
	return refused + e.Reason
}

// listAnswer is the part of a listing that List reads. Count and Results
// are pointers, so a listing without them is refused rather than read as
// empty.
type listAnswer struct {
	Count   *int          `json:"count"`
	Next    *string       `json:"next"`
	Results *[]listResult `json:"results"`
}

// listResult is the part of a listed document that List reads.
type listResult struct {
	ID       int64         `json:"id"`
	Tags     []int64       `json:"tags"`
	MimeType string        `json:"mime_type"`
	Versions []versionInfo `json:"versions"`
}

// versionInfo is the part of a document's version that the client reads.
type versionInfo struct {
	Checksum string `json:"checksum"`
}

// List counts the documents the token can see, then lists the documents
// that carry any of the configured tags, in one page of at most 10,000, and
// checks both answers before the caller downloads anything.
//
// It returns a [*ScopeError] when the listing doesn't add up: it has more
// than one page, its count differs from what it holds, it holds an ID that
// isn't positive or holds one twice, or it holds a document that carries
// none of the tags. It also returns one when the token sees more documents
// than the listing counts, unless documents became visible between the two
// requests, which the order of the requests allows for. Other errors wrap a
// [*StatusError], [ErrBadResponse], or the failure to reach paperless-ngx.
// Each request has a minute, within ctx.
func (c *Client) List(ctx context.Context) (Listing, error) {
	visible, err := c.countVisible(ctx)
	if err != nil {
		return Listing{}, fmt.Errorf("count the documents the token sees: %w", err)
	}
	answer, header, err := c.listTagged(ctx)
	if err != nil {
		return Listing{}, fmt.Errorf("list the tagged documents: %w", err)
	}
	documents, err := c.checkListing(visible, answer)
	if err != nil {
		return Listing{}, err
	}
	return Listing{Visible: visible, Documents: documents, Version: version(header)}, nil
}

// countVisible returns how many documents the token can see. paperless-ngx
// filters every listing by its user's permissions, so the count of an
// unfiltered listing is the token's whole view.
func (c *Client) countVisible(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, c.limits.listTime)
	defer cancel()
	var answer struct {
		Count *int `json:"count"`
	}
	ref := &url.URL{Path: "api/documents/", RawQuery: "page_size=1&fields=id"}
	if _, err := c.getJSON(ctx, ref, c.limits.list, &answer); err != nil {
		return 0, err
	}
	if answer.Count == nil || *answer.Count < 0 {
		return 0, fmt.Errorf("%w: the answer has no count", ErrBadResponse)
	}
	return *answer.Count, nil
}

// listTagged lists the documents that carry any of the configured tags,
// asking only for the fields that List reads. The query is built from
// parsed integers alone.
func (c *Client) listTagged(ctx context.Context) (listAnswer, http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, c.limits.listTime)
	defer cancel()
	var answer listAnswer
	ref := &url.URL{
		Path:     "api/documents/",
		RawQuery: fmt.Sprintf("tags__id__in=%s&ordering=id&page_size=%d&fields=id,tags,mime_type,versions", c.tagFilter, pageSize),
	}
	header, err := c.getJSON(ctx, ref, c.limits.list, &answer)
	if err != nil {
		return listAnswer{}, nil, err
	}
	if answer.Count == nil || answer.Results == nil {
		return listAnswer{}, nil, fmt.Errorf("%w: the answer has no count or no results", ErrBadResponse)
	}
	return answer, header, nil
}

// checkListing applies List's checks to a listing, given the count of
// visible documents taken before it, and returns its documents in ID order.
func (c *Client) checkListing(visible int, answer listAnswer) ([]Document, error) {
	results := *answer.Results
	inScope := *answer.Count
	refuse := func(reason string, id int64) error {
		return &ScopeError{Reason: reason, Visible: visible, InScope: inScope, ID: id}
	}
	switch {
	case answer.Next != nil, len(results) > pageSize:
		return nil, refuse(ReasonNextPage, 0)
	case inScope != len(results):
		return nil, refuse(ReasonCountMismatch, 0)
	}
	documents := make([]Document, 0, len(results))
	seen := make(map[int64]bool, len(results))
	for _, result := range results {
		switch {
		case result.ID < 1:
			return nil, refuse(ReasonBadID, 0)
		case seen[result.ID]:
			return nil, refuse(ReasonRepeatedID, result.ID)
		case !c.tagged(result.Tags):
			// paperless-ngx answers a filter it can't parse with every
			// document, so this check is what keeps such an answer from
			// widening the listing.
			return nil, refuse(ReasonUntagged, result.ID)
		}
		seen[result.ID] = true
		documents = append(documents, Document{ID: result.ID, MimeType: result.MimeType, Checksum: newest(result.Versions)})
	}
	if visible > inScope {
		return nil, refuse(ReasonOutsideScope, 0)
	}
	slices.SortFunc(documents, func(a, b Document) int { return cmp.Compare(a.ID, b.ID) })
	return documents, nil
}

// newest returns the checksum of a document's newest version, which
// paperless-ngx lists first, or the zero Digest when there is none or it
// isn't 64 lowercase hex digits.
func newest(versions []versionInfo) files.Digest {
	if len(versions) == 0 {
		return files.Digest{}
	}
	checksum, err := files.ParseDigest(versions[0].Checksum)
	if err != nil {
		return files.Digest{}
	}
	return checksum
}
