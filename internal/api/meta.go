package api

import (
	"net/http"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/buildinfo"
)

// versionResponse is the body of GET /api/v1/version: the same build
// identity that `shadetree version` prints, so a client can tell which
// release it is talking to, and when the server started.
type versionResponse struct {
	buildinfo.Info
	StartedAt time.Time `json:"started_at,omitzero"`
}

func (h *handler) version(w http.ResponseWriter, r *http.Request) {
	h.out.JSON(w, r, http.StatusOK, h.release)
}

// whoamiResponse is the body of GET /api/v1/whoami, which lets a client
// check a token before relying on it.
type whoamiResponse struct {
	User struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Admin       bool   `json:"admin"`
	} `json:"user"`
	Token struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		CreatedAt time.Time `json:"created_at"`
		ExpiresAt time.Time `json:"expires_at"`
	} `json:"token"`
}

func (h *handler) whoami(w http.ResponseWriter, r *http.Request) {
	p, _ := account.FromContext(r.Context())
	var body whoamiResponse
	body.User.Username, body.User.DisplayName, body.User.Admin = p.Username, p.DisplayName, p.Admin
	body.Token.ID, body.Token.Name = p.TokenPublicID, p.TokenName
	body.Token.CreatedAt, body.Token.ExpiresAt = p.TokenCreatedAt.UTC(), p.TokenExpiresAt.UTC()
	h.out.JSON(w, r, http.StatusOK, body)
}
