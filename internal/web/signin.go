package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/account"
)

// Accounts signs people in and out; [account.Service] implements it. Each
// method's refusals wrap the account package's sentinel errors, which the
// handler answers as the person's mistake; any other error is an outage or
// a fault, which it answers with a 500 page, so a database outage never
// signs anyone out or tells them their password is wrong.
type Accounts interface {
	SignIn(ctx context.Context, username, password string) (account.Started, error)
	Session(ctx context.Context, secret string) (account.Principal, time.Time, error)
	EndSession(ctx context.Context, secret string) error
	PasswordLink(ctx context.Context, secret string) (string, error)
	SetPassword(ctx context.Context, secret, password string) (string, error)
}

// sessionCookie holds a session's secret. The __Host- prefix makes the
// browser refuse it unless it is Secure, for the whole host, and set by the
// host itself, so a sibling site can't plant one.
const sessionCookie = "__Host-shadetree"

// publicRoutes are the patterns anyone may reach. Every other route,
// including one added later, needs a signed-in browser.
var publicRoutes = map[string]bool{
	"GET /signin":        true,
	"POST /signin":       true,
	"POST /signout":      true,
	"GET /password":      true,
	"POST /password":     true,
	"GET /static/{file}": true,
	"GET /logo":          true,
	"GET /healthz":       true,
}

// PasswordLinkPath returns the path, with its query, of the page where the
// password link with secret sets a password. The administrative commands
// print it after Shadetree's public address. The secret rides in the query
// so the request log, which leaves queries out, never holds it.
func PasswordLinkPath(secret string) string {
	return "/password?" + url.Values{"token": {secret}}.Encode()
}

// requireSession serves mux's public routes to anyone, and its others only
// to a browser with a session, which it hands on through the request's
// context as an [account.Principal]. Others are sent to sign in.
func (a *app) requireSession(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); publicRoutes[pattern] {
			mux.ServeHTTP(w, r)
			return
		}
		p, ok := a.session(w, r)
		if !ok {
			return
		}
		mux.ServeHTTP(w, r.WithContext(account.NewContext(r.Context(), p)))
	})
}

// session returns who the request's session cookie authenticates, and
// renews the cookie to match the session's end. When there is no session it
// sends the browser to sign in, or answers an outage, and reports false.
func (a *app) session(w http.ResponseWriter, r *http.Request) (account.Principal, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		toSignIn(w, r)
		return account.Principal{}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	p, expiresAt, err := a.accounts.Session(ctx, cookie.Value)
	if errors.Is(err, account.ErrInvalidSession) {
		a.logger.InfoContext(r.Context(), "session refused", "path", r.URL.Path, "reason", err.Error())
		clearSessionCookie(w)
		toSignIn(w, r)
		return account.Principal{}, false
	}
	if err != nil {
		a.serverError(w, r, err)
		return account.Principal{}, false
	}
	setSessionCookie(w, cookie.Value, expiresAt)
	return p, true
}

// toSignIn sends the browser to sign in, and back to the page it asked for
// afterward when that was a GET.
func toSignIn(w http.ResponseWriter, r *http.Request) {
	target := "/signin"
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		target += "?" + url.Values{"next": {r.URL.RequestURI()}}.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func setSessionCookie(w http.ResponseWriter, secret string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: secret, Path: "/",
		MaxAge: max(1, int(time.Until(expiresAt)/time.Second)), Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode})
}

// localPath returns next when it is a path on this site, and / otherwise,
// so a link to the sign-in page can't send a person elsewhere after it.
func localPath(next string) string {
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(next, "/") ||
		strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	return next
}

// signInPage is the sign-in template's data.
type signInPage struct {
	frame
	Username, Next  string
	Notice, Problem string
}

