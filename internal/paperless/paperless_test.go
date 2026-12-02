package paperless_test

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/paperless"
)

func TestNewRefusesBadSettings(t *testing.T) {
	t.Parallel()
	valid := func() paperless.Config {
		return paperless.Config{
			URL:     &url.URL{Scheme: "https", Host: "paperless.example.net", Path: "/"},
			Address: netip.MustParseAddrPort("192.0.2.10:443"),
			Token:   token,
			Tags:    []int64{12, 40},
		}
	}
	withURL := func(raw string) func(*paperless.Config) {
		return func(c *paperless.Config) {
			u, err := url.Parse(raw)
			if err != nil {
				panic(err)
			}
			c.URL = u
		}
	}
	withAddress := func(a netip.AddrPort) func(*paperless.Config) {
		return func(c *paperless.Config) { c.Address = a }
	}
	withToken := func(s string) func(*paperless.Config) { return func(c *paperless.Config) { c.Token = s } }
	withTags := func(tags ...int64) func(*paperless.Config) { return func(c *paperless.Config) { c.Tags = tags } }
	tooMany := make([]int64, 21)
	for i := range tooMany {
		tooMany[i] = int64(i + 1)
	}
	tests := []struct {
		name   string
		change func(*paperless.Config)
		want   string
		// secret is a value that the error must not repeat.
		secret string
	}{
		{name: "no URL", change: func(c *paperless.Config) { c.URL = nil }, want: "URL is required"},
		{name: "http", change: withURL("http://paperless.example.net/"), want: "must use https"},
		{name: "upper-case scheme", change: func(c *paperless.Config) { c.URL.Scheme = "HTTPS" }, want: "must use https"},
		{name: "user info", change: withURL("https://user:hunter2@paperless.example.net/"), want: "user info", secret: "hunter2"},
		{name: "no host", change: withURL("https:///paperless/"), want: "must name a host"},
		{name: "opaque", change: withURL("https:paperless.example.net"), want: "must name a host"},
		{name: "query", change: withURL("https://paperless.example.net/?key=s3cr3t"), want: "query", secret: "s3cr3t"},
		{name: "empty query", change: withURL("https://paperless.example.net/?"), want: "query"},
		{name: "fragment", change: withURL("https://paperless.example.net/#s3cr3t"), want: "fragment", secret: "s3cr3t"},
		{name: "no address", change: withAddress(netip.AddrPort{}), want: "IP address and port"},
		{name: "unspecified IPv4", change: withAddress(netip.MustParseAddrPort("0.0.0.0:443")), want: "unspecified"},
		{name: "unspecified IPv6", change: withAddress(netip.MustParseAddrPort("[::]:443")), want: "unspecified"},
		{name: "unspecified IPv4 mapped into IPv6", change: withAddress(netip.MustParseAddrPort("[::ffff:0.0.0.0]:443")), want: "unspecified"},
		{name: "unspecified IPv6 with a zone", change: withAddress(netip.MustParseAddrPort("[::%eth0]:443")), want: "unspecified"},
		{name: "port 0", change: withAddress(netip.MustParseAddrPort("192.0.2.10:0")), want: "port"},
		{name: "no token", change: withToken(""), want: "40 lowercase hex digits"},
		{name: "placeholder", change: withToken("change-me-to-the-paperless-token-0000000"), want: "40 lowercase hex digits", secret: "change-me"},
		{name: "upper case", change: withToken(strings.ToUpper(token)), want: "40 lowercase hex digits", secret: strings.ToUpper(token)},
		{name: "39 digits", change: withToken(token[:39]), want: "40 lowercase hex digits", secret: token[:39]},
		{name: "41 digits", change: withToken(token + "0"), want: "40 lowercase hex digits", secret: token},
		{name: "Token prefix", change: withToken("Token " + token), want: "40 lowercase hex digits", secret: token},
		{name: "no tags", change: withTags(), want: "1 to 20 tag IDs"},
		{name: "21 tags", change: withTags(tooMany...), want: "1 to 20 tag IDs"},
		{name: "tag 0", change: withTags(12, 0), want: "positive"},
		{name: "negative tag", change: withTags(-1), want: "positive"},
		{name: "repeated tag", change: withTags(12, 40, 12), want: "must not repeat"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid()
			test.change(&cfg)
			c, err := paperless.New(cfg, nil)
			if err == nil || c != nil {
				t.Fatalf("New() = %v, %v; want an error", c, err)
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("New() error = %q, want it to say %q", err, test.want)
			}
			for _, secret := range []string{test.secret, token, "paperless.example.net", "192.0.2.10"} {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Errorf("New() error = %q repeats %q", err, secret)
				}
			}
		})
	}
}

