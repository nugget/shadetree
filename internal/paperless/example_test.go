package paperless_test

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/paperless"
)

// Example lists the tagged documents of a synthetic paperless-ngx, then
// reads each and downloads its original, checking what intake must before
// it keeps anything: that the document still carries a tag, that it hasn't
// changed since it was listed, and that its bytes hash to paperless-ngx's
// checksum. Intake streams the original into a [files.Writer] with the same
// limit, which hashes it as this hash does.
func Example() {
	original := []byte("%PDF-1.4\n%synthetic\n%%EOF\n")
	sum := sha256.Sum256(original)
	// One document, 7, tagged 12, and the token sees nothing else.
	versions := `"versions":[{"id":7,"checksum":"` + hex.EncodeToString(sum[:]) + `","is_root":true}]`
	answers := map[string]string{
		"/api/documents/?page_size=1&fields=id": `{"count":1,"next":null,"previous":null,"results":[{"id":7}]}`,
		"/api/documents/?tags__id__in=12&ordering=id&page_size=10000&fields=id,tags,mime_type,versions": `{"count":1,"next":null,"previous":null,` +
			`"results":[{"id":7,"tags":[12],"mime_type":"application/pdf",` + versions + `}]}`,
		"/api/documents/7/?fields=id,tags,versions,content": `{"id":7,"tags":[12],` + versions + `,"content":"synthetic OCR text"}`,
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Version", "3.5.1")
		if r.URL.RequestURI() == "/api/documents/7/download/?original=true" {
			_, _ = w.Write(original)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answers[r.URL.RequestURI()])
	}))
	defer server.Close()

	// The client reaches the server as https://example.com/, a name on its
	// certificate, by dialing the server's own address.
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client, err := paperless.New(paperless.Config{
		URL:     &url.URL{Scheme: "https", Host: "example.com"},
		Address: netip.MustParseAddrPort(server.Listener.Addr().String()),
		Token:   "0123456789abcdef0123456789abcdef01234567",
		Tags:    []int64{12},
	}, roots)
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := context.Background()
	listing, err := client.List(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("paperless-ngx %s: %d tagged of %d visible\n", listing.Version, len(listing.Documents), listing.Visible)

	for _, listed := range listing.Documents {
		detail, err := client.Detail(ctx, listed.ID)
		if err != nil {
			fmt.Println(err)
			return
		}
		if !detail.Tagged || detail.Checksum != listed.Checksum {
			fmt.Printf("document %d left the tags or changed since it was listed\n", listed.ID)
			continue
		}
		download, err := client.Download(ctx, listed.ID, document.MaxBytes)
		if err != nil {
			fmt.Println(err)
			return
		}
		hash := sha256.New()
		size, err := io.Copy(hash, download)
		if closeErr := download.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("document %d: %d bytes, checksum matches: %t, %d bytes of text\n",
			listed.ID, size, files.Digest(hash.Sum(nil)) == detail.Checksum, len(detail.Text))
	}
	// Output:
	// paperless-ngx 3.5.1: 1 tagged of 1 visible
	// document 7: 26 bytes, checksum matches: true, 18 bytes of text
}
