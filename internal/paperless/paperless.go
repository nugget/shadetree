// Package paperless copies documents from paperless-ngx, the archive that
// document intake takes paperwork from, into Shadetree. A [Client] reads
// paperless-ngx: it sends nothing but GET requests, follows no redirect,
// and caps every answer it reads. A [Scanner] uses one to copy the tagged
// documents' originals and text into Shadetree's file store, and records
// each document it takes in.
//
// # Choosing documents
//
// The documents that count are the ones that carry any of a few
// paperless-ngx tags. [Client.List] lists them and checks the listing
// before anything is downloaded. Every document in it must carry one of
// the tags, because paperless-ngx answers a malformed filter with the whole
// archive. And the token must see no document outside the tags, so a token
// that could read more than Shadetree copies is refused wherever it runs.
// [Client.Detail] then reads one document's checksum and text, and
// [Client.Download] streams its original.
//
// # Copying them
//
// A [Scanner] lists the tagged documents every [Interval] and takes in each
// one whose original Shadetree doesn't hold yet, by its SHA-256: it checks
// the downloaded bytes against paperless-ngx's checksum, commits the text
// and then the original to the file store, and only then records the
// document. It keeps no cursor, since the checksums say what Shadetree
// holds, so a full listing each pass finds new documents, newly tagged
// ones, and new versions alike, and a file that Shadetree lost is copied
// again from the source. A pass that finds nothing new sends the two
// listing requests alone. Documents that paperless-ngx later trashes or
// untags stay in Shadetree.
//
// # The network path
//
// Every connection dials one configured IP address and port, so nothing
// depends on DNS, while TLS verifies the certificate against the URL's host
// name, which the requests also name as their Host. There is no proxy and
// no compression, TLS 1.2 is the oldest version allowed, and dialing, the
// TLS handshake, waiting for an answer's headers, and each request as a
// whole have time limits.
//
// # What it reads, and what it never repeats
//
// Of each document, the client decodes only its ID, tags, MIME type and
// versions' checksums, and, in [Client.Detail], its text. The token travels
// only in the Authorization header. Errors are built from document IDs,
// status codes, field names and Go types, never from an answer's body, a
// header such as Location, or a decoder's message, so no error holds the
// token, a URL's query, or a document's title, text, file name,
// correspondent or notes. A failure to reach paperless-ngx keeps Go's own
// description, such as a dial timeout or a certificate for another name,
// without the request's URL. So does a later failure that Go describes
// without quoting the answer, such as a time limit or a dropped
// connection. Any other, such as a header line that net/http can't parse
// and would quote, is an [ErrBadResponse] alone. The client logs nothing
// itself. The scanner logs IDs, counts, sizes, digests, statuses, and the
// client's errors, and writes the text straight to the file store, so no
// log holds what a document says either. Files are named by their digests
// alone, never by anything paperless-ngx calls them.
package paperless

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/document"
)

// Config is what a [Client] needs to reach paperless-ngx, and which
// documents count. [New] checks every field, so a Client never runs on a
// setting that would send the token in the clear or widen the listing.
type Config struct {
	// URL is paperless-ngx's address: https, with a host name or an IP
	// address, and no user info, query or fragment. Its path, if any, is the
	// prefix that paperless-ngx is served under.
	URL *url.URL
	// Address is the IP address and port that every connection dials
	// instead of resolving URL's host. It may not be unspecified, as
	// 0.0.0.0, ::, :: with a zone, and ::ffff:0.0.0.0 are, and its port may
	// not be 0.
	Address netip.AddrPort
	// Token is the API token of the paperless-ngx user that Shadetree reads
	// as: 40 lowercase hex digits. It never appears in errors or logs.
	Token string
	// Tags are the IDs of the paperless-ngx tags whose documents count: 1 to
	// 20 distinct positive IDs.
	Tags []int64
}

// Client reads documents from one paperless-ngx, as [New] configures it.
// Its methods are safe for concurrent use.
type Client struct {
	base *url.URL
	// authorization is the Authorization header's value, which holds the
	// token.
	authorization string
	tags          []int64
	// tagFilter is tags as the listing's filter: decimal IDs joined by
	// commas.
	tagFilter string
	http      *http.Client
	limits    limits
}

// New checks cfg and returns a Client for it. roots are the certificate
// authorities that TLS trusts, or nil for the system's. An error says which
// setting is wrong and never repeats its value. New sends nothing; the
// first request opens the first connection.
func New(cfg Config, roots *x509.CertPool) (*Client, error) {
	base, err := checkURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	if err := checkAddress(cfg.Address); err != nil {
		return nil, err
	}
	if !validToken(cfg.Token) {
		return nil, errors.New("the paperless-ngx token must be 40 lowercase hex digits, as paperless-ngx issues them")
	}
	if err := checkTags(cfg.Tags); err != nil {
		return nil, err
	}
	ids := make([]string, len(cfg.Tags))
	for i, tag := range cfg.Tags {
		ids[i] = strconv.FormatInt(tag, 10)
	}
	return &Client{
		base:          base,
		authorization: "Token " + cfg.Token,
		tags:          slices.Clone(cfg.Tags),
		tagFilter:     strings.Join(ids, ","),
		http:          newHTTPClient(base.Hostname(), cfg.Address, roots),
		limits:        defaultLimits,
	}, nil
}

