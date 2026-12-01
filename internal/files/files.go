// Package files keeps whole files on a data volume, each named by the
// SHA-256 of its bytes, so a file is stored once however often it arrives,
// and its name proves its content. A file is synced and renamed into place
// before anything may name it, and is never changed or deleted. Every path
// goes through [os.Root]. One process writes a store at a time.
//
// Errors name a file by its path inside the store, such as sha256/<digest>,
// and never by the store's directory, which the caller knows and names as
// it likes, such as by the setting that holds it.
//
// # Layout
//
// A store is a directory that holds two others, which [Open] creates:
//
//	sha256/<digest>  a stored file, named by its digest's 64 hex digits
//	tmp/<random>     a file being written, which only its Writer knows
//
// The directories and files that a store creates get modes 0750 and 0640
// whatever the process's umask, so a member of the store's group, such as a
// backup service, can read every stored file and change none.
package files

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// The store's two directories, and the modes of what the store creates.
const (
	storedDir = "sha256"
	tempDir   = "tmp"
	dirMode   = 0o750
	fileMode  = 0o640
)

// Store is a file store opened by [Open]. Its methods are safe for
// concurrent use. Close it once its Writers are closed.
type Store struct {
	root *os.Root
}

// Open opens the store in dir, an existing directory that the store has to
// itself. It creates sha256/ and tmp/ in dir when they are missing, and
// proves that it can commit a file by storing a probe file the way
// [Writer.Commit] stores every file, then removing it. So a store that can't
// commit fails here, at start, and not at its first file: a directory the
// process can't write or read, a tmp/ on another filesystem from sha256/, or
// a volume that refuses to sync. A sha256/ or tmp/ that is anything but a
// directory is an error, a link to one included.
func Open(dir string) (*Store, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
			err = pathErr.Err
		}
		return nil, fmt.Errorf("open the store's directory: %w", err)
	}
	s := &Store{root: root}
	if err := s.prepare(); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// prepare makes the store's layout and probes it, as [Open] describes. A
// directory it creates is synced into dir, so a file later committed into
// it can't be lost with its directory.
func (s *Store) prepare() error {
	created := false
	for _, name := range []string{storedDir, tempDir} {
		made, err := s.mkdir(name)
		if err != nil {
			return err
		}
		created = created || made
	}
	if created {
		if err := s.syncDir("."); err != nil {
			return err
		}
	}
	return s.probe()
}

// probePayload is what the startup probe writes, so that writing and
// syncing a file's bytes are tested along with the directories.
var probePayload = []byte("shadetree file store probe\n")

// probe stores a probe file the way [Writer.Commit] stores every file: it
// writes and syncs the file in tmp/, renames it into sha256/, and syncs
// sha256/. Then it removes the probe. The probe keeps its base32 name in
// sha256/, which no digest can have, so one that a crash leaves there is
// never read as a stored file. Whatever step fails, the probe is removed
// from wherever it is.
func (s *Store) probe() error {
	file, name, err := s.createTemp()
	if err != nil {
		return fmt.Errorf("write a probe file: %w", err)
	}
	_, err = file.Write(probePayload)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(inStore(err, name), inStore(file.Close(), name)); err != nil {
		return errors.Join(fmt.Errorf("write a probe file: %w", err), s.root.Remove(name))
	}
	stored := filepath.Join(storedDir, filepath.Base(name))
	if err := s.root.Rename(name, stored); err != nil {
		return errors.Join(fmt.Errorf("move a probe file into %s/: %w", storedDir, err), s.root.Remove(name))
	}
	if err := s.syncDir(storedDir); err != nil {
		return errors.Join(fmt.Errorf("sync %s/ after moving a probe file into it: %w", storedDir, err), s.root.Remove(stored))
	}
	if err := s.root.Remove(stored); err != nil {
		return fmt.Errorf("remove a probe file: %w", err)
	}
	return nil
}

