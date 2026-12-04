package store_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
)

// setName returns a change that sets the site name alone.
func setName(n string) func(*site.Fields) { return func(f *site.Fields) { f.SiteName = n } }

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
	first, err := s.SaveSettings(ctx, alice, func(f *site.Fields) {
		f.SiteName, f.LogoSHA256 = " Example Garage ", &logo
	})
	if err != nil || first.SiteName != "Example Garage" || first.LogoSHA256 == nil || *first.LogoSHA256 != logo ||
		first.UpdatedAt.IsZero() {
		t.Fatalf("SaveSettings() = %+v, %v; want the name trimmed and the logo", first, err)
	}
	if got, err := s.Settings(ctx); err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, first)) {
		t.Fatalf("Settings() = %+v, %v; want %+v", got, err, first)
	}

	// A change sees the settings as stored, so one that sets the name alone
	// keeps the logo.
	var seen site.Fields
	second, err := s.SaveSettings(ctx, alice, func(f *site.Fields) {
		seen = *f
		f.SiteName = "Example Shop"
	})
	if err != nil || seen.SiteName != "Example Garage" || seen.LogoSHA256 == nil || *seen.LogoSHA256 != logo ||
		second.SiteName != "Example Shop" || second.LogoSHA256 == nil || *second.LogoSHA256 != logo ||
		second.UpdatedAt.Before(first.UpdatedAt) {
		t.Fatalf("SaveSettings() of a name = %+v, %v, having seen %+v; want the new name and the logo", second, err,
			seen)
	}
	third, err := s.SaveSettings(ctx, alice, func(f *site.Fields) { f.LogoSHA256 = nil })
	if err != nil || third.SiteName != "Example Shop" || third.LogoSHA256 != nil {
		t.Fatalf("SaveSettings() removing the logo = %+v, %v; want the name and no logo", third, err)
	}

	// Invalid input changes nothing.
	var invalid *check.Error
	if _, err := s.SaveSettings(ctx, alice, setName("Example\nShop")); !errors.As(err, &invalid) ||
		invalid.Field != "site_name" {
		t.Fatalf("SaveSettings() of a name on two lines error = %v, want a check.Error for site_name", err)
	}
	if got, err := s.Settings(ctx); err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, third)) {
		t.Fatalf("Settings() after a refusal = %+v, %v; want %+v", got, err, third)
	}

	got := events(t, pool, "settings", 1)
	if len(got) != 3 {
		t.Fatalf("settings events = %+v, want three", got)
	}
	for i, want := range []struct{ before, after any }{{nil, first}, {first, second}, {second, third}} {
		e := got[i]
		if e.Action != "settings_updated" || e.UserID == nil || *e.UserID != alice ||
			!sameSide(t, e.Data["before"], want.before) || !sameSide(t, e.Data["after"], want.after) {
			t.Errorf("settings event %d = %s by %v: %s", i, e.Action, e.UserID, e.Data)
		}
	}
}

// TestConcurrentSettingsSaves checks that saves take their turns, the
// first ones included, so the change history chains: only the first event
// has no before, and each later one's before is the one ahead's after.
func TestConcurrentSettingsSaves(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	s := store.New(pool)
	const saves = 4
	var wg sync.WaitGroup
	errs := make([]error, saves)
	for i := range saves {
		wg.Go(func() {
			_, errs[i] = s.SaveSettings(t.Context(), 0, setName(fmt.Sprintf("Example %d", i)))
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("SaveSettings() error = %v", err)
	}
	got := events(t, pool, "settings", 1)
	if len(got) != saves {
		t.Fatalf("settings events = %+v, want %d", got, saves)
	}
	for i, e := range got {
		before, ok := e.Data["before"]
		switch {
		case i == 0 && ok:
			t.Errorf("the first settings event has a before: %s", e.Data)
		case i > 0 && (!ok || !sameJSON(t, before, got[i-1].Data["after"])):
			t.Errorf("settings event %d's before = %s, want event %d's after, %s", i, before, i-1,
				got[i-1].Data["after"])
		}
	}
}
