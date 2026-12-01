package files_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"

	"github.com/nugget/shadetree/internal/files"
)

// Example stores a synthetic PDF, checking its type before it commits, then
// finds it again by its digest. A caller records the digest, such as in a
// database row, only after Commit returns, so a record never names a file
// that a crash could lose.
func Example() {
	dir, err := os.MkdirTemp("", "files-example-")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Println(err)
		}
	}()
	store, err := files.Open(dir)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() {
		if err := store.Close(); err != nil {
			fmt.Println(err)
		}
	}()

	w, err := store.Create(1 << 20)
	if err != nil {
		fmt.Println(err)
		return
	}
	// Close removes the file unless it was committed, so it is deferred
	// as soon as the Writer exists.
	defer func() {
		if err := w.Close(); err != nil {
			fmt.Println(err)
		}
	}()
	if _, err := io.Copy(w, strings.NewReader("%PDF-1.4\n%synthetic\n%%EOF\n")); err != nil {
		fmt.Println(err)
		return
	}
	if kind := http.DetectContentType(w.Head()); kind != "application/pdf" {
		fmt.Println("not a PDF:", kind)
		return
	}
	digest, err := w.Commit()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(digest)

	size, err := store.Size(digest)
	fmt.Println(size, err)
	_, err = store.Size(files.Digest{})
	fmt.Println(errors.Is(err, fs.ErrNotExist))
	// Output:
	// 43d226fc8105f9b62e6fb8a4eb17a15c57ca63c3c25acf36fca3041c19a15635
	// 26 <nil>
	// true
}
