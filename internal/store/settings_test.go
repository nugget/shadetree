package store_test

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
)

func TestSettings(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	var alice int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, is_admin) VALUES ('alice', true) RETURNING id`).
		Scan(&alice); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	s := store.New(pool)

	// Until the first save, every setting has its default.
	if got, err := s.Settings(ctx); err != nil || got != (site.Settings{}) {
		t.Fatalf("Settings() before a save = %+v, %v; want the zero settings", got, err)
	}

	logo := files.Digest(sha256.Sum256([]byte("synthetic logo")))
	first, err := s.SaveSettings(ctx, alice, site.Fields{SiteName: " Example Garage ", LogoSHA256: &logo})
	if err != nil || first.SiteName != "Example Garage" || first.LogoSHA256 == nil || *first.LogoSHA256 != logo ||
		first.UpdatedAt.IsZero() {
		t.Fatalf("SaveSettings() = %+v, %v; want the name trimmed and the logo", first, err)
	}
	if got, err := s.Settings(ctx); err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, first)) {
		t.Fatalf("Settings() = %+v, %v; want %+v", got, err, first)
	}

	// A save is the whole of the settings, so leaving the logo out removes
	// it.
	second, err := s.SaveSettings(ctx, alice, site.Fields{SiteName: "Example Shop"})
	if err != nil || second.SiteName != "Example Shop" || second.LogoSHA256 != nil ||
		second.UpdatedAt.Before(first.UpdatedAt) {
		t.Fatalf("SaveSettings() again = %+v, %v; want a new name and no logo", second, err)
	}

	// Invalid input changes nothing.
	var invalid *check.Error
	if _, err := s.SaveSettings(ctx, alice, site.Fields{SiteName: "Example\nShop"}); !errors.As(err, &invalid) ||
		invalid.Field != "site_name" {
		t.Fatalf("SaveSettings() of a name on two lines error = %v, want a check.Error for site_name", err)
	}
	if got, err := s.Settings(ctx); err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, second)) {
		t.Fatalf("Settings() after a refusal = %+v, %v; want %+v", got, err, second)
	}

	got := events(t, pool, "settings", 1)
	if len(got) != 2 {
		t.Fatalf("settings events = %+v, want two", got)
	}
	for i, want := range []struct{ before, after any }{{nil, first}, {first, second}} {
		e := got[i]
		if e.Action != "settings_updated" || e.UserID == nil || *e.UserID != alice ||
			!sameSide(t, e.Data["before"], want.before) || !sameSide(t, e.Data["after"], want.after) {
			t.Errorf("settings event %d = %s by %v: %s", i, e.Action, e.UserID, e.Data)
		}
	}
}