// mkdir creates directory name with [dirMode], and reports whether it did.
// It sets the mode again once the directory exists, since the umask may
// have cleared bits that Mkdir was given. It keeps an existing directory as
// it is.
func (s *Store) mkdir(name string) (bool, error) {
	err := s.root.Mkdir(name, dirMode)
	if err == nil {
		return true, s.root.Chmod(name, dirMode)
	}
	if !errors.Is(err, fs.ErrExist) {
		return false, err
	}
	info, err := s.root.Lstat(name)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s is not a directory", name)
	}
	return false, nil
}

// Close releases the store's directory. The files it holds stay as they are.
func (s *Store) Close() error {
	return inStore(s.root.Close(), ".")
}

// Size returns the size of stored file d, or an error wrapping
// [fs.ErrNotExist] when no regular file has that name. A link is refused
// rather than followed, since only a file that the store committed can
// stand for d.
func (s *Store) Size(d Digest) (int64, error) {
	name := storedName(d)
	info, err := s.root.Lstat(name)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%s is not a regular file: %w", name, fs.ErrNotExist)
	}
	return info.Size(), nil
}

// RemoveStale removes the files in tmp/ last modified before cutoff and
// returns how many it removed. The age spares a file another process may
// still be writing. It removes only names that [Store.Create] could have
// made, so a store opened on a directory that already had a tmp/ of its own
// never deletes a file the store did not write. It never touches sha256/.
func (s *Store) RemoveStale(cutoff time.Time) (int, error) {
	dir, err := s.root.Open(tempDir)
	if err != nil {
		return 0, err
	}
	entries, err := dir.ReadDir(-1)
	if err := errors.Join(inStore(err, tempDir), inStore(dir.Close(), tempDir)); err != nil {
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		if !isTempName(entry.Name()) {
			continue
		}
		name := filepath.Join(tempDir, entry.Name())
		info, err := s.root.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// Committed or removed since the listing.
			continue
		case err != nil:
			return removed, err
		case !info.Mode().IsRegular() || !info.ModTime().Before(cutoff):
			continue
		}
		err = s.root.Remove(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return removed, err
		default:
			removed++
		}
	}
	return removed, nil
}

// createTemp creates an empty file in tmp/ under a new random name and opens
// it for writing. The mode is set on the open file too, since the umask
// would otherwise decide whether the store's group can read it.
func (s *Store) createTemp() (*os.File, string, error) {
	name := filepath.Join(tempDir, rand.Text())
	file, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return nil, "", err
	}
	if err := file.Chmod(fileMode); err != nil {
		return nil, "", errors.Join(inStore(err, name), inStore(file.Close(), name), s.root.Remove(name))
	}
	return file, name, nil
}

// syncDir flushes directory name's entries to disk, so that a file renamed
// or a directory created in it survives a power loss.
func (s *Store) syncDir(name string) error {
	dir, err := s.root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(inStore(dir.Sync(), name), inStore(dir.Close(), name))
}

// storedName is where the store keeps the file whose digest is d.
func storedName(d Digest) string { return filepath.Join(storedDir, d.String()) }

// minTempName is the shortest name that crypto/rand.Text returns: 128 bits,
// five to a character. A later Go may return longer names, never shorter.
const minTempName = 26

// isTempName reports whether name has the form of the names that
// [Store.createTemp] makes: text from crypto/rand.Text, in the RFC 4648
// base32 alphabet.
func isTempName(name string) bool {
	if len(name) < minTempName {
		return false
	}
	for i := range len(name) {
		if c := name[i]; (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return false
		}
	}
	return true
}

// inStore rewrites err, from a file or directory that the store opened, to
// name it by name, its path inside the store. An *os.File from [os.Root]
// carries the store's directory in its name, which the package's errors
// never repeat. A nil err stays nil.
func inStore(err error, name string) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return &fs.PathError{Op: pathErr.Op, Path: name, Err: pathErr.Err}
	}
	return err
}
