package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/web"
)

// openAccounts opens the database that SHADETREE_DATABASE_URL names and
// requires its schema to match this binary, without migrating it, so an
// administrative command run from a newer checkout never migrates a deployed
// database ahead of its server. It returns the account service and a
// function that closes the pool.
func openAccounts(ctx context.Context, getenv func(string) string) (*account.Service, func(), error) {
	url, err := config.LoadDatabaseURL(getenv)
	if err != nil {
		return nil, nil, err
	}
	pool, err := database.Open(ctx, url)
	if err != nil {
		return nil, nil, fmt.Errorf("open Shadetree database: %w", err)
	}
	if err := database.RequireCurrent(ctx, pool); err != nil {
		pool.Close()
		return nil, nil, err
	}
	return account.New(pool, account.Options{}), pool.Close, nil
}

// newFlags returns a flag set whose parse errors are returned rather than
// printed, so they reach stderr as the one "command failed" event.
func newFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

// parseArgs parses args into flags and requires exactly want positional
// arguments after them. Flags must come first, so a flag after a positional
// argument is refused rather than silently read as one.
func parseArgs(flags *flag.FlagSet, args []string, want int) error {
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != want {
		return errors.New(usage)
	}
	return nil
}

// parseFlags parses args into flags. Its error names the command but not
// the flag or value that failed, which the flag package's own errors quote,
// because a mistyped argument can be a pasted token and runme logs the error.
func parseFlags(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%s: unknown flag, or a flag value that does not parse; %s", flags.Name(), usage)
	}
	return nil
}