// limits are the caps and time limits that a Client applies to each
// request. New gives every Client defaultLimits; only tests lower them, so
// that an answer past a cap, or a request past its time, stays small and
// quick.
type limits struct {
	// list caps each of the two listings' answers, and detail and
	// slimDetail a document's detail with and without its text, in bytes.
	list, detail, slimDetail int64
	// text is the most text, in bytes of UTF-8, that a detail keeps.
	text int
	// listTime bounds each listing request, detailTime each detail
	// request, and downloadTime a download, its body included.
	listTime, detailTime, downloadTime time.Duration
}

// defaultLimits are every Client's limits. Ten thousand documents, the
// most one listing holds, take about 2.3 MB of JSON. The detail's cap
// leaves room for text of [document.MaxTextBytes] and the escapes that JSON
// adds to it. A download's time is enough for [document.MaxBytes] at 0.9
// Mbit/s.
var defaultLimits = limits{
	list:         8 << 20,
	detail:       32 << 20,
	slimDetail:   1 << 20,
	text:         document.MaxTextBytes,
	listTime:     time.Minute,
	detailTime:   time.Minute,
	downloadTime: 10 * time.Minute,
}

// ErrBadResponse reports an answer that paperless-ngx's API doesn't give:
// one that isn't JSON, is malformed JSON or HTTP, is encoded, passes its
// cap, or breaks one of the API's own rules, such as a detail for another
// document than the one asked for. Errors wrap it with the request and the
// problem, never with what the answer holds.
var ErrBadResponse = errors.New("bad response from paperless-ngx")

// StatusError reports an answer whose status is not 200 OK. It holds the
// status code alone: never the body, nor a redirect's Location, which can
// repeat the request's query.
type StatusError struct {
	// StatusCode is the answer's status, such as 404 for a document that
	// went to the trash after it was listed.
	StatusCode int
}

// Error names the status, with a hint for the ones that a setting causes.
func (e *StatusError) Error() string {
	text := fmt.Sprintf("paperless-ngx answered %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	switch {
	case e.StatusCode == http.StatusUnauthorized:
		return text + "; check the token"
	case e.StatusCode == http.StatusForbidden:
		return text + "; check what the token's user may view"
	case e.StatusCode == http.StatusNotAcceptable:
		return text + "; it may no longer speak API version 10"
	case e.StatusCode >= 300 && e.StatusCode < 400:
		return text + ", a redirect, which is never followed"
	}
	return text
}

// maxTags is the most tags a Config may name. A few tags describe what
// intake wants; a long list is more likely a mistake, and it lengthens the
// listing's URL.
const maxTags = 20

// checkURL applies the rules on [Config.URL] to u, and returns the base
// that requests resolve against: u with a path that ends in a slash. Its
// errors never repeat u, which may be anything pasted into the wrong place.
func checkURL(u *url.URL) (*url.URL, error) {
	switch {
	case u == nil:
		return nil, errors.New("the paperless-ngx URL is required")
	case u.Scheme != "https":
		return nil, errors.New("the paperless-ngx URL must use https, so the token is never sent in the clear")
	case u.User != nil:
		return nil, errors.New("the paperless-ngx URL must not hold user info")
	case u.Opaque != "" || u.Hostname() == "":
		return nil, errors.New("the paperless-ngx URL must name a host")
	case u.RawQuery != "" || u.ForceQuery:
		return nil, errors.New("the paperless-ngx URL must not have a query")
	case u.Fragment != "":
		return nil, errors.New("the paperless-ngx URL must not have a fragment")
	}
	base := *u
	if !strings.HasSuffix(base.Path, "/") {
		base.Path += "/"
		if base.RawPath != "" {
			base.RawPath += "/"
		}
	}
	return &base, nil
}

// checkAddress applies the rules on [Config.Address] to address.
func checkAddress(address netip.AddrPort) error {
	switch {
	case !address.IsValid():
		return errors.New("the paperless-ngx address must be an IP address and port")
	// A zone doesn't change the address, and an IPv4 address mapped into
	// IPv6 counts as the IPv4 address, so ::%eth0 and ::ffff:0.0.0.0 are as
	// unspecified as :: and 0.0.0.0, which dial this host.
	case address.Addr().WithZone("").Unmap().IsUnspecified():
		return errors.New("the paperless-ngx address must not be unspecified, as 0.0.0.0 is")
	case address.Port() == 0:
		return errors.New("the paperless-ngx address's port must be from 1 to 65535")
	}
	return nil
}

// validToken reports whether token has the form of a paperless-ngx API
// token. paperless-ngx keeps Django REST framework's tokens, whose keys are
// 20 random bytes in lowercase hex, so this refuses a placeholder or a
// pasted "Token " prefix before it is ever sent.
func validToken(token string) bool {
	if len(token) != 40 {
		return false
	}
	for i := range len(token) {
		if c := token[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// checkTags applies the rules on [Config.Tags] to tags. An empty list
// matters most: paperless-ngx would answer an empty filter with every
// document.
func checkTags(tags []int64) error {
	if len(tags) == 0 || len(tags) > maxTags {
		return fmt.Errorf("the paperless-ngx tags must be 1 to %d tag IDs", maxTags)
	}
	for i, tag := range tags {
		if tag < 1 {
			return errors.New("every paperless-ngx tag ID must be positive")
		}
		if slices.Contains(tags[:i], tag) {
			return errors.New("the paperless-ngx tag IDs must not repeat")
		}
	}
	return nil
}

// tagged reports whether tags hold any of the configured tags.
func (c *Client) tagged(tags []int64) bool {
	return slices.ContainsFunc(tags, func(tag int64) bool { return slices.Contains(c.tags, tag) })
}
