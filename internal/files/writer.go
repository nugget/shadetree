package files

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
)

// ErrTooLarge reports a write past a Writer's limit.
var ErrTooLarge = errors.New("file is larger than its limit")

// errDone is what a Writer returns once Commit or Close has ended it.
var errDone = fmt.Errorf("the Writer is done: %w", fs.ErrClosed)

// headSize is how much of a file [Writer.Head] keeps: all that
// http.DetectContentType reads.
const headSize = 512

// Writer writes one file into a [Store], hashing it as it goes. Nothing can
// name the file until [Writer.Commit] moves it into place, so a write that
// fails or is abandoned leaves no stored file. A Writer belongs to one
// goroutine.
type Writer struct {
	store *Store
	// name is the file's path in tmp/, which only this Writer knows.
	name  string
	file  *os.File
	limit int64
	size  int64
	hash  hash.Hash
	head  []byte
	// err is the first failure, or what ended the Writer: every later Write
	// and Commit returns it, so a file that missed some of its bytes is
	// never committed.
	err error
	// committed is set once the file has left tmp/ for sha256/, where Close
	// must leave it.
	committed bool
	closed    bool
}

// Create starts a file of at most limit bytes in tmp/. Nothing names it
// until Commit. Close the Writer when done with it, even after Commit: Close
// is what removes a file that was never committed. A negative limit is an
// error.
func (s *Store) Create(limit int64) (*Writer, error) {
	if limit < 0 {
		return nil, fmt.Errorf("limit %d must not be negative", limit)
	}
	file, name, err := s.createTemp()
	if err != nil {
		return nil, err
	}
	return &Writer{store: s, name: name, file: file, limit: limit, hash: sha256.New()}, nil
}

// Write appends p to the file, hashing it as it goes. A p that would take
// the file past its limit writes nothing and returns [ErrTooLarge]. After
// any error, and after Commit or Close, every Write returns an error and
// changes nothing.
func (w *Writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if int64(len(p)) > w.limit-w.size {
		w.err = ErrTooLarge
		return 0, w.err
	}
	n, err := w.file.Write(p)
	w.hash.Write(p[:n])
	w.size += int64(n)
	if len(w.head) < headSize {
		w.head = append(w.head, p[:min(n, headSize-len(w.head))]...)
	}
	if err != nil {
		w.err = inStore(err, w.name)
		return n, w.err
	}
	return n, nil
}

// Size returns how many bytes have been written.
func (w *Writer) Size() int64 { return w.size }

// Head returns a copy of the file's first bytes, at most 512, so the caller
// can check the file's type before it commits.
func (w *Writer) Head() []byte { return append([]byte(nil), w.head...) }

// Digest returns the SHA-256 of the bytes written so far: the name the file
// takes when it commits.
func (w *Writer) Digest() Digest {
	var d Digest
	copy(d[:], w.hash.Sum(nil))
	return d
}

// Commit syncs the file, renames it to sha256/<digest>, replacing any file
// of that name, and syncs sha256/. Only once it returns may anything name
// the file, such as a database row, because only then does the file survive
// a crash. Replacing a file of the same name is safe, since the name fixes
// the bytes, and it repairs a damaged copy. A Writer commits at most once.
// When Commit fails, nothing may name the file, and Close removes it, unless
// the failure came after the rename: then the file stays in sha256/, where
// a file that nothing names is harmless.
func (w *Writer) Commit() (Digest, error) {
	if w.err != nil {
		return Digest{}, w.err
	}
	d, err := w.commit()
	if err != nil {
		w.err = err
		return Digest{}, err
	}
	w.err = errDone
	return d, nil
}

// commit is Commit's work, which leaves the file to Close whenever it fails
// before the rename.
func (w *Writer) commit() (Digest, error) {
	if err := w.file.Sync(); err != nil {
		return Digest{}, inStore(err, w.name)
	}
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return Digest{}, inStore(err, w.name)
	}
	d := w.Digest()
	if err := w.store.root.Rename(w.name, storedName(d)); err != nil {
		return Digest{}, err
	}
	w.committed = true
	if err := w.store.syncDir(storedDir); err != nil {
		return Digest{}, err
	}
	return d, nil
}

// Close removes the file unless Commit moved it into place, and ends the
// Writer. It is safe to defer, and to call more than once: only the first
// call does anything.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if w.err == nil {
		w.err = errDone
	}
	var errs []error
	if w.file != nil {
		errs = append(errs, inStore(w.file.Close(), w.name))
		w.file = nil
	}
	if !w.committed {
		errs = append(errs, w.store.root.Remove(w.name))
	}
	return errors.Join(errs...)
}
