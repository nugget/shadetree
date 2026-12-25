package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/store"
)

type webRoute struct {
	mode    auth.Mode
	minimum store.Role
	handle  http.HandlerFunc
}

// WebAuthn exchanges have different credential requirements from archive
// operations. Keep even anonymous handlers in the OpenAPI coverage check.
func (s server) webRoutes() map[string]webRoute {
	return map[string]webRoute{
		"POST /api/v1/admin/users/{id}/recover": {auth.Browser, store.Admin, s.recoverUser},
		"POST /api/v1/auth/login/begin":         {auth.Ceremony, "", s.beginLogin},
		"POST /api/v1/auth/login/finish":        {auth.Ceremony, "", s.finishLogin},
		"POST /api/v1/auth/enroll/begin":        {auth.Enrollment, store.Viewer, s.beginEnrollment},
		"POST /api/v1/auth/enroll/finish":       {auth.Ceremony, "", s.finishEnrollment},
		"GET /api/v1/auth/session":              {auth.Discover, store.Viewer, s.currentSession},
		"POST /api/v1/auth/logout":              {auth.Browser, store.Viewer, s.signOut},
		"GET /api/v1/me/passkeys":               {auth.Browser, store.Viewer, s.passkeys},
		"PATCH /api/v1/me/passkeys/{id}":        {auth.Browser, store.Viewer, s.renamePasskey},
		"DELETE /api/v1/me/passkeys/{id}":       {auth.Browser, store.Viewer, s.revokePasskey},
		"GET /api/v1/me/sessions":               {auth.Browser, store.Viewer, s.sessions},
		"PATCH /api/v1/me/sessions/{id}":        {auth.Browser, store.Viewer, s.renameSession},
		"DELETE /api/v1/me/sessions/{id}":       {auth.Browser, store.Viewer, s.signOut},
		"DELETE /api/v1/me/sessions/others":     {auth.Browser, store.Viewer, s.signOut},
	}
}

const (
	challengeCookie = "__Host-shadetree-challenge"
	maxChallenges   = 1024
	// An invitation or verified session can still enroll during a login surge.
	maxLoginChallenges = maxChallenges - 32
)

type attempt struct {
	challenge  passkey.Challenge
	enrollment *store.Enrollment
	session    pgtype.UUID
	previous   [32]byte
	expires    time.Time
}

type webAuth struct {
	site    *passkey.Site
	now     func() time.Time
	mu      sync.Mutex
	pending map[[32]byte]attempt
}

func newWebAuth(site *passkey.Site) *webAuth {
	return &webAuth{site: site, now: time.Now, pending: make(map[[32]byte]attempt)}
}

func cookieDigest(r *http.Request, name string) [32]byte {
	return sha256.Sum256([]byte(auth.Cookie(r, name)))
}

// A restart intentionally invalidates pending challenges. Bound the
// anonymous state and replace a browser's previous unfinished attempt.
func (a *webAuth) start(r *http.Request, p attempt) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	previous := cookieDigest(r, challengeCookie)
	var total, logins int
	for k, v := range a.pending {
		if !now.Before(v.expires) {
			delete(a.pending, k)
			continue
		}
		if k == previous {
			continue
		}
		total++
		if v.enrollment == nil {
			logins++
		}
	}
	if total >= maxChallenges || (p.enrollment == nil && logins >= maxLoginChallenges) {
		return ""
	}
	delete(a.pending, previous)
	secret := rand.Text()
	p.previous = cookieDigest(r, auth.SessionCookie)
	p.expires = now.Add(passkey.Lifetime)
	a.pending[sha256.Sum256([]byte(secret))] = p
	return secret
}

// Take the challenge before parsing a response. Failed, replayed, switched
// browser and wrong-purpose requests cannot reuse the attempt.
func (a *webAuth) take(r *http.Request, enrollment bool) (attempt, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	k := cookieDigest(r, challengeCookie)
	p, ok := a.pending[k]
	delete(a.pending, k)
	return p, ok && (p.enrollment != nil) == enrollment && a.now().Before(p.expires) && p.previous == cookieDigest(r, auth.SessionCookie)
}

