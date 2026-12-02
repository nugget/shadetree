package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

// The scanner settings that every test here uses: a synthetic token, and
// the one tag that every synthetic document carries.
const (
	scanToken = "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"
	scanTag   = 3
)

// scanDoc is a synthetic paperless-ngx document, a PDF with its text.
type scanDoc struct {
	id       int64
	original []byte
	text     string
}

// paperlessFake is a synthetic paperless-ngx 3.5.1 that holds docs, all
// tagged scanTag, and shows the token exactly them. When stall names a
// document, its download sends part of the original, closes stalled, and
// then waits for the request to end.
type paperlessFake struct {
	docs     []scanDoc
	stall    int64
	stalled  chan struct{}
	requests atomic.Int64
}

// ServeHTTP answers both listings with every document, and a document's
// detail and download.
func (f *paperlessFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	w.Header().Set("X-Version", "3.5.1")
	rest := strings.TrimPrefix(r.URL.Path, "/api/documents/")
	if rest == "" {
		results := make([]map[string]any, len(f.docs))
		for i, d := range f.docs {
			results[i] = d.object()
		}
		writeAnswer(w, map[string]any{"count": len(f.docs), "next": nil, "previous": nil, "results": results})
		return
	}
	id := strings.TrimSuffix(strings.TrimSuffix(rest, "download/"), "/")
	var d scanDoc
	for _, candidate := range f.docs {
		if strconv.FormatInt(candidate.id, 10) == id {
			d = candidate
		}
	}
	switch {
	case d.id == 0:
		http.NotFound(w, r)
	case !strings.HasSuffix(rest, "/download/"):
		writeAnswer(w, d.object())
	case d.id == f.stall:
		w.Header().Set("Content-Length", strconv.Itoa(len(d.original)))
		_, _ = w.Write(d.original[:len(d.original)/2])
		_ = http.NewResponseController(w).Flush()
		close(f.stalled)
		<-r.Context().Done()
	default:
		_, _ = w.Write(d.original)
	}
}

// object returns d as paperless-ngx answers for it.
func (d scanDoc) object() map[string]any {
	sum := sha256.Sum256(d.original)
	return map[string]any{
		"id": d.id, "title": "synthetic title", "tags": []int64{scanTag}, "mime_type": "application/pdf", "content": d.text,
		"versions": []map[string]any{{"id": d.id, "checksum": hex.EncodeToString(sum[:]), "is_root": true}},
	}
}

// writeAnswer answers v as JSON, as paperless-ngx's API does.
func writeAnswer(w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// scanEnv returns serve's environment for a scanner that reaches
// paperless-ngx as https://example.com/, a name on httptest's certificate,
// by dialing address.
func scanEnv(databaseURL, dataDir, address string) func(string) string {
	return mapEnv(map[string]string{
		config.DatabaseURLEnv: databaseURL, config.TimezoneEnv: "UTC", config.DataDirEnv: dataDir,
		config.PaperlessURLEnv: "https://example.com/", config.PaperlessAddressEnv: address,
		config.PaperlessTokenEnv: scanToken, config.PaperlessTagsEnv: strconv.Itoa(scanTag),
	})
}

// serveLog is a JSON log that a test reads while serve still writes it.
type serveLog struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	messages chan string
}

// newServeLog returns an empty log.
func newServeLog() *serveLog { return &serveLog{messages: make(chan string, 1000)} }

// Write keeps one event, which slog's JSON handler writes in one call.
func (l *serveLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var e struct {
		Msg string `json:"msg"`
	}
	if json.Unmarshal(p, &e) == nil {
		select {
		case l.messages <- e.Msg:
		default:
		}
	}
	return l.buf.Write(p)
}

// events returns every event logged so far.
func (l *serveLog) events(t *testing.T) []map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var got []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(l.buf.Bytes()))
	for decoder.More() {
		var e map[string]any
		if err := decoder.Decode(&e); err != nil {
			t.Fatalf("decode the log: %v", err)
		}
		got = append(got, e)
	}
	return got
}

