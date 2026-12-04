package web_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/web"
)

// Synthetic logos, as their first bytes show them.
const (
	pngLogo  = "\x89PNG\r\n\x1a\nsynthetic logo"
	jpegLogo = "\xff\xd8\xff\xe0synthetic logo"
)

// settingsFixture is a handler whose settings an administrator, root, may
// change and alice may not.
type settingsFixture struct {
	handler     http.Handler
	store       *store.Store
	files       *files.Store
	root, alice string
}

// newSettingsFixture returns a fixture that keeps files when keepFiles is
// set.
func newSettingsFixture(t *testing.T, keepFiles bool) settingsFixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	accounts := account.New(pool, account.Options{CheapHashes: true})
	f := settingsFixture{store: store.New(pool), alice: signedIn(t, accounts)}
	if _, err := accounts.AddUser(t.Context(), "root", "", true); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	link, err := accounts.CreatePasswordLink(t.Context(), "root")
	if err != nil {
		t.Fatalf("CreatePasswordLink() error = %v", err)
	}
	if _, err := accounts.SetPassword(t.Context(), link.Secret, password); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	started, err := accounts.SignIn(t.Context(), "root", password)
	if err != nil {
		t.Fatalf("SignIn() error = %v", err)
	}
	f.root = started.Secret
	if keepFiles {
		if f.files, err = files.Open(t.TempDir()); err != nil {
			t.Fatalf("files.Open() error = %v", err)
		}
		t.Cleanup(func() {
			if err := f.files.Close(); err != nil {
				t.Errorf("Close() error = %v", err)
			}
		})
	}
	f.handler, err = web.New(f.store, accounts, web.Options{Location: time.UTC, Files: f.files},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return f
}

// form is the settings form as a browser sends it. A nil logo is a file
// input left empty, which a browser sends as a part with no file name.
type form struct {
	name   string
	logo   []byte
	remove bool
}

// encode returns the form's body and its content type.
func (fm form) encode(t *testing.T) (io.Reader, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	err := w.WriteField("site_name", fm.name)
	if fm.remove {
		err = errors.Join(err, w.WriteField("remove_logo", "1"))
	}
	filename := ""
	if fm.logo != nil {
		filename = "logo.png"
	}
	part, partErr := w.CreateFormFile("logo", filename)
	err = errors.Join(err, partErr)
	if partErr == nil {
		_, writeErr := part.Write(fm.logo)
		err = errors.Join(err, writeErr)
	}
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatalf("encode form: %v", err)
	}
	return &body, w.FormDataContentType()
}

// do sends a request with session, if any, and returns the answer.
func (f settingsFixture) do(t *testing.T, method, path, session string, body io.Reader, header map[string]string) answer {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), method, path, body)
	if session != "" {
		request.Header.Set("Cookie", "__Host-shadetree="+session)
	}
	for key, value := range header {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	response := recorder.Result()
	text, err := io.ReadAll(response.Body)
	if err := errors.Join(err, response.Body.Close()); err != nil {
		t.Fatalf("read body: %v", err)
	}
	return answer{status: response.StatusCode, header: response.Header, body: string(text)}
}

// post sends fm as root unless session says otherwise.
func (f settingsFixture) post(t *testing.T, fm form, session string) answer {
	t.Helper()
	body, contentType := fm.encode(t)
	return f.do(t, http.MethodPost, "/settings", session, body, map[string]string{"Content-Type": contentType})
}

// answer is a response's status, header, and body.
type answer struct {
	status int
	header http.Header
	body   string
}

// settings returns what the store holds.
func (f settingsFixture) settings(t *testing.T) site.Settings {
	t.Helper()
	s, err := f.store.Settings(t.Context())
	if err != nil {
		t.Fatalf("Settings() error = %v", err)
	}
	return s
}