func setBrowserCookie(w http.ResponseWriter, name, value string, expires time.Time) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: expires.UTC()}
	if value == "" {
		c.MaxAge = -1
	}
	if name == challengeCookie && value != "" {
		c.MaxAge = int(passkey.Lifetime.Seconds())
	}
	http.SetCookie(w, c)
}

func (s server) begin(w http.ResponseWriter, r *http.Request, options json.RawMessage, p attempt, err error) {
	if err != nil {
		s.requestLogger(r.Context()).ErrorContext(r.Context(), "passkey challenge failed", "status", http.StatusInternalServerError)
		s.fail(r.Context(), w, http.StatusInternalServerError)
		return
	}
	secret := s.web.start(r, p)
	if secret == "" {
		s.requestLogger(r.Context()).WarnContext(r.Context(), "passkey challenge limit reached", "status", http.StatusServiceUnavailable)
		s.fail(r.Context(), w, http.StatusServiceUnavailable)
		return
	}
	setBrowserCookie(w, challengeCookie, secret, time.Time{})
	s.write(r.Context(), w, http.StatusOK, options)
}

func (s server) beginLogin(w http.ResponseWriter, r *http.Request) {
	if !s.emptyRequest(w, r) {
		return
	}
	options, c, err := s.web.site.Login()
	s.begin(w, r, options, attempt{challenge: c}, err)
}

func (s server) beginEnrollment(w http.ResponseWriter, r *http.Request) {
	l := auth.Current(r)
	e := auth.Grant(r)
	if !s.emptyRequest(w, r) {
		return
	}
	identity, err := store.SiteIdentity(r.Context(), s.db)
	if err != nil {
		s.databaseError(w, r, "read_site_identity", err)
		return
	}
	options, c, err := s.web.site.Enroll(e.Handle, e.Name, e.Exclude, identity.Name)
	// Only the account and grant must survive until completion.
	e.Exclude = nil
	e.Name = ""
	s.begin(w, r, options, attempt{challenge: c, enrollment: &e, session: l.ID}, err)
}

type loginInput struct {
	Device     store.Device   `json:"device"`
	Credential jsontext.Value `json:"credential"`
}

type enrollInput struct {
	Name       string         `json:"name"`
	Device     store.Device   `json:"device"`
	Credential jsontext.Value `json:"credential"`
}

type sessionReceipt struct {
	ID pgtype.UUID `json:"session_id"`
}

func (s server) finishLogin(w http.ResponseWriter, r *http.Request) {
	p, ok := s.web.take(r, false)
	if !ok {
		s.unauthorized(w, r)
		return
	}
	var body loginInput
	if !s.readJSON(w, r, &body) {
		return
	}
	if !store.ValidName(body.Device.Name) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	assertion, ok := p.challenge.Parse(body.Credential)
	if !ok {
		s.unauthorized(w, r)
		return
	}
	login, err := store.SignIn(r.Context(), s.db, s.web.site, assertion, body.Device, auth.Cookie(r, auth.SessionCookie))
	if err != nil {
		s.recordError(w, r, "login", err)
		return
	}
	s.signedIn(w, r, login, body.Device)
}

func (s server) finishEnrollment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.web.take(r, true)
	if !ok {
		s.unauthorized(w, r)
		return
	}
	var body enrollInput
	if !s.readJSON(w, r, &body) {
		return
	}
	if !store.ValidName(body.Device.Name) || !store.ValidName(body.Name) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	key, ok := p.challenge.Register(p.enrollment.Handle, body.Credential)
	if !ok {
		s.unauthorized(w, r)
		return
	}
	login, err := p.enrollment.Register(r.Context(), s.db, s.web.site, p.session, key, body.Name, body.Device, auth.Cookie(r, auth.SessionCookie))
	if err != nil {
		s.recordError(w, r, "register", err)
		return
	}
	if p.session.Valid {
		login.ID = p.session
	}
	s.signedIn(w, r, login, body.Device)
}

func (s server) signedIn(w http.ResponseWriter, r *http.Request, login store.SignedIn, d store.Device) {
	setBrowserCookie(w, challengeCookie, "", time.Time{})
	if login.Secret != "" {
		var expires time.Time
		if d.Personal {
			expires = login.Expires
		}
		setBrowserCookie(w, auth.SessionCookie, login.Secret, expires)
	}
	s.write(r.Context(), w, http.StatusOK, sessionReceipt{login.ID})
}
