package document_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// Example takes in a synthetic scan as intake does: it stores the bytes
// through a Writer capped at MaxBytes, sniffs their first bytes before it
// commits, and only then measures the File that a store records. Its JSON
// is part of what a change event holds: digests, never text or names.
func Example() {
	dir, err := os.MkdirTemp("", "document-example-")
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

	w, err := store.Create(document.MaxBytes)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() {
		if err := w.Close(); err != nil {
			fmt.Println(err)
		}
	}()
	if _, err := io.WriteString(w, "%PDF-1.4\n%synthetic\n%%EOF\n"); err != nil {
		fmt.Println(err)
		return
	}
	contentType, ok := document.Sniff(w.Head())
	if !ok {
		fmt.Println("intake does not take", contentType)
		return
	}
	digest, err := w.Commit()
	if err != nil {
		fmt.Println(err)
		return
	}

	file := document.File{SHA256: digest, ContentType: contentType, ByteSize: w.Size()}
	fmt.Println(file.Check())
	out, err := json.Marshal(file)
	fmt.Println(string(out), err)
	// Output:
	// <nil>
	// {"file_sha256":"43d226fc8105f9b62e6fb8a4eb17a15c57ca63c3c25acf36fca3041c19a15635","content_type":"application/pdf","byte_size":26,"text_sha256":null} <nil>
}

// ExampleSniff shows that intake takes a file by what its first bytes are,
// whatever its source calls it: a PDF only when %PDF- comes first.
func ExampleSniff() {
	for _, head := range []string{"%PDF-1.4\n", "\n%PDF-1.4\n", "GIF89a"} {
		fmt.Println(document.Sniff([]byte(head)))
	}
	// Output:
	// application/pdf true
	// text/plain; charset=utf-8 false
	// image/gif false
}
