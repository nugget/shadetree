package dbtest

import (
	"errors"
	"log/slog"
	"net/url"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
)

// Template migrates one empty archive on first use. Each clone has its own
// database but shares the restricted login and non-login owner. Use [NewArchive]
// instead for tests that change roles or exercise migrations.
// The zero value is ready for parallel tests. Call [Template.Close] after
// all tests and their cleanups finish.
type Template struct {
	once    sync.Once
	source  Archive
	cleanup []func() error
}

// Clone returns a migrated archive that is dropped at test cleanup. The
// application cannot assume the owner role. Seed fixtures through OwnerURL.
func (s *Template) Clone(t testing.TB) Archive {
	t.Helper()
	s.once.Do(func() { s.prepare(t) })
	if s.source.Login == "" {
		t.Fatal("archive template setup failed")
	}
	a := s.source
	source := archiveURL(t, a.AdminURL)
	options := " TEMPLATE " + pgx.Identifier{source.Path[1:]}.Sanitize() + " OWNER " + pgx.Identifier{a.Owner}.Sanitize()
	a.AdminURL = newDatabase(t, options, testCleanup(t))
	a.OwnerURL = WithSetting(t, a.AdminURL, "role", a.Owner)
	app := archiveURL(t, a.AppURL)
	app.Path = archiveURL(t, a.AdminURL).Path
	a.AppURL = app.String()
	return a
}

func (s *Template) prepare(t testing.TB) {
	t.Helper()
	a := newArchive(t, func(f func() error) { s.cleanup = append(s.cleanup, f) })
	_, config := admin(t)
	c := connect(t.Context(), t, config)
	defer closeConn(t, c)
	pool, err := database.Open(t.Context(), capPool(t, a.AppURL))
	if err != nil {
		t.Fatalf("open template: %v", err)
	}
	defer pool.Close()
	if err := database.Migrate(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate template: %v", err)
	}
	// Role membership is cluster-wide. Revoke it before exposing any clone.
	if _, err := c.Exec(t.Context(), "REVOKE "+a.Owner+" FROM "+a.Login); err != nil {
		t.Fatalf("restrict template login: %v", database.Redact(err))
	}
	s.source = a
}

func archiveURL(t testing.TB, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid archive URL")
	}
	return u
}

// Close drops the source database before its roles and reports all failures.
// Do not call Clone again after Close.
func (s *Template) Close() error {
	var err error
	for i := len(s.cleanup) - 1; i >= 0; i-- {
		err = errors.Join(err, s.cleanup[i]())
	}
	return err
}
