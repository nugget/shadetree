package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

func guestCommand(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	enable := slices.Equal(args, []string{"enable", "--acknowledge-unrestricted-reads"})
	if !enable && !slices.Equal(args, []string{"disable"}) {
		return errors.New(usage)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := openCurrentArchive(ctx, getenv(databaseURL))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := store.SetGuestAccess(ctx, db, enable); err != nil {
		return err
	}
	message := "Guest access disabled. Remove SHADETREE_GUEST_ACCESS before restarting."
	if enable {
		message = "Guest access authorized. With SHADETREE_GUEST_ACCESS=enabled, anyone who can connect to this Shadetree server can read the entire fleet and download original files."
	}
	if _, err := fmt.Fprintln(out, message); err != nil {
		return fmt.Errorf("guest access changed but could not write the result: %w", err)
	}
	return nil
}