func TestSettingsPage(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t, true)

	// Before any save, the pages carry the default name and no logo.
	got := f.do(t, http.MethodGet, "/settings", f.root, nil, nil)
	for _, want := range []string{"<title>Settings · Shadetree</title>", `<a href="/settings">Settings</a>`,
		`enctype="multipart/form-data"`, `value="" placeholder="Shadetree"`, `accept="image/png,image/jpeg"`,
		"at most 500 KB"} {
		if got.status != http.StatusOK || !strings.Contains(got.body, want) {
			t.Errorf("GET /settings as an administrator = %d, want it to contain %s", got.status, want)
		}
	}
	if strings.Contains(got.body, `src="/logo"`) || strings.Contains(got.body, "remove_logo") {
		t.Errorf("GET /settings without a logo shows one")
	}

	got = f.post(t, form{name: " Example Garage ", logo: []byte(pngLogo)}, f.root)
	if got.status != http.StatusSeeOther || got.header.Get("Location") != "/settings?saved=1" {
		t.Fatalf("POST /settings = %d %q, want 303 to /settings?saved=1: %s", got.status,
			got.header.Get("Location"), got.body)
	}
	logo := files.Digest(sha256.Sum256([]byte(pngLogo)))
	if s := f.settings(t); s.SiteName != "Example Garage" || s.LogoSHA256 == nil || *s.LogoSHA256 != logo {
		t.Fatalf("settings after a save = %+v, want the trimmed name and the logo", s)
	}
	got = f.do(t, http.MethodGet, "/settings?saved=1", f.root, nil, nil)
	for _, want := range []string{"<title>Settings · Example Garage</title>", "Saved.",
		`value="Example Garage"`, `<img class="logo" src="/logo"`, `name="remove_logo"`} {
		if !strings.Contains(got.body, want) {
			t.Errorf("GET /settings after a save = %d, want it to contain %s", got.status, want)
		}
	}

	// Everyone sees the name and the logo, and only an administrator the
	// way to change them.
	got = f.do(t, http.MethodGet, "/", f.alice, nil, nil)
	if !strings.Contains(got.body, "<title>Fleet · Example Garage</title>") ||
		!strings.Contains(got.body, `<a href="/"><img src="/logo" alt="">Example Garage</a>`) ||
		strings.Contains(got.body, `href="/settings"`) {
		t.Errorf("GET / as alice = %d %s, want the name and logo and no settings link", got.status, got.body)
	}
	if got := f.do(t, http.MethodGet, "/signin", "", nil, nil); !strings.Contains(got.body, `<img src="/logo" alt="">`) {
		t.Errorf("GET /signin = %d, want the logo", got.status)
	}
	got = f.do(t, http.MethodGet, "/logo", "", nil, nil)
	if got.status != http.StatusOK || got.body != pngLogo || got.header.Get("Content-Type") != "image/png" ||
		got.header.Get("Cache-Control") != "no-cache" || got.header.Get("ETag") != `"`+logo.String()+`"` ||
		got.header.Get("Content-Security-Policy") == "" {
		t.Errorf("GET /logo without a session = %d %v, want the logo, revalidated, under the pages' policy",
			got.status, got.header)
	}
	if got := f.do(t, http.MethodGet, "/logo", "", nil,
		map[string]string{"If-None-Match": `"` + logo.String() + `"`}); got.status != http.StatusNotModified {
		t.Errorf("GET /logo again = %d, want 304", got.status)
	}

	// A form without a file keeps the logo, and can remove it.
	if got := f.post(t, form{name: "Example Shop"}, f.root); got.status != http.StatusSeeOther {
		t.Fatalf("POST /settings without a file = %d: %s", got.status, got.body)
	}
	if s := f.settings(t); s.SiteName != "Example Shop" || s.LogoSHA256 == nil || *s.LogoSHA256 != logo {
		t.Fatalf("settings after a save without a file = %+v, want the new name and the same logo", s)
	}
	if got := f.post(t, form{name: "Example Shop", logo: []byte(jpegLogo)}, f.root); got.status != http.StatusSeeOther {
		t.Fatalf("POST /settings with a JPEG = %d: %s", got.status, got.body)
	}
	if got := f.do(t, http.MethodGet, "/logo", "", nil, nil); got.body != jpegLogo ||
		got.header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("GET /logo after a new one = %d %v, want the JPEG", got.status, got.header)
	}
	if got := f.post(t, form{name: "", remove: true}, f.root); got.status != http.StatusSeeOther {
		t.Fatalf("POST /settings removing the logo = %d: %s", got.status, got.body)
	}
	if s := f.settings(t); s.SiteName != "" || s.LogoSHA256 != nil {
		t.Fatalf("settings after removing the logo = %+v, want the defaults", s)
	}
	if got := f.do(t, http.MethodGet, "/logo", "", nil, nil); got.status != http.StatusNotFound {
		t.Errorf("GET /logo without one = %d, want 404", got.status)
	}
	if got := f.do(t, http.MethodGet, "/", f.alice, nil, nil); !strings.Contains(got.body, "<title>Fleet · Shadetree</title>") ||
		strings.Contains(got.body, `src="/logo"`) {
		t.Errorf("GET / after the defaults return = %d, want the default name and no logo", got.status)
	}
}

