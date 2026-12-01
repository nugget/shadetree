package paperless

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/document"
)

// TestClientSettings pins the settings that the network path and the caps
// depend on, which the behavior tests can't all reach in reasonable time:
// a 30-second header timeout, say, or a 32 MiB answer.
func TestClientSettings(t *testing.T) {
	t.Parallel()
	c, err := New(Config{
		URL:     &url.URL{Scheme: "https", Host: "paperless.example.net:8443", Path: "/paperless"},
		Address: netip.MustParseAddrPort("192.0.2.10:443"),
		Token:   "0123456789abcdef0123456789abcdef01234567",
		Tags:    []int64{40, 12},
	}, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	transport, ok := c.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("the client's transport is a %T, want an *http.Transport", c.http.Transport)
	}
	checks := []struct {
		name string
		ok   bool
	}{
		{"no proxy", transport.Proxy == nil},
		{"no compression", transport.DisableCompression},
		{"a dial of its own", transport.DialContext != nil && transport.DialTLSContext == nil},
		{"TLS 1.2 or later", transport.TLSClientConfig.MinVersion == tls.VersionTLS12},
		{"TLS verifies the URL's host name", transport.TLSClientConfig.ServerName == "paperless.example.net"},
		{"TLS verifies at all", !transport.TLSClientConfig.InsecureSkipVerify},
		{"the system's roots", transport.TLSClientConfig.RootCAs == nil},
		{"a 10-second handshake", transport.TLSHandshakeTimeout == 10*time.Second},
		{"a 30-second wait for headers", transport.ResponseHeaderTimeout == 30*time.Second},
		{"capped headers", transport.MaxResponseHeaderBytes == 64<<10},
		{"redirects refused", c.http.CheckRedirect != nil && errors.Is(c.http.CheckRedirect(nil, nil), http.ErrUseLastResponse)},
		{"no overall timeout, which would cut a download's stream", c.http.Timeout == 0},
		{"the base URL ends in a slash", c.base.String() == "https://paperless.example.net:8443/paperless/"},
		{"the tag filter", c.tagFilter == "40,12"},
		{"the token in its header", c.authorization == "Token 0123456789abcdef0123456789abcdef01234567"},
		{"8 MiB listings", c.limits.list == 8<<20},
		{"32 MiB details", c.limits.detail == 32<<20},
		{"1 MiB details without text", c.limits.slimDetail == 1<<20},
		{"text up to document.MaxTextBytes", c.limits.text == document.MaxTextBytes},
		{"a minute for each listing", c.limits.listTime == time.Minute},
		{"a minute for each detail", c.limits.detailTime == time.Minute},
		{"10 minutes for a download", c.limits.downloadTime == 10*time.Minute},
	}
	for _, check := range checks {
		if !check.ok {
			t.Errorf("the client lacks %s", check.name)
		}
	}
}

// TestBaseURL checks the base that every request path resolves against: the
// URL with a path that ends in a slash, its escaping kept.
func TestBaseURL(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"https://paperless.example.net":            "https://paperless.example.net/",
		"https://paperless.example.net/":           "https://paperless.example.net/",
		"https://paperless.example.net/paperless":  "https://paperless.example.net/paperless/",
		"https://paperless.example.net/paperless/": "https://paperless.example.net/paperless/",
		"https://paperless.example.net/a%2Fb":      "https://paperless.example.net/a%2Fb/",
		"https://192.0.2.10:8443/x":                "https://192.0.2.10:8443/x/",
	}
	for raw, want := range tests {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		base, err := checkURL(u)
		if err != nil || base.String() != want {
			t.Errorf("checkURL(%s) = %v, %v; want %s", raw, base, err, want)
		}
		if u.String() != raw {
			t.Errorf("checkURL(%s) changed its argument to %s", raw, u)
		}
	}
}
