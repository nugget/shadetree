package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
)

// Authenticator checks a presented token; [account.Service] implements it.
// It returns an error wrapping [account.ErrInvalidToken] for a token it
// refuses, and any other error when it can't decide. The server answers the
// first as unauthorized and the second as an outage or a fault, so a client
// is never told its good token is bad because the database is down.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (account.Principal, error)
}

// authenticate admits only requests whose token Authenticate accepts, and
// hands the [account.Principal] on through the request's context.
func (h *handler) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			h.refuse(w, r, "no bearer token")
			return
		}
		p, err := h.auth.Authenticate(r.Context(), token)
		if errors.Is(err, account.ErrInvalidToken) {
			h.refuse(w, r, err.Error())
			return
		}
		if err != nil {
			h.out.Fail(w, r, err)
			return
		}
		if info, ok := r.Context().Value(requestInfoKey{}).(*requestInfo); ok {
			info.user, info.token = p.Username, p.TokenPublicID
		}
		next.ServeHTTP(w, r.WithContext(account.NewContext(r.Context(), p)))
	})
}

// refuse answers unauthorized with the bearer challenge, and logs the reason
// the client isn't told.
func (h *handler) refuse(w http.ResponseWriter, r *http.Request, reason string) {
	h.logger.WarnContext(r.Context(), "api authentication refused", "path", r.URL.Path, "reason", reason)
	w.Header().Set("WWW-Authenticate", `Bearer realm="shadetree"`)
	h.out.JSON(w, r, http.StatusUnauthorized, httpjson.ErrorBody{Error: "unauthorized"})
}

// bearerToken returns the token from the request's one Authorization
// header. Anything else, such as two headers or stray spaces, is refused
// rather than guessed at, so only one reading of a request is possible.
func bearerToken(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}
