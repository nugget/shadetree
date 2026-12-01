package paperless

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// The network path's own time limits: for dialing the address, for the TLS
// handshake, and for an answer's headers once a request is sent. Each
// request as a whole also has a time limit, in [limits].
const (
	dialTimeout           = 10 * time.Second
	handshakeTimeout      = 10 * time.Second
	responseHeaderTimeout = 30 * time.Second
	// idleTimeout closes a connection left idle this long, as one is
	// between two passes of a scanner.
	idleTimeout = 90 * time.Second
	// maxHeaderBytes caps an answer's header; paperless-ngx's take a few
	// kilobytes.
	maxHeaderBytes = 64 << 10
)

// newHTTPClient returns the http.Client that every request goes through.
// Each connection dials address, whatever host a request names, and TLS
// verifies the certificate as serverName's, the URL's host name, against
// roots, or the system's roots when roots is nil. Since the dial and the
// name are both fixed, the token can reach only that server, proven to be
// that host.
func newHTTPClient(serverName string, address netip.AddrPort, roots *x509.CertPool) *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout}
	target := address.String()
	return &http.Client{
		Transport: &http.Transport{
			// No proxy, whatever the environment names: the path to
			// paperless-ngx is the address alone.
			Proxy: nil,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp", target)
			},
			TLSClientConfig: &tls.Config{
				ServerName: serverName,
				RootCAs:    roots,
				MinVersion: tls.VersionTLS12,
			},
			TLSHandshakeTimeout:    handshakeTimeout,
			ResponseHeaderTimeout:  responseHeaderTimeout,
			IdleConnTimeout:        idleTimeout,
			MaxResponseHeaderBytes: maxHeaderBytes,
			// net/http then neither asks for gzip nor unpacks it, so a body
			// arrives as paperless-ngx stores it, and an encoded one is
			// refused rather than hashed.
			DisableCompression: true,
		},
		// A redirect, such as the one to paperless-ngx's sign-in page that
		// a refused token can get, comes back as the answer, which is then
		// refused. Its Location is never fetched, so the token never
		// follows it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