// runUser runs `user add`, `user reset`, `user list`, `user disable`, and
// `user revoke-all`.
func runUser(ctx context.Context, args []string, output io.Writer, logger *slog.Logger, getenv func(string) string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	flags := newFlags("user " + args[0])
	switch args[0] {
	case "add":
		admin := flags.Bool("admin", false, "make the user an administrator")
		name := flags.String("name", "", "the user's display name")
		if err := parseArgs(flags, args[1:], 1); err != nil {
			return err
		}
		// Read first, so a bad setting can't leave a user without a link.
		publicURL, err := config.LoadPublicURL(getenv)
		if err != nil {
			return err
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		user, err := accounts.AddUser(ctx, flags.Arg(0), *name, *admin)
		if err != nil {
			return err
		}
		logger.InfoContext(ctx, "user added", "username", user.Username, "admin", user.Admin)
		if err := writeLine(output, "Added user %s.", user.Username); err != nil {
			return err
		}
		return writePasswordLink(ctx, output, logger, accounts, publicURL, user.Username)
	case "reset":
		if err := parseArgs(flags, args[1:], 1); err != nil {
			return err
		}
		publicURL, err := config.LoadPublicURL(getenv)
		if err != nil {
			return err
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		return writePasswordLink(ctx, output, logger, accounts, publicURL, flags.Arg(0))
	case "list":
		if err := parseArgs(flags, args[1:], 0); err != nil {
			return err
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		users, err := accounts.Users(ctx)
		if err != nil {
			return err
		}
		return writeUsers(output, users)
	case "disable":
		if err := parseArgs(flags, args[1:], 1); err != nil {
			return err
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		ended, err := accounts.DisableUser(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		logger.InfoContext(ctx, "user disabled", "username", flags.Arg(0), "tokens_revoked", ended.Tokens,
			"sessions_ended", ended.Sessions)
		return writeLine(output, "Disabled user %s, revoked %s, and ended %s.", flags.Arg(0),
			count(ended.Tokens, "token"), count(ended.Sessions, "session"))
	case "revoke-all":
		if err := parseArgs(flags, args[1:], 0); err != nil {
			return err
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		ended, err := accounts.RevokeAll(ctx)
		if err != nil {
			return err
		}
		logger.InfoContext(ctx, "all tokens revoked", "tokens_revoked", ended.Tokens, "sessions_ended", ended.Sessions)
		return writeLine(output, "Revoked %s and ended %s and every password link.", count(ended.Tokens, "token"),
			count(ended.Sessions, "session"))
	default:
		return errors.New(usage)
	}
}

// runToken runs `token create`, `token list`, and `token revoke`.
func runToken(ctx context.Context, args []string, output io.Writer, logger *slog.Logger, getenv func(string) string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	flags := newFlags("token " + args[0])
	switch args[0] {
	case "create":
		name := flags.String("name", "", "what the token is for, such as laptop")
		expires := flags.String("expires", "90d", "lifetime: days such as 90d, or a duration such as 12h")
		if err := parseArgs(flags, args[1:], 1); err != nil {
			return err
		}
		lifetime, err := parseLifetime(*expires)
		if err != nil {
			return err
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		issued, err := accounts.CreateToken(ctx, flags.Arg(0), *name, lifetime)
		if err != nil {
			return err
		}
		logger.InfoContext(ctx, "token created", "username", flags.Arg(0), "token", issued.PublicID,
			"name", strings.TrimSpace(*name), "expires_at", issued.ExpiresAt)
		// The token alone, so a script can capture it. This is its only copy.
		return writeLine(output, "%s", issued.Token)
	case "list":
		if err := parseFlags(flags, args[1:]); err != nil {
			return err
		}
		if flags.NArg() > 1 {
			return errors.New(usage)
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		tokens, err := accounts.Tokens(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		return writeTokens(output, tokens, time.Now())
	case "revoke":
		if err := parseArgs(flags, args[1:], 1); err != nil {
			return err
		}
		accounts, done, err := openAccounts(ctx, getenv)
		if err != nil {
			return err
		}
		defer done()
		publicID, err := accounts.RevokeToken(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		logger.InfoContext(ctx, "token revoked", "token", publicID)
		return writeLine(output, "Revoked token %s.", publicID)
	default:
		return errors.New(usage)
	}
}

// errLifetime refuses an -expires value without repeating it, because it can
// be a token pasted into the wrong place and runme logs the error.
var errLifetime = errors.New("-expires must be a whole number of days, such as 90d, or a duration, such as 12h")

// parseLifetime reads a token lifetime: a whole number of days such as
// "90d", or a duration that [time.ParseDuration] accepts, such as "12h".
// [account.Service.CreateToken] enforces the bounds.
func parseLifetime(text string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(text, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 16)
		if err != nil || n == 0 {
			return 0, errLifetime
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	lifetime, err := time.ParseDuration(text)
	if err != nil {
		return 0, errLifetime
	}
	return lifetime, nil
}

// count says how many of noun there are, such as "1 token" or "2 tokens".
func count(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.FormatInt(n, 10) + " " + noun + "s"
}

// writePasswordLink issues a link that sets username's password and prints
// it, after publicURL, or as a path for the operator to put after
// Shadetree's address when publicURL is empty. It logs the issue, never
// the link.
func writePasswordLink(ctx context.Context, output io.Writer, logger *slog.Logger, accounts *account.Service,
	publicURL, username string) error {
	link, err := accounts.CreatePasswordLink(ctx, username)
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "password link created", "username", link.Username, "expires_at", link.ExpiresAt)
	where := "this link"
	if publicURL == "" {
		where = "this path on Shadetree's address"
	}
	return writeLine(output, "To set %s's password, open %s before %s. It works once.\n%s%s", link.Username, where,
		formatTime(link.ExpiresAt), publicURL, web.PasswordLinkPath(link.Secret))
}

func writeLine(output io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(output, format+"\n", args...); err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}

// writeUsers prints users as a table, in the order given.
func writeUsers(output io.Writer, users []account.User) error {
	rows := make([][]string, 0, len(users))
	for _, u := range users {
		state := "active"
		if u.DisabledAt != nil {
			state = "disabled " + formatTime(*u.DisabledAt)
		}
		rows = append(rows, []string{u.Username, orDash(u.DisplayName), strconv.FormatBool(u.Admin), formatTime(u.CreatedAt), state})
	}
	return writeTable(output, []string{"USERNAME", "NAME", "ADMIN", "CREATED", "STATE"}, rows)
}

// writeTokens prints tokens as a table, in the order given, with each one's
// state as of now. It never prints a secret, since the tokens hold none.
func writeTokens(output io.Writer, tokens []account.Token, now time.Time) error {
	rows := make([][]string, 0, len(tokens))
	for _, t := range tokens {
		state := "active"
		switch {
		case t.RevokedAt != nil:
			state = "revoked " + formatTime(*t.RevokedAt)
		case !now.Before(t.ExpiresAt):
			state = "expired"
		}
		lastUsed := "never"
		if t.LastUsedAt != nil {
			lastUsed = formatTime(*t.LastUsedAt)
		}
		rows = append(rows, []string{t.PublicID, t.Username, t.Name, formatTime(t.CreatedAt), formatTime(t.ExpiresAt), lastUsed, state})
	}
	return writeTable(output, []string{"ID", "USER", "NAME", "CREATED", "EXPIRES", "LAST USED", "STATE"}, rows)
}

// writeTable prints a header and rows as space-aligned columns.
func writeTable(output io.Writer, header []string, rows [][]string) error {
	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	for _, row := range append([][]string{header}, rows...) {
		if _, err := fmt.Fprintln(table, strings.Join(row, "\t")); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
	}
	if err := table.Flush(); err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}

// formatTime shows a time in UTC to the minute.
func formatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04Z")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