func TestNewTakesGoodSettings(t *testing.T) {
	t.Parallel()
	tags := make([]int64, 20)
	for i := range tags {
		tags[i] = int64(i + 1)
	}
	for _, raw := range []string{"https://paperless.example.net", "https://192.0.2.10:8443/paperless", "https://[2001:db8::1]/"} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		cfg := paperless.Config{URL: u, Address: netip.MustParseAddrPort("[2001:db8::1]:443"), Token: token, Tags: tags}
		if _, err := paperless.New(cfg, x509.NewCertPool()); err != nil {
			t.Errorf("New() with %s error = %v", raw, err)
		}
	}
}

// TestRequests checks every request that the client sends: a GET with
// exactly the token, the API version and the identity encoding, to the
// path and query the client means, naming the URL's host to TLS and in
// Host, whatever address it dials.
func TestRequests(t *testing.T) {
	t.Parallel()
	large := pdfDoc(9)
	large.text = strings.Repeat("x", 4000)
	tests := []struct {
		url, prefix, host, serverName string
	}{
		{url: "https://example.com/", prefix: "/", host: "example.com", serverName: "example.com"},
		{url: "https://example.com/paperless", prefix: "/paperless/", host: "example.com", serverName: "example.com"},
		{url: "https://www.example.com:8443/paperless/", prefix: "/paperless/", host: "www.example.com:8443", serverName: "www.example.com"},
		// No server name is sent for an IP address, and TLS checks the
		// certificate's IP addresses instead.
		{url: "https://127.0.0.1/", prefix: "/", host: "127.0.0.1", serverName: ""},
	}
	for _, test := range tests {
		t.Run(test.url, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, http.StripPrefix(strings.TrimSuffix(test.prefix, "/"), newFake(pdfDoc(7), large)))
			c, err := paperless.New(s.config(t, test.url), s.roots())
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			limits := paperless.DefaultLimits()
			limits.DetailBytes = 2048
			paperless.SetLimits(c, limits)
			ctx := t.Context()
			if _, err := c.List(ctx); err != nil {
				t.Fatalf("List() error = %v", err)
			}
			for _, id := range []int64{7, 9} {
				if _, err := c.Detail(ctx, id); err != nil {
					t.Fatalf("Detail(%d) error = %v", id, err)
				}
			}
			original, err := c.Download(ctx, 7, 1<<20)
			if err != nil {
				t.Fatalf("Download() error = %v", err)
			}
			_, err = io.Copy(io.Discard, original)
			if err := errors.Join(err, original.Close()); err != nil {
				t.Fatalf("read the original: %v", err)
			}

			want := []seen{
				{path: "api/documents/", query: "page_size=1&fields=id"},
				{path: "api/documents/", query: "tags__id__in=12,40&ordering=id&page_size=10000&fields=id,tags,mime_type,versions"},
				{path: "api/documents/7/", query: "fields=id,tags,versions,content"},
				{path: "api/documents/9/", query: "fields=id,tags,versions,content"},
				{path: "api/documents/9/", query: "fields=id,tags,versions"},
				{path: "api/documents/7/download/", query: "original=true"},
			}
			got := s.requests()
			if len(got) != len(want) {
				t.Fatalf("the server saw %d requests, want %d: %+v", len(got), len(want), got)
			}
			for i, r := range got {
				if r.method != http.MethodGet || r.path != test.prefix+want[i].path || r.query != want[i].query {
					t.Errorf("request %d = %s %s?%s, want GET %s%s?%s", i, r.method, r.path, r.query, test.prefix, want[i].path, want[i].query)
				}
				if r.host != test.host || r.serverName != test.serverName {
					t.Errorf("request %d named Host %q and TLS server %q, want %q and %q", i, r.host, r.serverName, test.host, test.serverName)
				}
				checkHeaders(t, r.header)
			}
		})
	}
}

