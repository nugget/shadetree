// Package attachments serves the files Shadetree stores and the attachments
// that put them on records: a scanned invoice on its work record, a title
// on its vehicle, a photo of a repair. A client stores a file first, which
// answers with the file's digest, and then attaches that file to each
// record it belongs to. A file is stored once however often it arrives, so
// a scan that holds two invoices goes up once and onto two work records.
//
// The attachment routes speak [attachment.Attachment] and
// [attachment.Fields] as the other resources speak theirs: a write states
// the whole attachment, and deleting one only hides it. Files are never
// deleted. An upload's body is the file itself, of at most
// [attachment.MaxBytes], and Shadetree reads its type from its first bytes,
// whatever the request calls it, so it takes PDF, JPEG, and PNG files
// alone.
//
// Without a file store, which serve opens only when SHADETREE_DATA_DIR is
// set, the routes that store, send, or attach a file answer no_file_store,
// and the others still list, read, and delete attachments.
package attachments

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// UploadRoute stores a file. Its body is the file, so the server lets it be
// as large as [attachment.MaxBytes] rather than capping it as it caps JSON.
const UploadRoute = "POST /api/v1/files"

// transferTimeout is how long a file's bytes may take to arrive or to
// leave. The server's own deadlines suit JSON, which takes a moment, while
// a 64 MiB scan over a slow uplink takes minutes.
const transferTimeout = 5 * time.Minute

// sniffLen is how much of a file [http.DetectContentType] reads.
const sniffLen = 512

// Store is the attachment storage the routes need; store.Store provides
// it. Its errors must follow store.Store's, which
// [httpjson.Responder.Error] turns into responses.
type Store interface {
	Attachments(ctx context.Context, ownerType attachment.OwnerType, ownerID int64) ([]attachment.Attachment, error)
	Attachment(ctx context.Context, id int64) (attachment.Attachment, error)
	CreateAttachment(ctx context.Context, actor int64, f attachment.Fields, file attachment.File) (
		attachment.Attachment, error)
	ReplaceAttachment(ctx context.Context, actor, id int64, f attachment.Fields, file attachment.File) (
		attachment.Attachment, error)
	DeleteAttachment(ctx context.Context, actor, id int64) error
}

// Routes returns the routes by [http.ServeMux] pattern: [UploadRoute],
// each stored file at /api/v1/files/{sha256}, the attachments at
// /api/v1/attachments, which ?owner_type=T&owner_id=N narrows to one
// record's, and each attachment at /api/v1/attachments/{id}. They keep
// files in fileStore, which is nil when the server keeps none, answer
// through out, and act as the caller that [account.FromContext] finds in
// the request.
func Routes(s Store, fileStore *files.Store, out httpjson.Responder) map[string]http.HandlerFunc {
	h := handler{store: s, files: fileStore, out: out}
	return map[string]http.HandlerFunc{
		UploadRoute:                       h.upload,
		"GET /api/v1/files/{sha256}":      h.download,
		"GET /api/v1/attachments":         h.list,
		"POST /api/v1/attachments":        h.create,
		"GET /api/v1/attachments/{id}":    h.get,
		"PUT /api/v1/attachments/{id}":    h.replace,
		"DELETE /api/v1/attachments/{id}": h.remove,
	}
}

type handler struct {
	store Store
	files *files.Store
	out   httpjson.Responder
}

// errUnsupported is an upload of a type that can't be attached.
var errUnsupported = errors.New("not a PDF, JPEG, or PNG file")

func (h handler) upload(w http.ResponseWriter, r *http.Request) {
	if !h.keepsFiles(w, r) || !h.allowTransfer(w, r) {
		return
	}
	stored, held, err := h.save(r)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge) || errors.Is(err, files.ErrTooLarge):
		h.out.JSON(w, r, http.StatusRequestEntityTooLarge, httpjson.ErrorBody{Error: "too_large"})
		return
	case errors.Is(err, errUnsupported):
		h.out.JSON(w, r, http.StatusUnsupportedMediaType, httpjson.ErrorBody{Error: "unsupported_media_type",
			Detail: "body: must be a PDF, JPEG, or PNG file"})
		return
	case err != nil:
		h.out.Fail(w, r, err)
		return
	}
	if held {
		h.out.JSON(w, r, http.StatusOK, stored)
		return
	}
	w.Header().Set("Location", "/api/v1/files/"+stored.FileSHA256.String())
	h.out.JSON(w, r, http.StatusCreated, stored)
}

// save copies the request's body into the file store, and returns what it
// measured and whether the store held the file already. A file that can't
// be attached is never stored.
func (h handler) save(r *http.Request) (attachment.Upload, bool, error) {
	w, err := h.files.Create(attachment.MaxBytes)
	if err != nil {
		return attachment.Upload{}, false, fmt.Errorf("start a file: %w", err)
	}
	defer func() { h.out.Cleanup(r, w.Close()) }()
	if _, err := io.Copy(w, r.Body); err != nil {
		return attachment.Upload{}, false, fmt.Errorf("receive a file: %w", err)
	}
	contentType, ok := document.Sniff(w.Head())
	if !ok {
		return attachment.Upload{}, false, errUnsupported
	}
	stored := attachment.Upload{FileSHA256: w.Digest(),
		File: attachment.File{ContentType: contentType, ByteSize: w.Size()}}
	_, err = h.files.Size(stored.FileSHA256)
	held := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return attachment.Upload{}, false, fmt.Errorf("look for a stored file: %w", err)
	}
	// A file the store holds is committed all the same: the same bytes
	// replace it, which repairs a damaged copy.
	if _, err := w.Commit(); err != nil {
		return attachment.Upload{}, false, fmt.Errorf("store a file: %w", err)
	}
	return stored, held, nil
}

