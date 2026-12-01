package paperless_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/paperless"
)

// token is a synthetic API token in paperless-ngx's format.
const token = "0123456789abcdef0123456789abcdef01234567"

// Sentinels are values that the fake paperless-ngx puts in every answer
// and header it can, and that no error or log may ever repeat.
const (
	sentinelTitle         = "sentinel-title-q7"
	sentinelText          = "sentinel-text-k3"
	sentinelCorrespondent = "sentinel-correspondent-v9"
	sentinelNote          = "sentinel-note-m2"
	sentinelFileName      = "sentinel-file-name-p4.pdf"
)

// sentinels lists every sentinel, the token, and parts of the queries that
// the client sends, none of which an error or a log may hold.
var sentinels = []string{
	token, sentinelTitle, sentinelText, sentinelCorrespondent, sentinelNote, sentinelFileName,
	"tags__id__in", "page_size", "fields=", "original=true",
}

// configTags are the tags that every test's Client is configured with.
var configTags = []int64{12, 40}

// pdf is a synthetic PDF.
var pdf = []byte("%PDF-1.4\n%synthetic\n%%EOF\n")

// doc is a synthetic paperless-ngx document.
type doc struct {
	id       int64
	tags     []int64
	mimeType string
	// checksum is the newest version's checksum as the fake gives it:
	// the original's SHA-256 when empty, and none at all when "-".
	checksum string
	text     string
	original []byte
}

// pdfDoc returns a document tagged 12 whose original is a synthetic PDF
// that names id, so that every document's checksum differs.
func pdfDoc(id int64) doc {
	original := append(slices.Clip(pdf), strconv.FormatInt(id, 10)...)
	return doc{id: id, tags: []int64{12}, mimeType: "application/pdf", text: sentinelText + " for " + strconv.FormatInt(id, 10), original: original}
}

// digest returns the SHA-256 of d's original.
func (d doc) digest() files.Digest { return sha256.Sum256(d.original) }

// versions returns d's versions as paperless-ngx lists them.
func (d doc) versions() []map[string]any {
	checksum := d.checksum
	switch checksum {
	case "":
		sum := sha256.Sum256(d.original)
		checksum = hex.EncodeToString(sum[:])
	case "-":
		return []map[string]any{}
	}
	return []map[string]any{{"id": d.id, "added": "2026-11-30T10:00:00-06:00", "version_label": nil, "checksum": checksum, "is_root": true}}
}

// object returns d as paperless-ngx answers for it, with every field that
// could identify its owner, whatever fields the request asked for. Its
// text is left out only when fields is set without content, as
// paperless-ngx leaves it out.
func (d doc) object(fields string) map[string]any {
	object := map[string]any{
		"id": d.id, "title": sentinelTitle, "correspondent": sentinelCorrespondent, "tags": d.tags,
		"original_file_name": sentinelFileName, "archived_file_name": sentinelFileName,
		"notes": []map[string]any{{"id": 1, "note": sentinelNote}}, "mime_type": d.mimeType,
		"versions": d.versions(),
	}
	if fields == "" || slices.Contains(strings.Split(fields, ","), "content") {
		object["content"] = d.text
	}
	return object
}

// fake is a synthetic paperless-ngx 3.5.1 that holds docs. Its unfiltered
// listing counts visible documents; its tagged listing holds docs as they
// are, so a test controls exactly what the client is given.
type fake struct {
	visible int
	docs    []doc
}

// newFake returns a fake that holds docs and shows the token exactly them.
func newFake(docs ...doc) *fake { return &fake{visible: len(docs), docs: docs} }

