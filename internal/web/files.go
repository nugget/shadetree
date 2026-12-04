package web

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"time"

	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/site"
)

// transferTimeout is how long a file may take to reach the browser: as
// long as an upload or download through the API gets, since a 64 MiB scan
// can't cross a slow link in serve's 30-second write timeout.
const transferTimeout = 5 * time.Minute

// file serves a stored file's bytes, for an attachment's page to show.
func (a *app) file(w http.ResponseWriter, r *http.Request) {
	d, err := files.ParseDigest(r.PathValue("sha256"))
	if err != nil || a.opts.Files == nil {
		a.notFound(w, r, "file")
		return
	}
	a.sendFile(w, r, d, false)
}

// logo serves the site's logo to anyone, since the sign-in page shows it.
func (a *app) logo(w http.ResponseWriter, r *http.Request) {
	d := settingsFrom(r.Context()).LogoSHA256
	if d == nil || a.opts.Files == nil {
		a.notFound(w, r, "logo")
		return
	}
	a.sendFile(w, r, *d, true)
}

// sendFile answers with stored file d's bytes, or a 404 page when the
// store lacks it.
//
// An attachment's file, a PDF, JPEG, or PNG, goes out as its own type, so
// the browser shows it; anything else the store holds, such as a
// document's OCR text, goes out as a download. Its response carries no
// Content-Security-Policy, which would stop a browser's PDF viewer: the
// bytes are a scan or a photo, not a page of Shadetree's.
//
// The logo is public, so only a PNG or JPEG goes out, and anything else
// the settings might name gets the 404. It keeps the pages' policy, and
// may be cached as long as the browser checks it against its ETag, so a
// new logo shows on the next page.
func (a *app) sendFile(w http.ResponseWriter, r *http.Request, d files.Digest, logo bool) {
	what := "file"
	if logo {
		what = "logo"
	}
	file, err := a.opts.Files.OpenFile(d)
	if errors.Is(err, fs.ErrNotExist) {
		a.notFound(w, r, what)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	defer func() { a.cleanup(r, file.Close()) }()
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
	contentType, ok := document.Sniff(head[:n])
	if logo && (!ok || !site.LogoType(contentType)) {
		a.notFound(w, r, what)
		return
	}
	header := w.Header()
	if logo {
		header.Set("Cache-Control", "no-cache")
	} else {
		header.Del("Content-Security-Policy")
	}
	if !ok {
		contentType = "application/octet-stream"
		header.Set("Content-Disposition", "attachment")
	}
	header.Set("Content-Type", string(contentType))
	header.Set("ETag", `"`+d.String()+`"`)
	http.ServeContent(w, r, "", time.Time{}, file)
}

// cleanup logs a failure to release what a request used, such as an open
// file, which comes too late to change the response.
func (a *app) cleanup(r *http.Request, err error) {
	if err != nil {
		a.logger.WarnContext(r.Context(), "page cleanup failed", "path", r.URL.Path, "error", err)
	}
}