// named returns the events named msg.
func (l *serveLog) named(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var got []map[string]any
	for _, e := range l.events(t) {
		if e["msg"] == msg {
			got = append(got, e)
		}
	}
	return got
}

// waitFor waits until an event named msg is logged.
func (l *serveLog) waitFor(t *testing.T, msg string) {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case got := <-l.messages:
			if got == msg {
				return
			}
		case <-timeout:
			t.Fatalf("serve never logged %q", msg)
		}
	}
}

// holdingClock tells the real time until stopping is closed. From then on,
// Now closes held, once, and returns only once release is closed. Scan
// calls Now as each pass ends, so once serve's context ends, the scanner
// stays in its pass until the test releases it.
type holdingClock struct {
	stopping <-chan struct{}
	held     chan struct{}
	once     sync.Once
	release  chan struct{}
	freed    sync.Once
}

// free closes release, letting every caller that Now holds return. It is
// safe to call more than once, so a test can also call it as it cleans up,
// in case it failed before it freed the scanner.
func (c *holdingClock) free() { c.freed.Do(func() { close(c.release) }) }

// newHoldingClock returns a clock that holds its callers once stopping is
// closed.
func newHoldingClock(stopping <-chan struct{}) *holdingClock {
	return &holdingClock{stopping: stopping, held: make(chan struct{}), release: make(chan struct{})}
}

// Now returns the current time, once release is closed if stopping is.
func (c *holdingClock) Now() time.Time {
	select {
	case <-c.stopping:
		c.once.Do(func() { close(c.held) })
		<-c.release
	default:
	}
	return time.Now()
}

// After returns a channel that receives once d has passed.
func (*holdingClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// startServe runs serve with deps until ctx is canceled, listening on a
// port of its own, and waits until msg is logged. done receives serve's
// result.
func startServe(t *testing.T, ctx context.Context, env func(string) string, deps serveDeps, msg string) (*serveLog, string, chan error) {
	t.Helper()
	addresses := make(chan string, 2)
	deps.listen = func(ctx context.Context, _ string) (net.Listener, error) {
		listener, err := listenTCP(ctx, "127.0.0.1:0")
		if err == nil {
			addresses <- listener.Addr().String()
		}
		return listener, err
	}
	log := newServeLog()
	logger := slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug - 4}))
	done := make(chan error, 1)
	go func() {
		done <- serveWith(ctx, logger, env, deps)
	}()
	timeout := time.After(30 * time.Second)
	var address string
	select {
	case address = <-addresses:
	case err := <-done:
		t.Fatalf("serve stopped before listening: %v", err)
	case <-timeout:
		t.Fatal("serve did not start listening")
	}
	for {
		select {
		case got := <-log.messages:
			if got == msg {
				return log, address, done
			}
		case err := <-done:
			t.Fatalf("serve stopped before %q: %v", msg, err)
		case <-timeout:
			t.Fatalf("serve never logged %q", msg)
		}
	}
}

// stopServe cancels serve and fails the test unless it returns nil.
func stopServe(t *testing.T, cancel context.CancelFunc, done chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve() error = %v, want nil after cancellation", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not return after cancellation")
	}
}

