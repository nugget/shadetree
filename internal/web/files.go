package web

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"time"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// transferTimeout is how long a file may take to reach the browser: as
// long as an upload or download through the API gets, since a 64 MiB scan
// can't cross a slow link in serve's 30-second write timeout.
const transferTimeout = 5 * time.Minute

// file serves a stored file's bytes, for an attachment's page to show. A
// PDF, JPEG, or PNG goes out as its own type, so the browser shows it;
// anything else the store holds, such as a document's OCR text, goes out
// as a download. The response carries no Content-Security-Policy, which
// would stop a browser's PDF viewer: the bytes are a scan or a photo, not
// a page of Shadetree's.
func (a *app) file(w http.ResponseWriter, r *http.Request) {
	d, err := files.ParseDigest(r.PathValue("sha256"))
	if err != nil || a.opts.Files == nil {
		a.notFound(w, r, "file")
		return
	}
	file, err := a.opts.Files.OpenFile(d)
	if errors.Is(err, fs.ErrNotExist) {
		a.notFound(w, r, "file")
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			a.logger.WarnContext(r.Context(), "page cleanup failed", "path", r.URL.Path, "error", err)
		}
	}()
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(transferTimeout)); err != nil &&
		!errors.Is(err, http.ErrNotSupported) {
		a.serverError(w, r, err)
		return
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		a.serverError(w, r, err)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		a.serverError(w, r, err)
		return
	}
	header := w.Header()
	header.Del("Content-Security-Policy")
	contentType, ok := document.Sniff(head[:n])
	if !ok {
		contentType = "application/octet-stream"
		header.Set("Content-Disposition", "attachment")
	}
	header.Set("Content-Type", string(contentType))
	header.Set("ETag", `"`+d.String()+`"`)
	http.ServeContent(w, r, "", time.Time{}, file)
}
