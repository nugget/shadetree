package files_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nugget/shadetree/internal/files"
)

// pdf is a synthetic PDF's bytes.
var pdf = []byte("%PDF-1.4\n%synthetic\n%%EOF\n")

// commit stores content in s, failing the test if it can't.
func commit(t *testing.T, s *files.Store, content []byte) files.Digest {
	t.Helper()
	w, err := s.Create(int64(len(content)))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatalf("Write() error = %v", errors.Join(err, w.Close()))
	}
	d, err := w.Commit()
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatalf("Commit() and Close() error = %v", err)
	}
	return d
}

// readStored returns the bytes stored under d in the store at dir.
func readStored(t *testing.T, dir string, d files.Digest) []byte {
	t.Helper()
	content, err := fs.ReadFile(os.DirFS(dir), "sha256/"+d.String())
	if err != nil {
		t.Fatalf("read the stored file: %v", err)
	}
	return content
}

func TestCommit(t *testing.T) {
	t.Parallel()
	large := bytes.Repeat([]byte("0123456789abcdef"), 100)
	tests := []struct {
		name   string
		chunks [][]byte
		limit  int64
	}{
		{name: "a small file", chunks: [][]byte{pdf}, limit: 1 << 20},
		{name: "a file at its limit", chunks: [][]byte{pdf}, limit: int64(len(pdf))},
		{name: "an empty file", limit: 0},
		{name: "a file in pieces", chunks: [][]byte{pdf[:3], nil, pdf[3:9], pdf[9:]}, limit: int64(len(pdf))},
		{name: "a file longer than its head", chunks: [][]byte{large[:500], large[500:]}, limit: int64(len(large))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s, dir := openStore(t)
			content := bytes.Join(test.chunks, nil)
			w, err := s.Create(test.limit)
			if err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			temp := names(t, filepath.Join(dir, "tmp"))
			if len(temp) != 1 || mode(t, filepath.Join(dir, "tmp", temp[0])) != 0o640 {
				t.Fatalf("tmp/ holds %q, want one file with mode 0640", temp)
			}
			for _, chunk := range test.chunks {
				if n, err := w.Write(chunk); n != len(chunk) || err != nil {
					t.Fatalf("Write() = %d, %v; want %d", n, err, len(chunk))
				}
			}
			want := files.Digest(sha256.Sum256(content))
			head := w.Head()
			if w.Size() != int64(len(content)) || w.Digest() != want || !bytes.Equal(head, content[:min(len(content), 512)]) {
				t.Fatalf("before Commit: Size() = %d, Digest() = %s, Head() = %q; want %d, %s, and the first 512 bytes at most",
					w.Size(), w.Digest(), head, len(content), want)
			}
			if len(head) > 0 {
				head[0] ^= 0xff
				if !bytes.Equal(w.Head(), content[:len(head)]) {
					t.Error("changing what Head() returned changed the Writer's head")
				}
			}
			if names(t, filepath.Join(dir, "sha256")) != nil {
				t.Fatal("a file was stored before Commit")
			}

			d, err := w.Commit()
			if err != nil || d != want {
				t.Fatalf("Commit() = %s, %v; want %s", d, err, want)
			}
			if got := readStored(t, dir, d); !bytes.Equal(got, content) {
				t.Errorf("sha256/%s holds %q, want %q", d, got, content)
			}
			if got := mode(t, filepath.Join(dir, "sha256", d.String())); got != 0o640 {
				t.Errorf("the stored file has mode %v, want 0640", got)
			}
			if left := names(t, filepath.Join(dir, "tmp")); left != nil {
				t.Errorf("tmp/ holds %q after Commit, want nothing", left)
			}
			for range 2 {
				if err := w.Close(); err != nil {
					t.Errorf("Close() after Commit error = %v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "sha256", d.String())); err != nil {
				t.Errorf("Close() after Commit disturbed the stored file: %v", err)
			}
			if _, err := w.Write([]byte("more")); !errors.Is(err, fs.ErrClosed) {
				t.Errorf("Write() after Commit error = %v, want fs.ErrClosed", err)
			}
			if _, err := w.Commit(); !errors.Is(err, fs.ErrClosed) {
				t.Errorf("Commit() again error = %v, want fs.ErrClosed", err)
			}
		})
	}
}

func TestCloseWithoutCommit(t *testing.T) {
	t.Parallel()
	s, dir := openStore(t)
	w, err := s.Create(1 << 20)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := w.Write(pdf); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	for range 2 {
		if err := w.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	}
	if left := names(t, filepath.Join(dir, "tmp")); left != nil {
		t.Errorf("tmp/ holds %q after Close, want nothing", left)
	}
	if stored := names(t, filepath.Join(dir, "sha256")); stored != nil {
		t.Errorf("sha256/ holds %q without a Commit", stored)
	}
	if _, err := w.Write(pdf); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("Write() after Close error = %v, want fs.ErrClosed", err)
	}
	if _, err := w.Commit(); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("Commit() after Close error = %v, want fs.ErrClosed", err)
	}
}