// TestServeCopiesDocumentsFromPaperless runs serve with the scanner on, and
// shuts it down while the scanner downloads a second document: the first
// must be taken in, and the second leave no file and no row behind. The
// clock holds the scanner at the end of its pass, once serve's context
// ends, to prove that serve returns, and so runs its deferred closes of the
// pool and the file store, only once the scanner's pass has ended.
func TestServeCopiesDocumentsFromPaperless(t *testing.T) {
	t.Parallel()
	one := scanDoc{id: 1, original: []byte("%PDF-1.4\n%synthetic one\n%%EOF\n"), text: "synthetic text one"}
	two := scanDoc{id: 2, original: []byte("%PDF-1.4\n%synthetic two\n%%EOF\n"), text: "synthetic text two"}
	fake := &paperlessFake{docs: []scanDoc{one, two}, stall: 2, stalled: make(chan struct{})}
	server := httptest.NewTLSServer(fake)
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	dir, databaseURL := t.TempDir(), dbtest.NewDatabase(t)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	clock := newHoldingClock(ctx.Done())
	t.Cleanup(clock.free)
	env := scanEnv(databaseURL, dir, server.Listener.Addr().String())

	log, _, done := startServe(t, ctx, env, serveDeps{clock: clock, paperlessRoots: roots}, "document taken in")
	select {
	case <-fake.stalled:
	case <-time.After(30 * time.Second):
		t.Fatal("the scanner never downloaded the second document")
	}
	cancel()
	select {
	case <-clock.held:
	case err := <-done:
		t.Fatalf("serve returned %v before the scanner's pass ended", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the scanner's pass never ended")
	}
	// serve has shut its server down, and would close the pool and the
	// store next, but the scanner is still in its pass.
	log.waitFor(t, "stopped serving")
	select {
	case err := <-done:
		t.Fatalf("serve returned %v while the scanner was still in its pass", err)
	case <-time.After(200 * time.Millisecond):
	}
	if scans := log.named(t, "paperless scan"); len(scans) != 0 {
		t.Fatalf("paperless scan = %v while the clock held the pass, want nothing yet", scans)
	}
	clock.free()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve() error = %v, want nil after cancellation", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not return once the scanner was released")
	}

	entries, err := os.ReadDir(filepath.Join(dir, "tmp"))
	if err != nil || len(entries) != 0 {
		t.Errorf("tmp/ holds %v, %v after serve stopped, want nothing", entries, err)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "sha256")); err != nil || len(entries) != 2 {
		t.Errorf("sha256/ holds %v, %v after serve stopped, want the first document's original and text alone", entries, err)
	}
	stored, err := fs.ReadFile(os.DirFS(dir), "sha256/"+hex.EncodeToString(sha256Of(one.original)))
	if err != nil || !bytes.Equal(stored, one.original) {
		t.Errorf("the store holds %q, %v for the first document, want its original", stored, err)
	}
	docs, err := store.New(dbtest.OpenPool(t, databaseURL)).Documents(t.Context())
	if err != nil || len(docs) != 1 || *docs[0].PaperlessID != one.id || docs[0].TextSHA256 == nil {
		t.Fatalf("Documents() = %+v, %v; want the first document alone, with its text", docs, err)
	}
	// The pass logged its report only once the clock released it, after
	// serve had shut its server down, and serve returned after that.
	if scans := log.named(t, "paperless scan"); len(scans) != 1 || scans[0]["stopped"] != true || scans[0]["taken"] != float64(1) {
		t.Errorf("paperless scan = %v, want the pass that serve stopped, with one document taken", scans)
	}
	if on := log.named(t, "paperless scanner on"); len(on) != 1 || len(log.named(t, "paperless scanner off")) != 0 {
		t.Errorf("paperless scanner on = %v, want it logged once, and never off", on)
	}
	if failed := log.named(t, "paperless document failed"); len(failed) != 0 {
		t.Errorf("the download that serve stopped logged %v, want no failure", failed)
	}
	for _, e := range log.events(t) {
		if text, _ := json.Marshal(e); strings.Contains(string(text), scanToken) || strings.Contains(string(text), "synthetic text") {
			t.Errorf("the log holds the token or a document's text: %s", text)
		}
	}
}