// ServeHTTP answers the four requests that the client makes, with
// paperless-ngx's version unless a test already set another.
func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if w.Header().Get("X-Version") == "" {
		w.Header().Set("X-Version", "3.5.1")
	}
	fields := r.URL.Query().Get("fields")
	switch rest := strings.TrimPrefix(r.URL.Path, "/api/documents/"); {
	case r.URL.Path == "/api/documents/" && r.URL.Query().Has("tags__id__in"):
		results := make([]map[string]any, len(f.docs))
		for i, d := range f.docs {
			results[i] = d.object(fields)
		}
		writeJSON(w, map[string]any{"count": len(f.docs), "next": nil, "previous": nil, "results": results})
	case r.URL.Path == "/api/documents/":
		writeJSON(w, map[string]any{"count": f.visible, "next": nil, "previous": nil, "results": []map[string]any{{"id": 1}}})
	case strings.HasSuffix(rest, "/download/"):
		d, ok := f.find(strings.TrimSuffix(rest, "/download/"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", d.mimeType)
		w.Header().Set("Content-Disposition", `attachment; filename="`+sentinelFileName+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(d.original)))
		_, _ = w.Write(d.original)
	default:
		d, ok := f.find(strings.TrimSuffix(rest, "/"))
		if !ok {
			http.Error(w, `{"detail":"No Document matches the given query."}`, http.StatusNotFound)
			return
		}
		writeJSON(w, d.object(fields))
	}
}

// find returns the document whose ID is id.
func (f *fake) find(id string) (doc, bool) {
	for _, d := range f.docs {
		if strconv.FormatInt(d.id, 10) == id {
			return d, true
		}
	}
	return doc{}, false
}

// flush sends what w holds so far. A test server that fails to send shows
// it as the client's error, which is what the test examines.
func flush(w http.ResponseWriter) { _ = http.NewResponseController(w).Flush() }

// writeJSON answers v as JSON, as paperless-ngx's API does.
func writeJSON(w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; version=10")
	_, _ = w.Write(body)
}

// seen is what a server saw of one request.
type seen struct {
	method, path, query string
	// host is the request's Host, and serverName what TLS named.
	host, serverName string
	header           http.Header
}

// server is an HTTPS server that records every request it is sent.
type server struct {
	*httptest.Server
	mu   sync.Mutex
	seen []seen
}

// startServer starts a server that hands every request to handler.
func startServer(t *testing.T, handler http.Handler) *server {
	t.Helper()
	return startServerWith(t, handler, nil)
}

// startServerWith starts a server as startServer does, on the TLS settings
// in config when it isn't nil.
func startServerWith(t *testing.T, handler http.Handler, config *tls.Config) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, seen{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
			host: r.Host, serverName: r.TLS.ServerName, header: r.Header.Clone(),
		})
		s.mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	// Tests fail TLS handshakes on purpose, which the server would log.
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.TLS = config
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

// requests returns what s has seen, oldest first.
func (s *server) requests() []seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

// roots returns a pool that trusts s's certificate, which names
// example.com, *.example.com, 127.0.0.1 and ::1.
func (s *server) roots() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	return pool
}

// config returns a valid Config that reaches s as rawURL by dialing s's
// address.
func (s *server) config(t *testing.T, rawURL string) paperless.Config {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse %q: %v", rawURL, err)
	}
	address, err := netip.ParseAddrPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatalf("parse the server's address: %v", err)
	}
	return paperless.Config{URL: u, Address: address, Token: token, Tags: configTags}
}

// client returns a Client for s, which it reaches as https://example.com/.
func (s *server) client(t *testing.T) *paperless.Client {
	t.Helper()
	c, err := paperless.New(s.config(t, "https://example.com/"), s.roots())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return c
}

// serveFake starts a server for f and returns a Client for it.
func serveFake(t *testing.T, f *fake) (*paperless.Client, *server) {
	t.Helper()
	s := startServer(t, f)
	return s.client(t), s
}

// failure is how a test server answers one request badly.
type failure struct {
	name string
	// status is the *StatusError that the answer must give, or 0 for a
	// bad response.
	status int
	// overCap marks an answer that is too large.
	overCap bool
	answer  http.HandlerFunc
}