func (a *app) signInForm(w http.ResponseWriter, r *http.Request) {
	page := signInPage{frame: a.frame(r, "Sign in"), Next: localPath(r.URL.Query().Get("next"))}
	if r.URL.Query().Get("password") == "set" {
		page.Notice = "Your password is set. Sign in with it."
	}
	a.render(w, r, http.StatusOK, "signin", page)
}

func (a *app) signIn(w http.ResponseWriter, r *http.Request) {
	// Usernames are lowercase, and phones capitalize what is typed first.
	username := strings.ToLower(strings.TrimSpace(r.PostFormValue("username")))
	page := signInPage{frame: a.frame(r, "Sign in"), Username: username, Next: localPath(r.PostFormValue("next"))}
	if limit := a.signIns.allow(clientAddress(r), username); limit != "" {
		a.logger.WarnContext(r.Context(), "sign-in throttled", "limit", limit)
		w.Header().Set("Retry-After", "60")
		page.Problem = "Too many attempts. Wait a minute, then try again."
		a.render(w, r, http.StatusTooManyRequests, "signin", page)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	started, err := a.accounts.SignIn(ctx, username, r.PostFormValue("password"))
	if errors.Is(err, account.ErrSignInFailed) {
		a.logger.WarnContext(r.Context(), "sign-in refused", "reason", err.Error())
		page.Problem = "That username and password don't match."
		a.render(w, r, http.StatusUnauthorized, "signin", page)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.logger.InfoContext(r.Context(), "signed in", "username", started.Principal.Username)
	setSessionCookie(w, started.Secret, started.ExpiresAt)
	http.Redirect(w, r, page.Next, http.StatusSeeOther)
}

// signOut ends the browser's session, if it has one, and forgets its
// cookie either way.
func (a *app) signOut(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
		defer cancel()
		if err := a.accounts.EndSession(ctx, cookie.Value); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	clearSessionCookie(w)
	http.Redirect(w, r, "/signin", http.StatusSeeOther)
}

// passwordPage is the set-password template's data. Token and Username are
// empty for a link that doesn't work.
type passwordPage struct {
	frame
	Token, Username string
	Min, Max        int
	Problem         string
}

func (a *app) passwordForm(w http.ResponseWriter, r *http.Request) {
	a.passwordPage(w, r, r.URL.Query().Get("token"), "")
}

// passwordPage shows the form for the link with token, with problem, or
// says the link doesn't work.
func (a *app) passwordPage(w http.ResponseWriter, r *http.Request, token, problem string) {
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	page := passwordPage{frame: a.frame(r, "Set your password"), Min: account.MinPasswordLength,
		Max: account.MaxPasswordLength, Problem: problem}
	username, err := a.accounts.PasswordLink(ctx, token)
	if errors.Is(err, account.ErrInvalidLink) {
		a.logger.InfoContext(r.Context(), "password link refused", "reason", err.Error())
		a.render(w, r, http.StatusNotFound, "password", page)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	page.Token, page.Username = token, username
	status := http.StatusOK
	if problem != "" {
		status = http.StatusBadRequest
	}
	a.render(w, r, status, "password", page)
}

func (a *app) setPassword(w http.ResponseWriter, r *http.Request) {
	token, password := r.PostFormValue("token"), r.PostFormValue("password")
	switch {
	case password != r.PostFormValue("confirm"):
		a.passwordPage(w, r, token, "The two passwords differ.")
		return
	case account.CheckPassword(password) != nil:
		a.passwordPage(w, r, token, fmt.Sprintf("Use %d to %d characters.", account.MinPasswordLength,
			account.MaxPasswordLength))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	username, err := a.accounts.SetPassword(ctx, token, password)
	if errors.Is(err, account.ErrInvalidLink) {
		a.passwordPage(w, r, token, "")
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.logger.InfoContext(r.Context(), "password set", "username", username)
	http.Redirect(w, r, "/signin?password=set", http.StatusSeeOther)
}

// clientAddress is the address the request came from: the proxy's, behind
// one, since no forwarded header is trusted.
func clientAddress(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
