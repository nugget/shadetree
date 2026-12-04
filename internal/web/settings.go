package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/site"
)

// settingsKey is the context key under which loadSettings hands the site's
// settings on.
type settingsKey struct{}

// settingsTimeout bounds the read of the settings that starts each
// request, so a stalled database still leaves the page's own reads their
// time inside serve's 30-second write timeout.
const settingsTimeout = 2 * time.Second

// loadSettings reads the site's settings for each request but the
// stylesheets' and the health check's, and hands them to next in the
// request's context. When they can't be read, the request goes on with
// every setting at its default: a name and a logo aren't worth failing a
// page that can otherwise be shown. The settings page reads them again
// itself, so it never shows or saves those defaults by mistake.
func (a *app) loadSettings(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), min(a.pageTimeout, settingsTimeout))
		settings, err := a.store.Settings(ctx)
		cancel()
		if err != nil {
			a.logger.WarnContext(r.Context(), "settings unavailable", "path", r.URL.Path, "error", err)
			settings = site.Settings{}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), settingsKey{}, settings)))
	})
}

// settingsFrom returns the settings that loadSettings put in ctx, or the
// defaults when it put none there.
func settingsFrom(ctx context.Context) site.Settings {
	settings, _ := ctx.Value(settingsKey{}).(site.Settings)
	return settings
}

// admin returns the signed-in person when they are an administrator, and
// otherwise answers a 403 page and reports false.
func (a *app) admin(w http.ResponseWriter, r *http.Request) (account.Principal, bool) {
	p, ok := account.FromContext(r.Context())
	if ok && p.Admin {
		return p, true
	}
	a.logger.WarnContext(r.Context(), "settings refused", "username", p.Username)
	a.render(w, r, http.StatusForbidden, "error", errorPage{frame: a.frame(r, "Not allowed"),
		Message: "Only an administrator can change the site's settings."})
	return account.Principal{}, false
}

// settingsPage is the settings template's data.
type settingsPage struct {
	frame
	// Name is the site name field's value, and HasLogo whether the form
	// shows a logo and offers to remove it.
	Name    string
	HasLogo bool
	// Uploads is whether the server keeps files, and so takes a logo, of
	// at most MaxLogo.
	Uploads     bool
	MaxLogo     string
	DefaultName string
	Saved       bool
	Problem     string
}

// settingsPage returns the settings page's data, with the form showing
// current.
func (a *app) settingsPage(r *http.Request, current site.Settings) settingsPage {
	return settingsPage{frame: a.frame(r, "Settings"), Name: current.SiteName,
		HasLogo: current.LogoSHA256 != nil && a.opts.Files != nil, Uploads: a.opts.Files != nil,
		MaxLogo: byteSize(site.MaxLogoBytes), DefaultName: site.DefaultName}
}

