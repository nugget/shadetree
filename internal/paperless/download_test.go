package paperless_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/paperless"
)

// chunked returns a handler that sends original in pieces, flushing after
// each, so its size is never declared.
func chunked(original []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="`+sentinelFileName+`"`)
		for piece := range slices.Chunk(original, 7) {
			_, _ = w.Write(piece)
			flush(w)
		}
	})
}

func TestDownload(t *testing.T) {
	t.Parallel()
	seven := pdfDoc(7)
	tests := []struct {
		name    string
		handler http.Handler
		limit   int64
		size    int64
	}{
		{name: "a declared size", handler: newFake(seven), limit: 1 << 20, size: int64(len(seven.original))},
		{name: "a declared size at the limit", handler: newFake(seven), limit: int64(len(seven.original)), size: int64(len(seven.original))},
		{name: "no declared size", handler: chunked(seven.original), limit: 1 << 20, size: -1},
		{name: "no declared size, at the limit", handler: chunked(seven.original), limit: int64(len(seven.original)), size: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, test.handler)
			original, err := s.client(t).Download(t.Context(), 7, test.limit)
			if err != nil {
				t.Fatalf("Download() error = %v", err)
			}
			if original.Size != test.size {
				t.Errorf("Size = %d, want %d", original.Size, test.size)
			}
			hash := sha256.New()
			got, err := io.ReadAll(io.TeeReader(original, hash))
			if err != nil || !bytes.Equal(got, seven.original) || files.Digest(hash.Sum(nil)) != seven.digest() {
				t.Errorf("the original read as %q, %v; want %q, whose SHA-256 is its checksum", got, err, seven.original)
			}
			for range 2 {
				if err := original.Close(); err != nil {
					t.Errorf("Close() error = %v", err)
				}
			}
			if _, err := original.Read(make([]byte, 1)); !errors.Is(err, fs.ErrClosed) {
				t.Errorf("Read() after Close() error = %v, want fs.ErrClosed", err)
			}
		})
	}
}

func TestDownloadRefusesAnOriginalPastItsLimit(t *testing.T) {
	t.Parallel()
	seven := pdfDoc(7)
	limit := int64(len(seven.original) - 1)

	t.Run("a declared size, before its body comes", func(t *testing.T) {
		t.Parallel()
		s := startServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(seven.original)))
			w.WriteHeader(http.StatusOK)
			flush(w)
			<-r.Context().Done()
		}))
		original, err := s.client(t).Download(t.Context(), 7, limit)
		if !errors.Is(err, files.ErrTooLarge) || original != nil {
			t.Errorf("Download() = %v, %v; want files.ErrTooLarge", original, err)
		}
	})

	t.Run("no declared size", func(t *testing.T) {
		t.Parallel()
		s := startServer(t, chunked(seven.original))
		original, err := s.client(t).Download(t.Context(), 7, limit)
		if err != nil {
			t.Fatalf("Download() error = %v", err)
		}
		defer func() {
			if err := original.Close(); err != nil {
				t.Errorf("Close() error = %v", err)
			}
		}()
		// The caller's Writer takes no more than the same limit, and is
		// never handed a byte past it.
		dir := t.TempDir()
		store, err := files.Open(dir)
		if err != nil {
			t.Fatalf("files.Open() error = %v", err)
		}
		t.Cleanup(func() {
			if err := store.Close(); err != nil {
				t.Errorf("close the store: %v", err)
			}
		})
		w, err := store.Create(limit)
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		n, err := io.Copy(w, original)
		if !errors.Is(err, files.ErrTooLarge) || n != limit {
			t.Errorf("io.Copy() = %d, %v; want %d bytes, then files.ErrTooLarge from the download", n, err, limit)
		}
		if err := w.Close(); err != nil {
			t.Errorf("close the Writer: %v", err)
		}
		if _, err := original.Read(make([]byte, 1)); !errors.Is(err, files.ErrTooLarge) {
			t.Errorf("Read() after the limit error = %v, want files.ErrTooLarge again", err)
		}
		stored, err := os.ReadDir(filepath.Join(dir, "sha256"))
		if err != nil || len(stored) != 0 {
			t.Errorf("the store holds %v, %v; want nothing", stored, err)
		}
	})
}

func TestDownloadFails(t *testing.T) {
	t.Parallel()
	stall := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pdf[:5])
		flush(w)
		<-r.Context().Done()
	}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		// short gives the download a fifth of a second, and cancel
		// cancels the caller's context once the body has started.
		short, cancel bool
		check         func(error) bool
	}{
		{name: "404", handler: func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }, check: func(err error) bool {
			statusErr, ok := errors.AsType[*paperless.StatusError](err)
			return ok && statusErr.StatusCode == http.StatusNotFound
		}},
		{name: "a redirect", handler: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/api/documents/7/download/?original=false", http.StatusFound)
		}, check: func(err error) bool {
			statusErr, ok := errors.AsType[*paperless.StatusError](err)
			return ok && statusErr.StatusCode == http.StatusFound
		}},
		{name: "a gzipped original", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(pdf)
		}, check: func(err error) bool { return errors.Is(err, paperless.ErrBadResponse) }},
		{name: "a gzipped original after an identity line", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Encoding"] = []string{"identity", "gzip"}
			_, _ = w.Write(pdf)
		}, check: func(err error) bool { return errors.Is(err, paperless.ErrBadResponse) }},
		{name: "a gzipped original in a list of codings", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", "identity, gzip")
			_, _ = w.Write(pdf)
		}, check: func(err error) bool { return errors.Is(err, paperless.ErrBadResponse) }},
		{name: "past the download's time", handler: stall, short: true, check: func(err error) bool {
			return errors.Is(err, context.DeadlineExceeded)
		}},
		{name: "a canceled download", handler: stall, cancel: true, check: func(err error) bool {
			return errors.Is(err, context.Canceled)
		}},
		{name: "a body shorter than declared", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(pdf)+10))
			_, _ = w.Write(pdf)
		}, check: func(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, test.handler)
			c := s.client(t)
			if test.short {
				limits := paperless.DefaultLimits()
				limits.DownloadTime = 200 * time.Millisecond
				paperless.SetLimits(c, limits)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			original, err := c.Download(ctx, 7, 1<<20)
			if err == nil {
				if test.cancel {
					cancel()
				}
				_, err = io.ReadAll(original)
				if closeErr := original.Close(); closeErr != nil {
					t.Errorf("Close() error = %v", closeErr)
				}
			}
			if !test.check(err) {
				t.Errorf("the download's error = %v, which isn't the one expected", err)
			}
			if err != nil && strings.Contains(err.Error(), "original=") {
				t.Errorf("the download's error = %q repeats a query", err)
			}
		})
	}
}

func TestDownloadRefusesMalformedAnswers(t *testing.T) {
	t.Parallel()
	for _, f := range malformed() {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			err := download(t.Context(), startServer(t, f.answer).client(t))
			if !errors.Is(err, paperless.ErrBadResponse) {
				t.Errorf("the download's error = %v, want ErrBadResponse", err)
			}
		})
	}
}

func TestDownloadRefusesBadArguments(t *testing.T) {
	t.Parallel()
	c, s := serveFake(t, newFake(pdfDoc(7)))
	for _, args := range [][2]int64{{0, 1 << 20}, {-7, 1 << 20}, {7, -1}} {
		if original, err := c.Download(t.Context(), args[0], args[1]); err == nil || original != nil {
			t.Errorf("Download(%d, %d) = %v, %v; want an error", args[0], args[1], original, err)
		}
	}
	if got := s.requests(); len(got) != 0 {
		t.Errorf("Download() sent %d requests, want none", len(got))
	}
}