// TestServeKeepsServingWhenPaperlessIsUnreachable checks that a scanner that
// can't reach paperless-ngx logs its failure and leaves the health check
// answering.
func TestServeKeepsServingWhenPaperlessIsUnreachable(t *testing.T) {
	t.Parallel()
	closed := httptest.NewTLSServer(http.NotFoundHandler())
	address := closed.Listener.Addr().String()
	closed.Close()
	env := scanEnv(dbtest.NewDatabase(t), t.TempDir(), address)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	log, listening, done := startServe(t, ctx, env, serveDeps{clock: systemClock{}}, "paperless scan failed")
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listening+"/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	if err := response.Body.Close(); err != nil || response.StatusCode != http.StatusOK {
		t.Errorf("GET /healthz = %d, %v; want 200 while paperless-ngx is unreachable", response.StatusCode, err)
	}
	stopServe(t, cancel, done)
	failed := log.named(t, "paperless scan failed")
	if len(failed) == 0 || failed[0]["level"] != "ERROR" {
		t.Fatalf("paperless scan failed = %v, want an event at ERROR", failed)
	}
	if msg, ok := failed[0]["error"].(string); !ok || msg == "" || !strings.Contains(msg, "connection refused") {
		t.Errorf("paperless scan failed's error = %v, want the refused dial", failed[0]["error"])
	}
}

// TestServeWithTheScannerRefusesAnUnwritableDataDir checks that serve stops
// before it migrates, and before the scanner sends anything, when it can't
// write the file store that the scanner needs.
func TestServeWithTheScannerRefusesAnUnwritableDataDir(t *testing.T) {
	t.Parallel()
	fake := &paperlessFake{}
	server := httptest.NewTLSServer(fake)
	t.Cleanup(server.Close)
	dir, databaseURL := t.TempDir(), dbtest.NewDatabase(t)
	readOnly(t, dir)
	var output, diagnostics bytes.Buffer
	err := runme(t.Context(), &output, &diagnostics, []string{"serve"}, scanEnv(databaseURL, dir, server.Listener.Addr().String()))
	if err == nil || !strings.HasPrefix(err.Error(), config.DataDirEnv+": ") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("runme(serve) error = %v, want one naming %s", err, config.DataDirEnv)
	}
	if n := fake.requests.Load(); n != 0 {
		t.Errorf("paperless-ngx got %d requests, want none", n)
	}
	if err := database.RequireCurrent(t.Context(), dbtest.OpenPool(t, databaseURL)); !errors.Is(err, database.ErrSchemaBehind) {
		t.Errorf("RequireCurrent() after serve refused = %v, want ErrSchemaBehind: serve migrated first", err)
	}
}

func TestServeLogsTheScannerOffOnce(t *testing.T) {
	t.Parallel()
	env := mapEnv(map[string]string{config.DatabaseURLEnv: dbtest.NewDatabase(t), config.TimezoneEnv: "UTC", config.DataDirEnv: t.TempDir()})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	log, _, done := startServe(t, ctx, env, serveDeps{clock: systemClock{}}, "paperless scanner off")
	stopServe(t, cancel, done)
	if off, on := log.named(t, "paperless scanner off"), log.named(t, "paperless scanner on"); len(off) != 1 || len(on) != 0 {
		t.Errorf("the scanner was logged off %d times and on %d, want off once", len(off), len(on))
	}
}

// TestHealthRefusesABadPaperlessToken checks that health refuses a token
// that serve would, naming the variable and not the token.
func TestHealthRefusesABadPaperlessToken(t *testing.T) {
	t.Parallel()
	env := mapEnv(map[string]string{
		config.DataDirEnv: "/data", config.PaperlessURLEnv: "https://example.com/", config.PaperlessAddressEnv: "192.0.2.10:443",
		config.PaperlessTokenEnv: "Token " + scanToken, config.PaperlessTagsEnv: strconv.Itoa(scanTag),
	})
	var output, diagnostics bytes.Buffer
	err := runme(t.Context(), &output, &diagnostics, []string{"health"}, env)
	if err == nil || !strings.Contains(err.Error(), config.PaperlessTokenEnv) || strings.Contains(err.Error(), scanToken) ||
		strings.Contains(diagnostics.String(), scanToken) {
		t.Errorf("runme(health) error = %v, want one naming %s and not the token", err, config.PaperlessTokenEnv)
	}
	if output.Len() != 0 {
		t.Errorf("health wrote %q, want nothing", output.String())
	}
}

// sha256Of returns content's SHA-256.
func sha256Of(content []byte) []byte {
	sum := sha256.Sum256(content)
	return sum[:]
}