func (a *app) settingsForm(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.admin(w, r); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	current, err := a.store.Settings(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	page := a.settingsPage(r, current)
	page.Saved = r.URL.Query().Get("saved") == "1"
	a.render(w, r, http.StatusOK, "settings", page)
}

// Errors that keepLogo returns for an upload that can't be the logo.
var (
	errNotLogo     = errors.New("not a PNG or JPEG image")
	errNoFileStore = errors.New("the server keeps no files")
)

// saveSettings saves the settings form. The form sets the name, and the
// logo stays as it is stored unless the form brings a new one or asks to
// remove it.
func (a *app) saveSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := a.admin(w, r)
	if !ok {
		return
	}
	// The form is read before the database's deadline starts, since a
	// phone may take a while to send a logo.
	formErr := r.ParseMultipartForm(maxRequestBody) //nolint:gosec // G120: New caps every body at maxRequestBody.
	if r.MultipartForm != nil {
		defer func() { a.cleanup(r, r.MultipartForm.RemoveAll()) }()
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.pageTimeout)
	defer cancel()
	current, err := a.store.Settings(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	page := a.settingsPage(r, current)
	if err := formErr; err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			a.settingsProblem(w, r, page, http.StatusRequestEntityTooLarge, "The logo is larger than "+page.MaxLogo+".")
			return
		}
		a.settingsProblem(w, r, page, http.StatusBadRequest, "The form could not be read. Try again.")
		return
	}
	page.Name = r.PostFormValue("site_name")
	// The name is checked first, so a refused form stores no logo.
	if err := (&site.Fields{SiteName: page.Name}).Normalize(); err != nil {
		a.settingsProblem(w, r, page, http.StatusBadRequest, problemText(err))
		return
	}
	var logo *files.Digest
	if upload := uploadedLogo(r.MultipartForm); upload != nil {
		d, err := a.keepLogo(r, upload)
		switch {
		case errors.Is(err, files.ErrTooLarge):
			a.settingsProblem(w, r, page, http.StatusRequestEntityTooLarge, "The logo is larger than "+page.MaxLogo+".")
			return
		case errors.Is(err, errNotLogo):
			a.settingsProblem(w, r, page, http.StatusBadRequest, "The logo must be a PNG or JPEG image.")
			return
		case errors.Is(err, errNoFileStore):
			a.settingsProblem(w, r, page, http.StatusBadRequest, "This server keeps no files, so it takes no logo.")
			return
		case err != nil:
			a.serverError(w, r, err)
			return
		}
		logo = &d
	}
	remove := r.PostFormValue("remove_logo") != ""
	_, err = a.store.SaveSettings(ctx, p.UserID, func(f *site.Fields) {
		f.SiteName = page.Name
		switch {
		case logo != nil:
			f.LogoSHA256 = logo
		case remove:
			f.LogoSHA256 = nil
		}
	})
	if err != nil {
		var invalid *check.Error
		if errors.As(err, &invalid) {
			a.settingsProblem(w, r, page, http.StatusBadRequest, problemText(err))
			return
		}
		a.serverError(w, r, err)
		return
	}
	a.logger.InfoContext(r.Context(), "settings saved", "username", p.Username)
	http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
}

// settingsProblem shows the settings form again with problem, keeping
// what was typed.
func (a *app) settingsProblem(w http.ResponseWriter, r *http.Request, page settingsPage, status int,
	problem string) {
	page.Problem = problem
	a.render(w, r, status, "settings", page)
}

// problemText says what is wrong with the form in a sentence. Only the
// site name comes from the form, so it is the only field to name.
func problemText(err error) string {
	var invalid *check.Error
	if errors.As(err, &invalid) && invalid.Field == "site_name" {
		return "The site name " + invalid.Problem + "."
	}
	return "The settings could not be saved."
}

// uploadedLogo returns the logo that form carries, or nil when no file was
// chosen, which a browser sends as a part with no file name.
func uploadedLogo(form *multipart.Form) *multipart.FileHeader {
	for _, header := range form.File["logo"] {
		if header.Filename != "" {
			return header
		}
	}
	return nil
}

// keepLogo commits an uploaded logo to the file store and returns its
// digest. A file of a type that [site.LogoType] refuses returns errNotLogo,
// and one over [site.MaxLogoBytes] [files.ErrTooLarge]; neither is stored.
func (a *app) keepLogo(r *http.Request, upload *multipart.FileHeader) (files.Digest, error) {
	if a.opts.Files == nil {
		return files.Digest{}, errNoFileStore
	}
	src, err := upload.Open()
	if err != nil {
		return files.Digest{}, fmt.Errorf("open the uploaded logo: %w", err)
	}
	defer func() { a.cleanup(r, src.Close()) }()
	w, err := a.opts.Files.Create(site.MaxLogoBytes)
	if err != nil {
		return files.Digest{}, fmt.Errorf("start the logo's file: %w", err)
	}
	defer func() { a.cleanup(r, w.Close()) }()
	if _, err := io.Copy(w, src); err != nil {
		return files.Digest{}, fmt.Errorf("receive the logo: %w", err)
	}
	if contentType, ok := document.Sniff(w.Head()); !ok || !site.LogoType(contentType) {
		return files.Digest{}, errNotLogo
	}
	d, err := w.Commit()
	if err != nil {
		return files.Digest{}, fmt.Errorf("store the logo: %w", err)
	}
	return d, nil
}
