// Package auth authenticates Shadetree HTTP requests before a handler
// sees a body. Apply [Middleware.Require] to each protected operation.
// Authorization never uses a caller-supplied account ID.
package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/requestlog"
	"github.com/nugget/shadetree/internal/store"
)

// Mode selects the credentials an operation accepts. The zero value denies access.
type Mode uint8

const (
	// Archive accepts bearer or session authentication and opt-in guest reads.
	Archive Mode = iota + 1
	// Browser requires a session and its matching public ID.
	Browser
	// Discover looks up the browser session before a page knows its ID.
	Discover
	// Ceremony checks the origin before an unauthenticated WebAuthn exchange.
	Ceremony
	// Enrollment requires an outstanding link or recent passkey verification.
	Enrollment
)

// SessionCookie carries only a random secret. The public session ID travels
// separately so a stale tab cannot act as a newly signed-in account.
const SessionCookie = "__Host-shadetree"

// SessionHeader explicitly selects browser access. The API explorer and
// integrations can use bearer authentication even in a signed-in browser.
const SessionHeader = "X-Shadetree-Session"

// ErrForbidden reports a denied browser origin or insufficient role.
var ErrForbidden = errors.New("forbidden")

// Middleware is safe for concurrent use. It owns neither the pool nor the
// request deadline. Use a bounded context for all credential checks.
type Middleware struct {
	guests  bool
	db      *pgxpool.Pool
	timeout time.Duration
	origin  string
	csrf    *http.CrossOriginProtection
	deny    func(http.ResponseWriter, *http.Request, error)
}

// New constructs middleware for the server's configured HTTPS origin. An
// empty origin disables browser sessions. Guests require explicit opt-in and database consent. Never derive it from a request.
// The timeout bounds authentication without shortening file transfers.
// The non-nil deny handler must write a safe response without logging
// raw errors, which may contain credential material.
func New(db *pgxpool.Pool, origin string, timeout time.Duration, deny func(http.ResponseWriter, *http.Request, error), guests bool) *Middleware {
	return &Middleware{guests: guests, db: db, origin: origin, timeout: timeout, deny: deny, csrf: http.NewCrossOriginProtection()}
}

type loginKey struct{}
type grantKey struct{}

// Grant returns the enrollment authorized by [Enrollment] middleware.
// Other routes receive a zero grant which cannot register credentials.
func Grant(r *http.Request) store.Enrollment {
	grant, _ := r.Context().Value(grantKey{}).(store.Enrollment)
	return grant
}

// Current returns the verified login scoped to this request. Bearer clients
// have an actor but no session. Guests have only the [store.Guest] role.
// Public ceremonies return the zero value.
func Current(r *http.Request) store.Login {
	login, _ := r.Context().Value(loginKey{}).(store.Login)
	return login
}

// Require returns standard HTTP middleware for one route. Supply the minimum
// role for protected operations, or the empty role for a credential ceremony.
// [Enrollment] requires a viewer or better when a session is presented.
func (m *Middleware) Require(mode Mode, minimum store.Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := requestlog.WithTimeout(r.Context(), m.timeout)
		defer cancel()
		bounded := r.WithContext(ctx)
		login, err := m.authenticate(bounded, mode, minimum)
		if err == nil && mode == Enrollment {
			var grant store.Enrollment
			if login.ID.Valid {
				grant, err = store.AdditionalEnrollment(ctx, m.db, login)
			} else {
				grant, err = store.LinkEnrollment(ctx, m.db, m.origin, r.Header.Get("X-Shadetree-Provision"))
			}
			r = r.WithContext(context.WithValue(r.Context(), grantKey{}, grant))
		}
		if err != nil {
			m.deny(w, bounded, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), loginKey{}, login)))
	})
}

// Recheck verifies an archive request again under its caller's deadline.
// Use it after a slow upload before committing bytes to storage.
func (m *Middleware) Recheck(r *http.Request, minimum store.Role) (store.Actor, error) {
	l, err := m.authenticate(r, Archive, minimum)
	return l.Actor, err
}

func (m *Middleware) authenticate(r *http.Request, mode Mode, minimum store.Role) (store.Login, error) {
	var l store.Login
	var err error
	headers := r.Header.Values(SessionHeader)
	tokens := r.Header.Values("Authorization")
	if mode == Archive && len(headers) == 0 {
		if m.guests && minimum == store.Guest && len(tokens) == 0 &&
			(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			len(r.Header.Values("X-Shadetree-Provision")) == 0 && len(r.CookiesNamed(SessionCookie)) == 0 {
			allowed, err := store.GuestAuthorized(r.Context(), m.db)
			if err != nil {
				return l, err
			}
			if !allowed {
				return l, store.ErrUnauthorized
			}
			l.Actor.Role = store.Guest
			return l, nil
		}
		// Never fall back to a session on an invalid token.
		l.Actor, err = store.Authenticate(r.Context(), m.db, bearer(tokens))
	} else {
		if len(tokens) > 0 {
			return l, store.ErrUnauthorized
		}
		if !m.sameOrigin(r) {
			return l, ErrForbidden
		}
		if mode == Ceremony && minimum == "" && len(headers) == 0 {
			return l, nil
		}
		if mode == Enrollment {
			links := r.Header.Values("X-Shadetree-Provision")
			if len(links) == 1 && len(headers) == 0 && minimum == store.Viewer {
				return l, nil
			}
			if len(links) != 0 {
				return l, store.ErrUnauthorized
			}
		}
		id, ok := requestedSession(mode, headers)
		if !ok {
			return l, store.ErrUnauthorized
		}
		l, err = store.AuthenticateSession(r.Context(), m.db, m.origin, Cookie(r, SessionCookie), id)
	}
	if err != nil {
		return store.Login{}, err
	}
	if !l.Actor.Role.Allows(minimum) {
		return store.Login{}, ErrForbidden
	}
	return l, nil
}

func requestedSession(mode Mode, headers []string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if len(headers) != 1 {
		return id, false
	}
	switch mode {
	case Discover:
		return id, headers[0] == "current"
	case Enrollment, Browser, Archive:
		if id.Scan(headers[0]) == nil && id.Valid && id.String() == headers[0] {
			return id, true
		}
	}
	return id, false
}

// CrossOriginProtection also permits nonbrowser clients without Origin.
// State-changing browser requests must explicitly match the configured HTTPS site.
func (m *Middleware) sameOrigin(r *http.Request) bool {
	if m.origin == "" || "https://"+r.Host != m.origin || m.csrf.Check(r) != nil {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return r.Method == http.MethodGet || r.Method == http.MethodHead
	}
	return len(origins) == 1 && origins[0] == m.origin
}

// Cookie rejects missing or ambiguous credentials.
func Cookie(r *http.Request, name string) string {
	cookies := r.CookiesNamed(name)
	if len(cookies) != 1 {
		return ""
	}
	return cookies[0].Value
}

func bearer(values []string) string {
	if len(values) != 1 {
		return ""
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	token = strings.TrimLeft(token, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(token, " \t\r\n,") {
		return ""
	}
	return token
}
