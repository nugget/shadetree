package files_test

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/files"
)

// openStore opens a store in a new temporary directory and closes it when
// the test ends. It returns the store and its directory.
func openStore(t *testing.T) (*files.Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := files.Open(dir)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return s, dir
}

// names returns the sorted names in dir.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var list []string
	for _, entry := range entries {
		list = append(list, entry.Name())
	}
	return list
}

// mode returns the permission bits of path.
func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Mode().Perm()
}

// unwritable makes dir, an empty directory, read-only. The test can still
// remove it, since removing an empty directory takes only its parent's
// write access. Root writes past permissions, so the test is skipped when it
// runs as root.
func unwritable(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can write to any directory")
	}
	if err := os.Chmod(dir, 0o400); err != nil {
		t.Fatalf("chmod %s: %v", dir, err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestOpen(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// setup prepares a temporary directory and returns the path to
		// open, which it may have made inside it.
		setup   func(t *testing.T, dir string) string
		wantErr string
	}{
		{name: "an empty directory", setup: func(_ *testing.T, dir string) string { return dir }},
		{name: "an existing store", setup: func(t *testing.T, dir string) string {
			mkdir(t, filepath.Join(dir, "sha256"))
			mkdir(t, filepath.Join(dir, "tmp"))
			return dir
		}},
		{name: "a missing directory", wantErr: "no such file or directory",
			setup: func(_ *testing.T, dir string) string { return filepath.Join(dir, "missing") }},
		{name: "a regular file", wantErr: "not a directory", setup: func(t *testing.T, dir string) string {
			path := filepath.Join(dir, "file")
			writeFile(t, path, nil)
			return path
		}},
		{name: "a directory it can't write", wantErr: "permission denied", setup: func(t *testing.T, dir string) string {
			unwritable(t, dir)
			return dir
		}},
		{name: "a tmp it can't write", wantErr: "probe", setup: func(t *testing.T, dir string) string {
			mkdir(t, filepath.Join(dir, "sha256"))
			mkdir(t, filepath.Join(dir, "tmp"))
			unwritable(t, filepath.Join(dir, "tmp"))
			return dir
		}},
		// A sha256/ that root made, as a restore by hand can leave it, would
		// otherwise pass the check and refuse every commit.
		{name: "a sha256 it can't write", wantErr: "move a probe file into sha256/", setup: func(t *testing.T, dir string) string {
			mkdir(t, filepath.Join(dir, "sha256"))
			mkdir(t, filepath.Join(dir, "tmp"))
			unwritable(t, filepath.Join(dir, "sha256"))
			return dir
		}},
		{name: "a file named sha256", wantErr: "sha256 is not a directory", setup: func(t *testing.T, dir string) string {
			writeFile(t, filepath.Join(dir, "sha256"), nil)
			return dir
		}},
		{name: "a tmp that links to a directory", wantErr: "tmp is not a directory", setup: func(t *testing.T, dir string) string {
			mkdir(t, filepath.Join(dir, "elsewhere"))
			if err := os.Symlink("elsewhere", filepath.Join(dir, "tmp")); err != nil {
				t.Fatalf("symlink: %v", err)
			}
			return dir
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := test.setup(t, dir)
			s, err := files.Open(path)
			if test.wantErr != "" {
				if err == nil {
					if closeErr := s.Close(); closeErr != nil {
						t.Errorf("Close() error = %v", closeErr)
					}
					t.Fatalf("Open() succeeded, want an error mentioning %q", test.wantErr)
				}
				if !strings.Contains(err.Error(), test.wantErr) || strings.Contains(err.Error(), dir) {
					t.Fatalf("Open() error = %q, want one mentioning %q and not the directory", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatalf("Close() error = %v", err)
			}
			for _, sub := range []string{"sha256", "tmp"} {
				if got := mode(t, filepath.Join(path, sub)); got != 0o750 {
					t.Errorf("%s/ has mode %v, want 0750", sub, got)
				}
			}
			for _, sub := range []string{"sha256", "tmp"} {
				if left := names(t, filepath.Join(path, sub)); len(left) != 0 {
					t.Errorf("%s/ holds %q after Open, want its probe removed", sub, left)
				}
			}
		})
	}
}

func TestSize(t *testing.T) {
	t.Parallel()
	s, dir := openStore(t)
	stored := commit(t, s, pdf)
	if size, err := s.Size(stored); err != nil || size != int64(len(pdf)) {
		t.Fatalf("Size() of a stored file = %d, %v; want %d", size, err, len(pdf))
	}

	missing := files.Digest(sha256.Sum256([]byte("never stored")))
	if _, err := s.Size(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Size() of a missing file error = %v, want fs.ErrNotExist", err)
	}
	directory := files.Digest(sha256.Sum256([]byte("a directory")))
	mkdir(t, filepath.Join(dir, "sha256", directory.String()))
	if _, err := s.Size(directory); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Size() of a directory error = %v, want fs.ErrNotExist", err)
	}
	// The link points at a real stored file, so following it would succeed.
	link := files.Digest(sha256.Sum256([]byte("a link")))
	if err := os.Symlink(stored.String(), filepath.Join(dir, "sha256", link.String())); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := s.Size(link); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Size() of a link error = %v, want fs.ErrNotExist", err)
	}
}

func TestRemoveStale(t *testing.T) {
	t.Parallel()
	s, dir := openStore(t)
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	stored := commit(t, s, []byte("kept"))
	// Each file is written, then given its modification time.
	cases := []struct {
		path     string
		modified time.Time
		kept     bool
	}{
		{path: filepath.Join("tmp", rand.Text()), modified: old},
		{path: filepath.Join("tmp", rand.Text()), modified: now, kept: true},
		// Not a name the store makes, so not the store's to remove.
		{path: filepath.Join("tmp", "notes.txt"), modified: old, kept: true},
		{path: filepath.Join("tmp", strings.ToLower(rand.Text())), modified: old, kept: true},
		{path: filepath.Join("sha256", stored.String()), modified: old, kept: true},
	}
	for _, file := range cases {
		path := filepath.Join(dir, file.path)
		if file.path != filepath.Join("sha256", stored.String()) {
			writeFile(t, path, []byte("synthetic"))
		}
		if err := os.Chtimes(path, file.modified, file.modified); err != nil {
			t.Fatalf("chtimes %s: %v", file.path, err)
		}
	}
	// A directory with the store's kind of name is not a file to remove.
	staleDir := filepath.Join(dir, "tmp", rand.Text())
	mkdir(t, staleDir)
	if err := os.Chtimes(staleDir, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	removed, err := s.RemoveStale(now.Add(-24 * time.Hour))
	if err != nil || removed != 1 {
		t.Fatalf("RemoveStale() = %d, %v; want 1", removed, err)
	}
	for _, file := range cases {
		_, err := os.Lstat(filepath.Join(dir, file.path))
		if kept := err == nil; kept != file.kept {
			t.Errorf("%s modified %v: kept = %t, want %t (%v)", file.path, file.modified.Round(time.Hour), kept, file.kept, err)
		}
	}
	if _, err := os.Lstat(staleDir); err != nil {
		t.Errorf("RemoveStale() removed a directory: %v", err)
	}
	if removed, err := s.RemoveStale(now.Add(-24 * time.Hour)); err != nil || removed != 0 {
		t.Errorf("RemoveStale() again = %d, %v; want 0", removed, err)
	}
	if got := names(t, filepath.Join(dir, "sha256")); !slices.Equal(got, []string{stored.String()}) {
		t.Errorf("sha256/ holds %q, want only the stored file", got)
	}
}
