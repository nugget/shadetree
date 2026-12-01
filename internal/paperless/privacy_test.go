package paperless_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/paperless"
)

// TestNoErrorOrLogHoldsSecretsOrDocuments makes the client fail in every way
// these tests arrange, against answers and headers full of sentinels, and
// logs each error as a scanner would. Neither an error nor the log may hold
// the token, a request's query, or anything that a document says.
func TestNoErrorOrLogHoldsSecretsOrDocuments(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	var errs []error
	collect := func(what string, err error) {
		if err == nil {
			t.Errorf("%s: no error, want one", what)
			return
		}
		errs = append(errs, err)
	}
	lowered := func(c *paperless.Client) *paperless.Client {
		limits := paperless.DefaultLimits()
		limits.ListBytes, limits.DetailBytes, limits.SlimDetailBytes = 4096, 4096, 4096
		limits.ListTime, limits.DetailTime, limits.DownloadTime = 10*time.Second, 10*time.Second, 200*time.Millisecond
		paperless.SetLimits(c, limits)
		return c
	}

	for _, f := range failures(4096) {
		c := lowered(startServer(t, f.answer).client(t))
		_, err := c.List(ctx)
		collect("List() with "+f.name, err)
		_, err = c.Detail(ctx, 7)
		collect("Detail() with "+f.name, err)
	}
	for _, f := range downloadFailures() {
		c := lowered(startServer(t, f.answer).client(t))
		collect("Download() with "+f.name, download(ctx, c))
	}

	untagged := pdfDoc(8)
	untagged.tags = []int64{unconfiguredTag}
	_, err := startServer(t, newFake(pdfDoc(7), untagged)).client(t).List(ctx)
	collect("List() of an untagged document", err)
	_, err = startServer(t, &fake{visible: 3, docs: []doc{pdfDoc(7)}}).client(t).List(ctx)
	collect("List() with documents outside the tags", err)

	s := startServer(t, newFake(pdfDoc(7)))
	other, err := paperless.New(s.config(t, "https://paperless.example.net/"), s.roots())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	_, err = other.List(ctx)
	collect("List() from a server with another name", err)
	cfg := s.config(t, "https://example.com/?token="+token)
	_, err = paperless.New(cfg, nil)
	collect("New() with a URL that holds the token", err)
	cfg = s.config(t, "https://example.com/")
	cfg.Token = "Token " + token
	_, err = paperless.New(cfg, nil)
	collect("New() with a pasted Token prefix", err)

	detail, err := s.client(t).Detail(ctx, 7)
	if err != nil || !strings.Contains(detail.Text, sentinelText) {
		t.Fatalf("Detail() = %+v, %v; want the document's text", detail, err)
	}

	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug - 4}))
	for _, err := range errs {
		logger.ErrorContext(ctx, "paperless scan failed", "error", err)
		for _, text := range []string{err.Error(), fmt.Sprintf("%+v", err)} {
			for _, sentinel := range sentinels {
				if strings.Contains(text, sentinel) {
					t.Errorf("an error repeats %q: %s", sentinel, text)
				}
			}
		}
	}
	logger.InfoContext(ctx, "document read", "detail", detail)
	for _, sentinel := range sentinels {
		if strings.Contains(log.String(), sentinel) {
			t.Errorf("the log repeats %q:\n%s", sentinel, log.String())
		}
	}
	if !strings.Contains(log.String(), `"text_bytes":`+strconv.Itoa(len(detail.Text))) {
		t.Errorf("the log holds no length for the detail's text:\n%s", log.String())
	}
}

// downloadFailures returns failing answers to a download, each full of
// sentinels in its body and headers.
func downloadFailures() []failure {
	sentinelBody := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Disposition", `attachment; filename="`+sentinelFileName+`"`)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, sentinelTitle+" "+sentinelText)
		}
	}
	return append([]failure{
		{name: "404", answer: sentinelBody(http.StatusNotFound)},
		{name: "500", answer: sentinelBody(http.StatusInternalServerError)},
		{name: "a redirect", answer: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/accounts/login/?next="+sentinelFileName+"&original=true", http.StatusFound)
		}},
		{name: "a declared size past the limit", answer: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Disposition", `attachment; filename="`+sentinelFileName+`"`)
			w.Header().Set("Content-Length", "2048")
			_, _ = io.WriteString(w, strings.Repeat(sentinelText, 2048/len(sentinelText)+1)[:2048])
		}},
		{name: "a body past the limit", answer: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Disposition", `attachment; filename="`+sentinelFileName+`"`)
			for range 100 {
				_, _ = io.WriteString(w, sentinelText)
				flush(w)
			}
		}},
		{name: "a stalled body", answer: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Disposition", `attachment; filename="`+sentinelFileName+`"`)
			_, _ = io.WriteString(w, sentinelText)
			flush(w)
			<-r.Context().Done()
		}},
	}, malformed()...)
}

// download downloads document 7 through c with a 1 KiB limit and reads it
// to the end, returning the first error.
func download(ctx context.Context, c *paperless.Client) error {
	original, err := c.Download(ctx, 7, 1024)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, original)
	if closeErr := original.Close(); err == nil {
		err = closeErr
	}
	return err
}