func TestWritePastLimit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		limit  int64
		chunks []string
		// size is the bytes written before the write that fails.
		size int64
	}{
		{name: "one write over the limit", limit: 4, chunks: []string{"hello"}},
		{name: "a second write over the limit", limit: 4, chunks: []string{"he", "llo"}, size: 2},
		{name: "a byte over a limit of 0", limit: 0, chunks: []string{"x"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s, dir := openStore(t)
			w, err := s.Create(test.limit)
			if err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			var n int
			for _, chunk := range test.chunks {
				if n, err = w.Write([]byte(chunk)); err != nil {
					break
				}
			}
			if n != 0 || !errors.Is(err, files.ErrTooLarge) || w.Size() != test.size {
				t.Fatalf("Write() = %d, %v with Size() %d; want 0, ErrTooLarge with %d", n, err, w.Size(), test.size)
			}
			if _, err := w.Write(nil); !errors.Is(err, files.ErrTooLarge) {
				t.Errorf("Write() after ErrTooLarge error = %v, want ErrTooLarge again", err)
			}
			if _, err := w.Commit(); !errors.Is(err, files.ErrTooLarge) {
				t.Errorf("Commit() after ErrTooLarge error = %v, want ErrTooLarge", err)
			}
			if err := w.Close(); err != nil {
				t.Fatalf("Close() error = %v", err)
			}
			if left := slices.Concat(names(t, filepath.Join(dir, "tmp")), names(t, filepath.Join(dir, "sha256"))); left != nil {
				t.Errorf("the store holds %q after Close, want nothing", left)
			}
		})
	}
}

func TestCreateRefusesANegativeLimit(t *testing.T) {
	t.Parallel()
	s, dir := openStore(t)
	if w, err := s.Create(-1); err == nil {
		t.Errorf("Create(-1) succeeded, want an error")
		if err := w.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}
	if left := names(t, filepath.Join(dir, "tmp")); left != nil {
		t.Errorf("tmp/ holds %q after a refused Create, want nothing", left)
	}
}

// TestFailedCommit makes Commit's rename fail, with a directory where the
// file would go, and checks that the Writer can't commit again and that
// Close removes its file.
func TestFailedCommit(t *testing.T) {
	t.Parallel()
	s, dir := openStore(t)
	mkdir(t, filepath.Join(dir, "sha256", files.Digest(sha256.Sum256(pdf)).String()))
	w, err := s.Create(int64(len(pdf)))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := w.Write(pdf); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	_, err = w.Commit()
	if err == nil || strings.Contains(err.Error(), dir) {
		t.Fatalf("Commit() onto a directory error = %v, want one that doesn't name the store's directory", err)
	}
	if _, again := w.Commit(); !errors.Is(again, err) {
		t.Errorf("Commit() again error = %v, want the first failure, %v", again, err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if left := names(t, filepath.Join(dir, "tmp")); left != nil {
		t.Errorf("tmp/ holds %q after a failed Commit and Close, want nothing", left)
	}
}

// TestCommitSameBytes commits one file several times, one commit after
// another and all at once. Each commit succeeds, and one file remains.
func TestCommitSameBytes(t *testing.T) {
	t.Parallel()
	for _, concurrent := range []bool{false, true} {
		name := "one after another"
		if concurrent {
			name = "concurrently"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, dir := openStore(t)
			const writers = 8
			digests := make(chan files.Digest, writers)
			store := func() {
				// commit can't fail the test from another goroutine, so
				// this repeats its steps and reports through the channel.
				w, err := s.Create(int64(len(pdf)))
				if err != nil {
					t.Errorf("Create() error = %v", err)
					return
				}
				_, err = w.Write(pdf)
				var d files.Digest
				if err == nil {
					d, err = w.Commit()
				}
				if err := errors.Join(err, w.Close()); err != nil {
					t.Errorf("store the file: %v", err)
					return
				}
				digests <- d
			}
			var wg sync.WaitGroup
			for range writers {
				if concurrent {
					wg.Go(store)
				} else {
					store()
				}
			}
			wg.Wait()
			close(digests)
			want := files.Digest(sha256.Sum256(pdf))
			count := 0
			for d := range digests {
				count++
				if d != want {
					t.Errorf("Commit() = %s, want %s", d, want)
				}
			}
			if count != writers {
				t.Errorf("%d of %d commits succeeded", count, writers)
			}
			if got := names(t, filepath.Join(dir, "sha256")); !slices.Equal(got, []string{want.String()}) {
				t.Errorf("sha256/ holds %q, want one file", got)
			}
			if left := names(t, filepath.Join(dir, "tmp")); left != nil {
				t.Errorf("tmp/ holds %q, want nothing", left)
			}
		})
	}
}

// TestCommitRepairsADamagedFile commits a file again over a copy of it that
// was changed or cut short, and checks that the right bytes are back.
func TestCommitRepairsADamagedFile(t *testing.T) {
	t.Parallel()
	for _, damage := range []string{"changed", "truncated"} {
		t.Run(damage, func(t *testing.T) {
			t.Parallel()
			s, dir := openStore(t)
			d := commit(t, s, pdf)
			damaged := []byte("%PDF-1.4\n%tampered\n%%EOF\n")
			if damage == "truncated" {
				damaged = pdf[:5]
			}
			// The file exists, so it keeps its own mode.
			if err := os.WriteFile(filepath.Join(dir, "sha256", d.String()), damaged, 0o600); err != nil {
				t.Fatalf("damage the stored file: %v", err)
			}
			if again := commit(t, s, pdf); again != d {
				t.Fatalf("Commit() = %s, want %s", again, d)
			}
			if got := readStored(t, dir, d); !bytes.Equal(got, pdf) {
				t.Errorf("after the second Commit, the file holds %q, want %q", got, pdf)
			}
			if size, err := s.Size(d); err != nil || size != int64(len(pdf)) {
				t.Errorf("Size() = %d, %v; want %d", size, err, len(pdf))
			}
		})
	}
}
