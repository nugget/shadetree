package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/store"
)

const (
	uploadPattern = "POST /api/v1/media"
	uploadRole    = store.Member
	uploadTimeout = 2 * time.Minute
	maxFile       = 16 << 20
	maxFields     = 64 << 10
	maxUpload     = maxFile + maxFields + (64 << 10)
)

func (s server) upload(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	key, ok := s.requestKey(w, r)
	if !ok {
		return
	}
	var u media.Upload
	if !s.readUpload(w, r, &u) {
		return
	}

	// Access may have changed while the file was in transit. Recheck it
	// before claiming a retry key or writing bytes.
	ctx, cancel := context.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	actor, ok := s.authorize(w, r, uploadRole)
	if !ok {
		return
	}
	saveRecord(s, w, r, actor, key, u, store.CreateMedia)
}

// net/http starts both socket deadlines before the body arrives. Only an
// authenticated upload can extend them. In-process handlers may have no socket.
func uploadDeadlines(w http.ResponseWriter, r *http.Request) error {
	end := time.Now().Add(uploadTimeout)
	if deadline, ok := r.Context().Deadline(); ok && deadline.Before(end) {
		end = deadline
	}
	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(end); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if err := controller.SetWriteDeadline(end.Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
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
	if err := uploadDeadlines(w, r); err != nil {
		s.log.ErrorContext(r.Context(), "set upload deadlines failed", "status", http.StatusInternalServerError)
		s.fail(r.Context(), w, http.StatusInternalServerError)
		return false
	}
	body := http.MaxBytesReader(w, r.Body, maxUpload)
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

func (s server) download(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	data, err := store.Content(r.Context(), s.db, id)
	if err != nil {
		s.recordError(w, r, "download", err)
		return
	}
	// A submitted type or name must never direct the browser to render
	// untrusted content on the archive's origin.
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if _, err := w.Write(data); err != nil && !errors.Is(r.Context().Err(), context.Canceled) {
		s.log.ErrorContext(r.Context(), "write download failed", "status", http.StatusOK)
	}
}

type attachmentsResponse struct {
	Attachments []store.AttachmentEntry `json:"attachments"`
	NextOffset  *int                    `json:"next_offset,omitempty"`
}

func (s server) attachments(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	id, offset, ok := historyParams(r)
	if !ok {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, next, err := store.AttachmentHistory(r.Context(), s.db, id, offset)
	if err != nil {
		s.recordError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, attachmentsResponse{list, next})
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