func (h handler) download(w http.ResponseWriter, r *http.Request) {
	if !h.keepsFiles(w, r) {
		return
	}
	d, err := files.ParseDigest(r.PathValue("sha256"))
	if err != nil {
		h.out.NotFound(w, r)
		return
	}
	file, err := h.files.OpenFile(d)
	if errors.Is(err, fs.ErrNotExist) {
		h.out.NotFound(w, r)
		return
	}
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	defer func() { h.out.Cleanup(r, file.Close()) }()
	first, err := head(file)
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	if !h.allowTransfer(w, r) {
		return
	}
	// The store also holds files that are never attached, such as a
	// document's OCR text, which are sent as plain bytes.
	contentType, ok := document.Sniff(first)
	if !ok {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", string(contentType))
	w.Header().Set("ETag", `"`+d.String()+`"`)
	http.ServeContent(w, r, "", time.Time{}, file)
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	ownerType := attachment.OwnerType(query.Get("owner_type"))
	var ownerID int64
	if ownerType != "" || query.Has("owner_id") {
		if err := ownerType.Check(); err != nil {
			h.out.Error(w, r, err)
			return
		}
		id, ok := httpjson.ParseID(query.Get("owner_id"))
		if !ok {
			h.out.Invalid(w, r, "owner_id: must be a positive integer")
			return
		}
		ownerID = id
	}
	attachments, err := h.store.Attachments(r.Context(), ownerType, ownerID)
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, httpjson.List("attachments", attachments))
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	a, err := h.store.Attachment(r.Context(), id)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, a)
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	if !h.keepsFiles(w, r) {
		return
	}
	// Never decode into attachment.Attachment: its server-owned keys, such
	// as id, would then be accepted.
	var f attachment.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	file, err := h.measure(r, &f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	a, err := h.store.CreateAttachment(r.Context(), actor(r), f, file)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/attachments/"+strconv.FormatInt(a.ID, 10))
	h.out.JSON(w, r, http.StatusCreated, a)
}

func (h handler) replace(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	if !h.keepsFiles(w, r) {
		return
	}
	var f attachment.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	file, err := h.measure(r, &f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	a, err := h.store.ReplaceAttachment(r.Context(), actor(r), id, f, file)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, a)
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.ParseID(r.PathValue("id"))
	if !ok {
		h.out.NotFound(w, r)
		return
	}
	if err := h.store.DeleteAttachment(r.Context(), actor(r), id); err != nil {
		h.out.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// measure normalizes f, so a missing digest is reported as missing rather
// than as a file not found, and then reads the type of the stored file it
// names from its first bytes, and its size. It returns a *check.Error
// naming file_sha256 when the store holds no such file, or holds one that
// can't be attached, such as a document's OCR text.
func (h handler) measure(r *http.Request, f *attachment.Fields) (attachment.File, error) {
	if err := f.Normalize(); err != nil {
		return attachment.File{}, err
	}
	file, err := h.files.OpenFile(f.FileSHA256)
	if errors.Is(err, fs.ErrNotExist) {
		return attachment.File{}, &check.Error{Field: "file_sha256", Problem: "names no stored file; upload it first"}
	}
	if err != nil {
		return attachment.File{}, err
	}
	defer func() { h.out.Cleanup(r, file.Close()) }()
	first, err := head(file)
	if err != nil {
		return attachment.File{}, err
	}
	contentType, ok := document.Sniff(first)
	if !ok {
		return attachment.File{}, &check.Error{Field: "file_sha256", Problem: "names a file that is not a PDF, JPEG, or PNG"}
	}
	return attachment.File{ContentType: contentType, ByteSize: file.Size()}, nil
}

// head returns the first bytes of file, as many as sniffing reads, and
// leaves file at its start.
func head(file *files.Reader) ([]byte, error) {
	first := make([]byte, sniffLen)
	n, err := io.ReadFull(file, first)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return first[:n], nil
}

// keepsFiles answers no_file_store and returns false when the server keeps
// no files.
func (h handler) keepsFiles(w http.ResponseWriter, r *http.Request) bool {
	if h.files != nil {
		return true
	}
	h.out.JSON(w, r, http.StatusNotImplemented, httpjson.ErrorBody{Error: "no_file_store",
		Detail: "this server keeps no files"})
	return false
}

// allowTransfer gives the request [transferTimeout] from now to finish
// reading its body and writing its response, in place of the server's
// deadlines. A ResponseWriter that takes no deadlines, such as a test's
// recorder, has none to extend. Any other failure is answered, and
// allowTransfer then returns false.
func (h handler) allowTransfer(w http.ResponseWriter, r *http.Request) bool {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(transferTimeout)
	for _, set := range []func(time.Time) error{rc.SetReadDeadline, rc.SetWriteDeadline} {
		if err := set(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			h.out.Fail(w, r, fmt.Errorf("extend a transfer's deadline: %w", err))
			return false
		}
	}
	return true
}

// actor is the user a request acts as. The server admits no request without
// a principal, so the zero user, which records no one, never reaches a
// write.
func actor(r *http.Request) int64 {
	p, _ := account.FromContext(r.Context())
	return p.UserID
}
