// Package readings serves what readers made of the stored files: a file's
// OCR text, or a model's draft of the records a scan holds. A reading
// belongs to the file it reads, so its routes sit under the file's own, at
// /api/v1/files/{sha256}/readings. Readings are only added: reading a file
// again, with a better model or prompt, adds a reading beside the old ones
// to compare with them.
//
// The routes speak [reading.Reading] and [reading.Fields] directly, as the
// other resources speak theirs. A reading's body, like any JSON body, holds
// at most 1 MiB.
package readings

import (
	"context"
	"errors"
	"io/fs"
	"net/http"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/reading"
)

// Store is the reading storage the routes need; store.Store provides it.
// Its errors must follow store.Store's, which [httpjson.Responder.Error]
// turns into responses.
type Store interface {
	Readings(ctx context.Context, d files.Digest) ([]reading.Reading, error)
	CreateReading(ctx context.Context, actor int64, d files.Digest, f reading.Fields) (reading.Reading, error)
}

// Routes returns the reading routes by [http.ServeMux] pattern: a stored
// file's readings at /api/v1/files/{sha256}/readings, oldest first, where a
// POST adds one. Adding a reading needs the file in fileStore, which is nil
// when the server keeps no files; listing them doesn't. They answer through
// out, and a write acts as the caller that [account.FromContext] finds in
// its request.
func Routes(s Store, fileStore *files.Store, out httpjson.Responder) map[string]http.HandlerFunc {
	h := handler{store: s, files: fileStore, out: out}
	return map[string]http.HandlerFunc{
		"GET /api/v1/files/{sha256}/readings":  h.list,
		"POST /api/v1/files/{sha256}/readings": h.create,
	}
}

type handler struct {
	store Store
	files *files.Store
	out   httpjson.Responder
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	d, err := files.ParseDigest(r.PathValue("sha256"))
	if err != nil {
		h.out.NotFound(w, r)
		return
	}
	readings, err := h.store.Readings(r.Context(), d)
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusOK, httpjson.List("readings", readings))
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	if h.files == nil {
		h.out.NoFileStore(w, r)
		return
	}
	d, err := files.ParseDigest(r.PathValue("sha256"))
	if err != nil {
		h.out.NotFound(w, r)
		return
	}
	// A reading of a file the store doesn't hold could never be checked
	// against the file, so the file must be there first.
	_, err = h.files.Size(d)
	if errors.Is(err, fs.ErrNotExist) {
		h.out.NotFound(w, r)
		return
	}
	if err != nil {
		h.out.Fail(w, r, err)
		return
	}
	// Never decode into reading.Reading: its server-owned keys, such as id,
	// would then be accepted.
	var f reading.Fields
	if !h.out.Decode(w, r, &f) {
		return
	}
	created, err := h.store.CreateReading(r.Context(), actor(r), d, f)
	if err != nil {
		h.out.Error(w, r, err)
		return
	}
	h.out.JSON(w, r, http.StatusCreated, created)
}

// actor is the user a request acts as. The server admits no request without
// a principal, so the zero user, which records no one, never reaches a
// write.
func actor(r *http.Request) int64 {
	p, _ := account.FromContext(r.Context())
	return p.UserID
}