func TestSettingsRefusals(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t, true)
	if got := f.post(t, form{name: "Example Garage", logo: []byte(pngLogo)}, f.root); got.status != http.StatusSeeOther {
		t.Fatalf("POST /settings = %d: %s", got.status, got.body)
	}
	saved := f.settings(t)
	pdf := []byte("%PDF-1.4\nsynthetic logo\n%%EOF\n")
	tooLarge := append([]byte(pngLogo), make([]byte, site.MaxLogoBytes)...)
	pastTheLimit := append([]byte(pngLogo), make([]byte, 1<<20)...)
	for _, test := range []struct {
		name    string
		session string
		form    form
		header  map[string]string
		status  int
		want    string
	}{
		{name: "not an administrator", session: f.alice, form: form{name: "Taken"}, status: http.StatusForbidden,
			want: "Only an administrator can change the site&#39;s settings."},
		{name: "a PDF", session: f.root, form: form{name: "Example Garage", logo: pdf}, status: http.StatusBadRequest,
			want: "The logo must be a PNG or JPEG image."},
		{name: "an empty file", session: f.root, form: form{name: "Example Garage", logo: []byte{}},
			status: http.StatusBadRequest, want: "The logo must be a PNG or JPEG image."},
		{name: "a logo too large", session: f.root, form: form{name: "Example Garage", logo: tooLarge},
			status: http.StatusRequestEntityTooLarge, want: "The logo is larger than 500 KB."},
		{name: "a form past the pages' limit", session: f.root, form: form{name: "Example Garage", logo: pastTheLimit},
			status: http.StatusRequestEntityTooLarge, want: "The logo is larger than 500 KB."},
		{name: "a name with a control character", session: f.root, form: form{name: "Example\aGarage", logo: []byte(jpegLogo)},
			status: http.StatusBadRequest, want: "The site name must not contain control characters."},
		{name: "another site's form", session: f.root, form: form{name: "Taken"},
			header: map[string]string{"Sec-Fetch-Site": "cross-site"}, status: http.StatusForbidden},
	} {
		body, contentType := test.form.encode(t)
		header := map[string]string{"Content-Type": contentType}
		for key, value := range test.header {
			header[key] = value
		}
		got := f.do(t, http.MethodPost, "/settings", test.session, body, header)
		if got.status != test.status || !strings.Contains(got.body, test.want) {
			t.Errorf("POST /settings with %s = %d %s, want %d with %q", test.name, got.status, got.body, test.status,
				test.want)
		}
		if s := f.settings(t); s.SiteName != saved.SiteName || s.LogoSHA256 == nil || *s.LogoSHA256 != *saved.LogoSHA256 {
			t.Errorf("settings after %s = %+v, want them unchanged", test.name, s)
		}
	}
	// A refused logo is never stored.
	for _, content := range [][]byte{pdf, tooLarge, []byte(jpegLogo)} {
		if _, err := f.files.Size(files.Digest(sha256.Sum256(content))); err == nil {
			t.Errorf("a refused logo of %d bytes is in the file store", len(content))
		}
	}
	if got := f.do(t, http.MethodGet, "/settings", f.alice, nil, nil); got.status != http.StatusForbidden {
		t.Errorf("GET /settings as alice = %d, want 403", got.status)
	}
	if got := f.do(t, http.MethodGet, "/settings", "", nil, nil); got.status != http.StatusSeeOther ||
		got.header.Get("Location") != "/signin?next=%2Fsettings" {
		t.Errorf("GET /settings without a session = %d %q, want 303 to sign in", got.status, got.header.Get("Location"))
	}
}

// TestSettingsWithoutAFileStore checks that a server keeping no files
// takes a name but no logo.
func TestSettingsWithoutAFileStore(t *testing.T) {
	t.Parallel()
	f := newSettingsFixture(t, false)
	got := f.do(t, http.MethodGet, "/settings", f.root, nil, nil)
	if !strings.Contains(got.body, "This server keeps no files, so it takes no logo.") ||
		strings.Contains(got.body, `type="file"`) {
		t.Errorf("GET /settings without a file store = %d, want no file input", got.status)
	}
	if got := f.post(t, form{name: "Example Garage", logo: []byte(pngLogo)}, f.root); got.status != http.StatusBadRequest ||
		!strings.Contains(got.body, "This server keeps no files") {
		t.Errorf("POST /settings with a logo and no file store = %d, want 400", got.status)
	}
	if got := f.post(t, form{name: "Example Garage"}, f.root); got.status != http.StatusSeeOther {
		t.Errorf("POST /settings with a name = %d, want 303", got.status)
	}
	if s := f.settings(t); s.SiteName != "Example Garage" || s.LogoSHA256 != nil {
		t.Errorf("settings = %+v, want the name alone", s)
	}
	if got := f.do(t, http.MethodGet, "/logo", "", nil, nil); got.status != http.StatusNotFound {
		t.Errorf("GET /logo without a file store = %d, want 404", got.status)
	}
}
