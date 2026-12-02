package paperless_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/paperless"
	"github.com/nugget/shadetree/internal/store"
)

// The stores that serve gives a Scanner.
var (
	_ paperless.Records = (*store.Store)(nil)
	_ paperless.Files   = (*files.Store)(nil)
)

// unconfiguredTag is a tag ID that no test's client is configured with.
const unconfiguredTag int64 = 9001

// archive is a synthetic paperless-ngx whose documents a test changes
// between passes. It answers as a [fake] holding its documents does,
// unless its hook answers first.
type archive struct {
	mu sync.Mutex
	// visible is how many documents the token sees, or -1 for as many as
	// docs holds.
	visible int
	docs    []doc
	// hook answers a request in the archive's place when it returns true.
	hook func(w http.ResponseWriter, r *http.Request) bool
}

// ServeHTTP answers r from what the archive holds now.
func (a *archive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	f := &fake{visible: a.visible, docs: slices.Clone(a.docs)}
	if f.visible < 0 {
		f.visible = len(f.docs)
	}
	hook := a.hook
	a.mu.Unlock()
	if hook != nil && hook(w, r) {
		return
	}
	f.ServeHTTP(w, r)
}

// update changes the archive while no request reads it.
func (a *archive) update(change func(a *archive)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	change(a)
}

// rig is a scanner under test, and what it copies from and into: a
// synthetic paperless-ngx, a file store in a temporary directory, and,
// unless a test gives records of its own, a store on a database of its own.
type rig struct {
	archive *archive
	server  *server
	client  *paperless.Client
	// pool is the store's database, or nil when the test gave the records.
	pool    *pgxpool.Pool
	records paperless.Records
	// files is the file store in dir.
	files *files.Store
	dir   string
	// log is what logger writes, which logs every level, so a test of what
	// the log holds sees the Debug events too.
	log     *logWatch
	logger  *slog.Logger
	scanner *paperless.Scanner
	clock   *stepClock
}

// newRig returns a rig whose archive holds docs and whose scanner records
// them in a store of its own.
func newRig(t *testing.T, docs ...doc) *rig {
	t.Helper()
	pool := dbtest.NewPool(t)
	r := newRigWith(t, store.New(pool), docs...)
	r.pool = pool
	return r
}

// newRigWith returns a rig whose archive holds docs and whose scanner
// records them in records.
func newRigWith(t *testing.T, records paperless.Records, docs ...doc) *rig {
	t.Helper()
	a := &archive{visible: -1, docs: docs}
	s := startServer(t, a)
	r := &rig{archive: a, server: s, client: s.client(t), dir: t.TempDir(), log: newLogWatch(), clock: newStepClock()}
	r.logger = slog.New(slog.NewJSONHandler(r.log, &slog.HandlerOptions{Level: slog.LevelDebug - 4}))
	fileStore, err := files.Open(r.dir)
	if err != nil {
		t.Fatalf("files.Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := fileStore.Close(); err != nil {
			t.Errorf("close the file store: %v", err)
		}
	})
	r.files = fileStore
	r.newScanner(records, fileStore)
	return r
}

// newScanner gives the rig a new scanner, which remembers nothing of the
// passes before it, recording in records and copying into fileStore.
func (r *rig) newScanner(records paperless.Records, fileStore paperless.Files) {
	r.records = records
	r.scanner = paperless.NewScanner(r.client, records, fileStore, r.clock, r.logger)
}

// scan runs one pass, which must run to its end, and returns its report
// without its duration, which no test can predict.
func (r *rig) scan(t *testing.T) paperless.Report {
	t.Helper()
	report, err := r.scanner.Scan(t.Context())
	if err != nil {
		t.Fatalf("Scan() error = %v\n%s", err, r.log)
	}
	report.Duration = 0
	return report
}

// mark returns how many requests the archive has answered, for requestsSince.
func (r *rig) mark() int { return len(r.server.requests()) }

// requestsSince returns each request's path and query since mark, as
// "path?query".
func (r *rig) requestsSince(mark int) []string {
	var got []string
	for _, s := range r.server.requests()[mark:] {
		got = append(got, s.path+"?"+s.query)
	}
	return got
}

// downloadsSince returns the paths of the downloads since mark.
func (r *rig) downloadsSince(mark int) []string {
	var got []string
	for _, s := range r.server.requests()[mark:] {
		if strings.HasSuffix(s.path, "/download/") {
			got = append(got, s.path)
		}
	}
	return got
}

// documents returns the documents the store holds, in ID order.
func (r *rig) documents(t *testing.T) []document.Document {
	t.Helper()
	docs, err := r.records.Documents(t.Context())
	if err != nil {
		t.Fatalf("Documents() error = %v", err)
	}
	return docs
}