// failures returns the bad answers that every JSON request must refuse,
// for answers capped at limit bytes.
func failures(limit int) []failure {
	statusAnswer := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "<h1>"+sentinelTitle+"</h1><p>"+sentinelText+"</p>")
		}
	}
	jsonAnswer := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		}
	}
	// gzipped answers an empty listing gzipped, with one Content-Encoding
	// line for each of codings.
	gzipped := func(codings ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			var body bytes.Buffer
			zw := gzip.NewWriter(&body)
			_, _ = io.WriteString(zw, `{"count":0,"next":null,"results":[]}`)
			_ = zw.Close()
			w.Header().Set("Content-Type", "application/json")
			w.Header()["Content-Encoding"] = codings
			_, _ = w.Write(body.Bytes())
		}
	}
	return append([]failure{
		{name: "401", status: http.StatusUnauthorized, answer: statusAnswer(http.StatusUnauthorized)},
		{name: "403", status: http.StatusForbidden, answer: statusAnswer(http.StatusForbidden)},
		{name: "404", status: http.StatusNotFound, answer: statusAnswer(http.StatusNotFound)},
		{name: "406", status: http.StatusNotAcceptable, answer: statusAnswer(http.StatusNotAcceptable)},
		{name: "500", status: http.StatusInternalServerError, answer: statusAnswer(http.StatusInternalServerError)},
		{name: "a 200 that isn't JSON", answer: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `{"count":1,"title":"`+sentinelTitle+`"}`)
		}},
		{name: "malformed JSON", answer: jsonAnswer(`{"count":1,"results":[{"id":7,"title":"` + sentinelTitle + `","content":"` + sentinelText)},
		{name: "JSON of the wrong shape", answer: jsonAnswer(`{"id":"` + sentinelTitle + `","count":"` + sentinelText + `"}`)},
		{name: "a repeated key", answer: jsonAnswer(`{"id":7,"count":1,"count":2,"` + sentinelNote + `":1,"` + sentinelNote + `":2}`)},
		{name: "two values", answer: jsonAnswer(`{"id":7,"count":0} {"title":"` + sentinelTitle + `"}`)},
		{name: "a gzipped body", answer: gzipped("gzip")},
		{name: "a gzipped body after an identity line", answer: gzipped("identity", "gzip")},
		{name: "a body past its cap", overCap: true, answer: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			for range limit/64 + 1 {
				_, _ = io.WriteString(w, `{"title":"`+sentinelTitle+strings.Repeat(" ", 64)+`"}`)
				flush(w)
			}
		}},
		{name: "a declared length past the cap, whose body never comes", overCap: true, answer: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(limit+1))
			w.WriteHeader(http.StatusOK)
			flush(w)
			<-r.Context().Done()
		}},
	}, malformed()...)
}

// malformed returns answers that net/http can't parse, and whose errors
// would quote the sentinel each holds: in a header line, the status line,
// a trailer, the transfer coding, or the length.
func malformed() []failure {
	const ok = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
	return []failure{
		{name: "a header line with a control character", answer: raw(ok +
			`Content-Disposition: attachment; filename="` + sentinelFileName + "\x01\"\r\nContent-Length: 2\r\n\r\n{}")},
		{name: "a header line without a colon", answer: raw(ok + sentinelTitle + " has no colon\r\n\r\n")},
		{name: "a malformed status code", answer: raw("HTTP/1.1 " + sentinelTitle + " OK\r\n\r\n")},
		{name: "a trailer line without a colon", answer: raw(ok +
			"Transfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n0\r\n" + sentinelTitle + " has no colon\r\n\r\n")},
		{name: "an unknown transfer coding", answer: raw(ok + "Transfer-Encoding: " + sentinelTitle + "\r\n\r\n")},
		{name: "a malformed length", answer: raw(ok + "Content-Length: " + sentinelTitle + "\r\n\r\n")},
	}
}

// raw answers with answer's bytes as they are, which net/http's server would
// never send, then closes the connection.
func raw(answer string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		conn, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			http.Error(w, "hijack the connection: "+err.Error(), http.StatusInternalServerError)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = buffered.WriteString(answer)
		_ = buffered.Flush()
	}
}

// checkFailure fails the test unless err is what f must give.
func checkFailure(t *testing.T, f failure, err error) {
	t.Helper()
	if f.status != 0 {
		if statusErr, ok := errors.AsType[*paperless.StatusError](err); !ok || statusErr.StatusCode != f.status {
			t.Errorf("error = %v, want a *StatusError for %d", err, f.status)
		}
	} else if !errors.Is(err, paperless.ErrBadResponse) {
		t.Errorf("error = %v, want ErrBadResponse", err)
	}
	if f.overCap && (err == nil || !strings.Contains(err.Error(), "over its cap")) {
		t.Errorf("error = %v, want one about the answer's cap", err)
	}
}
