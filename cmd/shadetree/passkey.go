package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/store"
)

func webSite(getenv func(string) string) (*passkey.Site, error) {
	site, err := passkey.New(getenv("SHADETREE_WEB_ORIGIN"))
	if err != nil {
		return nil, fmt.Errorf("SHADETREE_WEB_ORIGIN: %w", err)
	}
	return site, nil
}

func enrollment(ctx context.Context, action, target string, out io.Writer, getenv func(string) string) error {
	var id pgtype.UUID
	var site *passkey.Site
	switch action {
	case "invite", "recover":
		var err error
		site, err = webSite(getenv)
		if err != nil {
			return err
		}
		if site == nil {
			return errors.New("set SHADETREE_WEB_ORIGIN to issue enrollment links")
		}
	case "revoke-link":
		if id.Scan(target) != nil || !id.Valid || !strings.EqualFold(id.String(), target) {
			return errors.New(usage)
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
	if action == "revoke-link" {
		return store.RevokeLink(ctx, db, id)
	}
	id, secret, expires, err := store.Provision(ctx, db, site, target, action == "recover")
	if err != nil {
		return err
	}
	// Fragments stay out of HTTP request targets and proxy access logs.
	if err := json.NewEncoder(out).Encode(struct {
		ID      pgtype.UUID `json:"id"`
		URL     string      `json:"url"`
		Expires time.Time   `json:"expires"`
	}{id, site.Origin() + "/api/v1/auth/#" + secret, expires}); err != nil {
		return fmt.Errorf("enrollment link issued but output failed, revoke ID %s", id.String())
	}
	return nil
}
