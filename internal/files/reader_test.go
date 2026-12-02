package files_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/files"
)

func TestOpenFile(t *testing.T) {
	t.Parallel()
	s, dir := openStore(t)
	stored := commit(t, s, pdf)
	r, err := s.OpenFile(stored)
	if err != nil {
		t.Fatalf("OpenFile() of a stored file error = %v", err)
	}
	content, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(content, pdf) || r.Size() != int64(len(pdf)) {
		t.Fatalf("read %q, %v with Size() %d; want the stored bytes and their size", content, err, r.Size())
	}
	if _, err := r.Seek(1, io.SeekStart); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	if rest, err := io.ReadAll(r); err != nil || !bytes.Equal(rest, pdf[1:]) {
		t.Fatalf("read after Seek() = %q, %v; want all but the first byte", rest, err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	// A read after Close fails, and names the file by its path inside the
	// store, never by the store's directory.
	if _, err := r.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), dir) ||
		!strings.Contains(err.Error(), "sha256/"+stored.String()) {
		t.Errorf("Read() after Close() error = %v, want one naming sha256/%s and not %s", err, stored, dir)
	}

	missing := files.Digest(sha256.Sum256([]byte("never stored")))
	if _, err := s.OpenFile(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("OpenFile() of a missing file error = %v, want fs.ErrNotExist", err)
	}
	// The link points at a real stored file, so following it would succeed.
	link := files.Digest(sha256.Sum256([]byte("a link")))
	if err := os.Symlink(stored.String(), filepath.Join(dir, "sha256", link.String())); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := s.OpenFile(link); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("OpenFile() of a link error = %v, want fs.ErrNotExist", err)
	}
}