// checkHeaders fails the test unless header holds exactly the headers
// that every request carries, besides Go's User-Agent.
func checkHeaders(t *testing.T, header http.Header) {
	t.Helper()
	want := map[string]string{
		"Accept":          "application/json; version=10",
		"Accept-Encoding": "identity",
		"Authorization":   "Token " + token,
	}
	for name, value := range want {
		if got := header.Values(name); len(got) != 1 || got[0] != value {
			t.Errorf("header %s = %q, want %q", name, got, value)
		}
	}
	names := slices.Sorted(maps.Keys(header))
	if !slices.Equal(names, []string{"Accept", "Accept-Encoding", "Authorization", "User-Agent"}) {
		t.Errorf("the request's headers are %q, want Accept, Accept-Encoding, Authorization and User-Agent alone", names)
	}
}

func TestTLSVerifiesTheURLsHost(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, url string
		// systemRoots asks for a Client that trusts the system's
		// certificate authorities, which never signed the test server's.
		systemRoots bool
		check       func(error) bool
	}{
		{name: "a host that the certificate doesn't name", url: "https://paperless.example.net/", check: func(err error) bool {
			_, ok := errors.AsType[x509.HostnameError](err)
			return ok
		}},
		{name: "a certificate from an authority that isn't trusted", url: "https://example.com/", systemRoots: true, check: func(err error) bool {
			_, ok := errors.AsType[x509.UnknownAuthorityError](err)
			return ok
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, newFake(pdfDoc(7)))
			roots := s.roots()
			if test.systemRoots {
				roots = nil
			}
			c, err := paperless.New(s.config(t, test.url), roots)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			_, err = c.List(t.Context())
			if _, ok := errors.AsType[*tls.CertificateVerificationError](err); !ok || !test.check(err) {
				t.Errorf("List() error = %v, want a certificate verification error of the right kind", err)
			}
			if got := s.requests(); len(got) != 0 {
				t.Errorf("the server answered %d requests, want none", len(got))
			}
		})
	}
}

func TestTLSRefusesVersionsBefore1_2(t *testing.T) {
	t.Parallel()
	s := startServerWith(t, newFake(pdfDoc(7)), &tls.Config{ //nolint:gosec // G402: a TLS 1.1 server, for the client to refuse.
		MinVersion: tls.VersionTLS10,
		MaxVersion: tls.VersionTLS11,
	})
	// The server must speak TLS 1.1, or the client's refusal proves nothing.
	control := &tls.Dialer{Config: &tls.Config{ //nolint:gosec // G402: a control that must reach the TLS 1.1 server.
		RootCAs: s.roots(), ServerName: "example.com", MinVersion: tls.VersionTLS10,
	}}
	conn, err := control.DialContext(t.Context(), "tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatalf("a TLS 1.1 client can't reach the server: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = s.client(t).List(t.Context())
	if err == nil || !strings.Contains(err.Error(), "protocol version") {
		t.Errorf("List() error = %v, want a refused protocol version", err)
	}
	if got := s.requests(); len(got) != 0 {
		t.Errorf("the server answered %d requests, want none", len(got))
	}
}

// TestUnreachable doesn't run in parallel with the other tests, whose
// servers could otherwise take the port it closes.
func TestUnreachable(t *testing.T) {
	s := startServer(t, newFake(pdfDoc(7)))
	c := s.client(t)
	s.Close()
	ctx := t.Context()
	_, listErr := c.List(ctx)
	_, detailErr := c.Detail(ctx, 7)
	original, downloadErr := c.Download(ctx, 7, 1<<20)
	if original != nil {
		t.Errorf("Download() = %v, want nil", original)
	}
	for _, err := range []error{listErr, detailErr, downloadErr} {
		if _, ok := errors.AsType[*net.OpError](err); !ok {
			t.Errorf("error = %v, want a *net.OpError from dialing", err)
		} else if strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), "?") {
			t.Errorf("error = %q repeats the URL", err)
		}
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	loginPage := "/accounts/login/?next=/api/documents/%3Fpage_size%3D1%26fields%3Did"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/documents/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, loginPage, http.StatusFound)
	})
	mux.HandleFunc("/accounts/login/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<title>"+sentinelTitle+"</title>")
	})
	s := startServer(t, mux)
	_, err := s.client(t).List(t.Context())
	statusErr, ok := errors.AsType[*paperless.StatusError](err)
	if !ok || statusErr.StatusCode != http.StatusFound {
		t.Fatalf("List() error = %v, want a *StatusError for 302", err)
	}
	if strings.Contains(err.Error(), "accounts") || strings.Contains(err.Error(), "next=") {
		t.Errorf("List() error = %q repeats the redirect's Location", err)
	}
	for _, r := range s.requests() {
		if r.path != "/api/documents/" {
			t.Errorf("the client requested %s, which only the redirect named", r.path)
		}
	}
}
