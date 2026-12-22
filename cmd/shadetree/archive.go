package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
)

const databaseURL = "SHADETREE_DATABASE_URL"

// main removes inherited PG* settings. Require the archive identity here
// so pgx cannot supply a local host, user or database by default.
func openArchive(ctx context.Context, raw string) (*pgxpool.Pool, error) {
	u, err := url.Parse(raw)
	if err != nil || (!strings.HasPrefix(raw, "postgres://") && !strings.HasPrefix(raw, "postgresql://")) ||
		u.User.Username() == "" || u.Hostname() == "" || len(u.Path) < 2 || u.Fragment != "" {
		return nil, fmt.Errorf("%s requires a PostgreSQL URL with username, host and database", databaseURL)
	}
	return database.Open(ctx, raw)
}

func migrate(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	db, err := openArchive(ctx, getenv(databaseURL))
	if err != nil {
		return err
	}
	defer db.Close()
	// Migrations grant access to SESSION_USER. Never record grants against
	// a bootstrap superuser or a connection that assumes another role.
	if err := database.CheckLogin(ctx, db); err != nil {
		return err
	}
	return database.Migrate(ctx, db, logger)
}

// Account commands must never upgrade an archive as a side effect.
func openCurrentArchive(ctx context.Context, raw string) (*pgxpool.Pool, error) {
	db, err := openArchive(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := database.RequireCurrent(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func saveUser(ctx context.Context, args []string, output io.Writer, getenv func(string) string) error {
	if len(args) < 2 || len(args) > 3 || strings.HasPrefix(args[1], "-") {
		return errors.New(usage)
	}
	save, action := store.AddUser, "created"
	if args[0] == "set-role" {
		if len(args) != 3 {
			return errors.New(usage)
		}
		save, action = store.SetRole, "updated"
	}
	role := store.Member
	if len(args) == 3 {
		switch args[2] {
		case "--viewer":
			role = store.Viewer
		case "--member":
			role = store.Member
		case "--admin":
			role = store.Admin
		default:
			return errors.New(usage)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := openCurrentArchive(ctx, getenv(databaseURL))
	if err != nil {
		return err
	}
	defer db.Close()
	user, err := save(ctx, db, args[1], role)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(output).Encode(struct {
		ID      pgtype.UUID `json:"id"`
		IsAdmin bool        `json:"is_admin"`
		Role    store.Role  `json:"role"`
	}{user.ID, user.Role == store.Admin, user.Role}); err != nil {
		return fmt.Errorf("%s user %s but could not write the result", action, user.ID.String())
	}
	return nil
}

func token(ctx context.Context, args []string, output io.Writer, getenv func(string) string) error {
	var id pgtype.UUID
	var expiry *time.Time
	switch {
	case args[0] == "revoke" && len(args) == 2:
		if err := id.Scan(args[1]); err != nil || !id.Valid || !strings.EqualFold(id.String(), args[1]) {
			return errors.New(usage)
		}
	case args[0] == "issue" && (len(args) == 3 || len(args) == 4):
		if len(args) == 4 {
			when, err := time.Parse(time.RFC3339, args[3])
			if err != nil || when.Nanosecond()%1000 != 0 {
				return errors.New("expiry requires an RFC 3339 instant with at most microsecond precision")
			}
			expiry = &when
		}
	default:
		return errors.New(usage)
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := openCurrentArchive(ctx, getenv(databaseURL))
	if err != nil {
		return err
	}
	defer db.Close()
	if args[0] == "revoke" {
		return store.RevokeToken(ctx, db, id)
	}
	id, secret, err := store.IssueToken(ctx, db, args[1], args[2], expiry)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(output).Encode(struct {
		ID    pgtype.UUID `json:"id"`
		Token string      `json:"token"`
	}{id, secret}); err != nil {
		// The write may be partial. Never echo the writer's error or secret.
		return fmt.Errorf("token issued but output failed, revoke ID %s", id.String())
	}
	return nil
}