// events returns how many change events the store holds for documents.
func (r *rig) events(t *testing.T) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM events WHERE entity_type = 'documents'`).Scan(&n); err != nil {
		t.Fatalf("count events: %v", err)
	}
	return n
}

// stored returns the bytes of stored file d, or nil when the store lacks
// it.
func (r *rig) stored(t *testing.T, d files.Digest) []byte {
	t.Helper()
	content, err := fs.ReadFile(os.DirFS(r.dir), "sha256/"+d.String())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read stored file %s: %v", d, err)
	}
	return content
}

// path returns where the store keeps file d.
func (r *rig) path(d files.Digest) string { return filepath.Join(r.dir, "sha256", d.String()) }

// listDir returns the names in the store's directory sub, sorted.
func (r *rig) listDir(t *testing.T, sub string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(r.dir, sub))
	if err != nil {
		t.Fatalf("read %s/: %v", sub, err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

// snapshot returns each stored file's name and FileInfo, to tell whether a
// later pass rewrote any.
func (r *rig) snapshot(t *testing.T) map[string]os.FileInfo {
	t.Helper()
	infos := make(map[string]os.FileInfo)
	for _, name := range r.listDir(t, "sha256") {
		info, err := os.Lstat(filepath.Join(r.dir, "sha256", name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		infos[name] = info
	}
	return infos
}

// paperlessID returns the paperless-ngx ID that d records, or 0 when it
// records none.
func paperlessID(d document.Document) int64 {
	if d.PaperlessID == nil {
		return 0
	}
	return *d.PaperlessID
}

// textOf returns the digest of text, as the store names its file.
func textOf(text string) files.Digest { return sha256.Sum256([]byte(text)) }

// checksumOf returns content's SHA-256 as paperless-ngx lists it.
func checksumOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// tagsJSON returns tags as a listing gives them.
func tagsJSON(t *testing.T, tags ...int64) string {
	t.Helper()
	text, err := json.Marshal(tags)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// logWatch is a JSON log that a test reads while the code under test still
// writes it, and can wait on.
type logWatch struct {
	mu  sync.Mutex
	buf bytes.Buffer
	// messages receives each event's message as it is logged.
	messages chan string
}

// newLogWatch returns an empty log.
func newLogWatch() *logWatch { return &logWatch{messages: make(chan string, 1000)} }

// Write keeps one event, which slog's JSON handler writes in one call.
func (l *logWatch) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var e struct {
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal(p, &e); err == nil {
		select {
		case l.messages <- e.Msg:
		default:
		}
	}
	return l.buf.Write(p)
}

// String returns the whole log.
func (l *logWatch) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// waitFor waits until an event named msg is logged.
func (l *logWatch) waitFor(t *testing.T, msg string) {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case got := <-l.messages:
			if got == msg {
				return
			}
		case <-timeout:
			t.Fatalf("no %q event was logged:\n%s", msg, l)
		}
	}
}

// event is one logged event.
type event map[string]any

// named returns the logged events named msg, oldest first.
func (l *logWatch) named(t *testing.T, msg string) []event {
	t.Helper()
	var got []event
	decoder := json.NewDecoder(strings.NewReader(l.String()))
	for decoder.More() {
		var e event
		if err := decoder.Decode(&e); err != nil {
			t.Fatalf("decode the log: %v", err)
		}
		if e["msg"] == msg {
			got = append(got, e)
		}
	}
	return got
}

// int returns e's number under key, or -1 when it has none.
func (e event) int(key string) int64 {
	if n, ok := e[key].(float64); ok {
		return int64(n)
	}
	return -1
}

// byID returns the events in events whose paperless_id is each ID, by ID.
func byID(events []event) map[int64]event {
	got := make(map[int64]event, len(events))
	for _, e := range events {
		got[e.int("paperless_id")] = e
	}
	return got
}

// stepClock tells the real time, and starts each pass that Run waits for
// only when a test sends on ticks.
type stepClock struct {
	// waits receives each wait that Run asks for.
	waits chan time.Duration
	ticks chan time.Time
}

// newStepClock returns a clock whose first wait has not begun.
func newStepClock() *stepClock {
	return &stepClock{waits: make(chan time.Duration, 10), ticks: make(chan time.Time)}
}

// Now returns the current time.
func (*stepClock) Now() time.Time { return time.Now() }

// After records the wait, and returns the channel a test ticks.
func (c *stepClock) After(d time.Duration) <-chan time.Time {
	c.waits <- d
	return c.ticks
}

// noRecords fails the test if a pass reads or writes documents, which a
// pass refused before its documents never does.
type noRecords struct{ t *testing.T }

// Documents fails the test.
func (n noRecords) Documents(context.Context) ([]document.Document, error) {
	n.t.Error("the pass read the documents Shadetree holds")
	return nil, errors.New("no records")
}

// CreateDocument fails the test.
func (n noRecords) CreateDocument(context.Context, int64, document.Fields, document.File) (document.Document, bool, error) {
	n.t.Error("the pass recorded a document")
	return document.Document{}, false, errors.New("no records")
}

// noDocuments holds no documents and refuses to record one.
type noDocuments struct{ noRecords }

// Documents returns no documents.
func (noDocuments) Documents(context.Context) ([]document.Document, error) {
	return []document.Document{}, nil
}
