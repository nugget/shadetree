package files

import "os"

// Reader reads one stored file, which [Store.OpenFile] opens, so the file
// can be sent to a client or sniffed for its type. Its errors name the file
// by its path inside the store, as the package's errors do. A Reader
// belongs to one goroutine. Close it when done.
type Reader struct {
	file *os.File
	name string
	size int64
}

// OpenFile opens stored file d for reading. It returns an error wrapping
// [fs.ErrNotExist] when no regular file has that name: a link is refused
// rather than followed, as [Store.Size] refuses one. It doesn't hash the
// file, since its name proves its bytes, and the nightly backup checks
// that every stored file still hashes to its name.
func (s *Store) OpenFile(d Digest) (*Reader, error) {
	size, err := s.Size(d)
	if err != nil {
		return nil, err
	}
	name := storedName(d)
	file, err := s.root.Open(name)
	if err != nil {
		return nil, err
	}
	return &Reader{file: file, name: name, size: size}, nil
}

// Read reads from the file, as [os.File.Read] does, and returns io.EOF
// itself at the end.
func (r *Reader) Read(p []byte) (int, error) {
	n, err := r.file.Read(p)
	return n, inStore(err, r.name)
}

// Seek sets where the next Read starts, as [os.File.Seek] does, so that a
// client can be sent part of the file.
func (r *Reader) Seek(offset int64, whence int) (int64, error) {
	n, err := r.file.Seek(offset, whence)
	return n, inStore(err, r.name)
}

// Size returns the file's size in bytes.
func (r *Reader) Size() int64 { return r.size }

// Close closes the file.
func (r *Reader) Close() error { return inStore(r.file.Close(), r.name) }
