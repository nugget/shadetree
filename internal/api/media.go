package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/preview"
	"github.com/nugget/shadetree/internal/requestlog"
	"github.com/nugget/shadetree/internal/store"
)

const (
	uploadPattern   = "POST /api/v1/media"
	downloadPattern = "GET /api/v1/media/{id}/content"
	uploadRole      = store.Member
	transferTimeout = 5 * time.Minute
	maxFile         = preview.MaxOriginal
	maxFields       = 64 << 10
	maxUpload       = maxFile + maxFields + (64 << 10)
)

func (s server) upload(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	key, ok := s.requestKey(w, r)
	if !ok {
		return
	}
	var u media.Upload
	start := time.Now()
	if !s.readUpload(w, r, &u) {
		return
	}

	if s.log.Enabled(r.Context(), slog.LevelDebug) {
		s.requestLogger(r.Context()).DebugContext(r.Context(), "upload received", "body_read_ms", time.Since(start).Milliseconds())
	}

	// Access may have changed while the file was in transit. Recheck it
	// before claiming a retry key or writing bytes.
	ctx, cancel := requestlog.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	actor, err := s.access.Recheck(r, uploadRole)
	if err != nil {
		s.denyAccess(w, r, "recheck_access", err)
		return
	}
	saveRecord(s, w, r, actor, key, u, store.CreateMedia)
}

func transferDeadline(ctx context.Context, budget time.Duration) time.Time {
	end := time.Now().Add(budget)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(end) {
		return deadline
	}
	return end
}

// net/http starts both socket deadlines before the body arrives. Only an
// authenticated upload can extend them. In-process handlers may have no socket.
func uploadDeadlines(w http.ResponseWriter, r *http.Request) error {
	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(transferDeadline(r.Context(), transferTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	response := transferDeadline(r.Context(), transferTimeout+10*time.Second)
	if err := controller.SetWriteDeadline(response); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}

func (s server) readUpload(w http.ResponseWriter, r *http.Request, u *media.Upload) bool {
	if r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return false
	}
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/form-data" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) != 0 {
		s.fail(r.Context(), w, http.StatusUnsupportedMediaType)
		return false
	}
	if params["boundary"] == "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return false
	}
	if r.ContentLength > maxUpload {
		s.fail(r.Context(), w, http.StatusRequestEntityTooLarge)
		return false
	}
	if err := uploadDeadlines(w, r); err != nil {
		s.requestLogger(r.Context()).ErrorContext(r.Context(), "set upload deadlines failed", "status", http.StatusInternalServerError)
		s.fail(r.Context(), w, http.StatusInternalServerError)
		return false
	}
	body := limitedBody(w, r.Body, maxUpload)
	err = parseUpload(multipart.NewReader(body, params["boundary"]), u)
	if err == nil {
		// The final boundary may precede an epilogue. Count the whole request.
		_, err = io.Copy(io.Discard, body)
	}
	var large *http.MaxBytesError
	switch {
	case errors.As(err, &large), errors.Is(err, multipart.ErrMessageTooLarge):
		s.fail(r.Context(), w, http.StatusRequestEntityTooLarge)
	case err != nil:
		s.fail(r.Context(), w, http.StatusBadRequest)
	default:
		return true
	}
	return false
}

// Read parts directly so a private original never spills into a temporary
// file or undergoes an implicit quoted-printable conversion.
func parseUpload(reader *multipart.Reader, u *media.Upload) error {
	seen := map[string]bool{}
	remaining := maxFields
	var filename, contentType string
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := part.FormName()
		if seen[name] || len(part.Header.Values("Content-Disposition")) != 1 ||
			len(part.Header.Values("Content-Type")) > 1 || len(part.Header.Values("Content-Transfer-Encoding")) != 0 || len(part.Header.Values("Content-Encoding")) != 0 {
			return errors.New("duplicate or encoded field")
		}
		seen[name] = true
		if name == "file" {
			u.Content, err = readPart(part, maxFile)
			if err != nil {
				return err
			}
			filename = part.FileName()
			contentType = part.Header.Get("Content-Type")
			continue
		}
		data, err := readPart(part, remaining)
		if err != nil {
			return err
		}
		if !utf8.Valid(data) || part.FileName() != "" {
			return errors.New("expected a text field")
		}
		remaining -= len(data)
		value := string(data)
		switch name {
		case "content_type":
			u.ContentType = value
		case "original_filename":
			u.OriginalFilename = &value
		case "source":
			u.Source = &value
		case "source_reference":
			u.SourceReference = &value
		default:
			return errors.New("unknown field")
		}
	}
	if !seen["file"] {
		return errors.New("missing file")
	}
	if !seen["content_type"] {
		u.ContentType = contentType
		remaining -= len(contentType)
		if contentType == "" {
			u.ContentType = "application/octet-stream"
		}
	}
	if u.OriginalFilename == nil && filename != "" {
		u.OriginalFilename = &filename
		remaining -= len(filename)
	}
	if remaining < 0 {
		return multipart.ErrMessageTooLarge
	}
	if !utf8.ValidString(filename) || !utf8.ValidString(contentType) {
		return errors.New("invalid file metadata")
	}
	return nil
}

func readPart(part *multipart.Part, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(part, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, multipart.ErrMessageTooLarge
	}
	return data, part.Close()
}

// Derived context belongs outside the metadata representation and its ETag.
func (s server) readMedia(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	info, version, err := store.Media(r.Context(), s.db, id)
	if err != nil {
		s.recordError(w, r, "read", err)
		return
	}
	if info.VehicleID.Valid {
		w.Header().Set("X-Shadetree-Vehicle-ID", info.VehicleID.String())
	}
	if preview.IsPDF(info.Prefix) {
		w.Header().Set("X-Shadetree-Original-Format", "pdf")
	}
	w.Header().Set("ETag", `"`+version+`"`)
	s.write(r.Context(), w, http.StatusOK, info.Original)
}

func (s server) download(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	ctx, cancel := requestlog.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	data, err := store.Content(ctx, s.db, id)
	if err != nil {
		s.recordError(w, r.WithContext(ctx), "download", err)
		return
	}
	controller := http.NewResponseController(w)
	end := transferDeadline(r.Context(), transferTimeout)
	if err := controller.SetWriteDeadline(end); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.requestLogger(r.Context()).ErrorContext(r.Context(), "set download deadline failed", "status", http.StatusInternalServerError)
		s.fail(r.Context(), w, http.StatusInternalServerError)
		return
	}
	// A submitted type or name must never direct the browser to render
	// untrusted content on the archive's origin.
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if _, err := w.Write(data); err != nil && !errors.Is(r.Context().Err(), context.Canceled) {
		s.requestLogger(r.Context()).ErrorContext(r.Context(), "write download failed", "status", http.StatusOK)
	}
}

type attachmentsResponse struct {
	Attachments []store.AttachmentEntry `json:"attachments"`
	NextOffset  *int                    `json:"next_offset,omitempty"`
}

func attachmentPage(rows []store.AttachmentEntry, next *int) attachmentsResponse {
	return attachmentsResponse{rows, next}
}

type mediaResponse struct {
	Media      []store.MediaEntry `json:"media"`
	NextOffset *int               `json:"next_offset,omitempty"`
}

func (s server) uploads(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	offset, ok := pageOffset(r)
	if !ok {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, next, err := store.ListMedia(r.Context(), s.db, offset)
	if err != nil {
		s.recordError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, mediaResponse{list, next})
}
