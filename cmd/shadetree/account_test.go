package main

import (
	"bytes"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// migratedURL returns the URL of a fresh, migrated database.
func migratedURL(t *testing.T) string {
	t.Helper()
	url := dbtest.NewDatabase(t)
	if err := database.Migrate(t.Context(), dbtest.OpenPool(t, url), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return url
}

// run calls runme with only SHADETREE_DATABASE_URL set, and returns its
// output, log, and error.
func run(t *testing.T, url string, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := runme(t.Context(), &stdout, &stderr, args, mapEnv(map[string]string{config.DatabaseURLEnv: url}))
	return stdout.String(), stderr.String(), err
}

var tokenPattern = regexp.MustCompile(`^shadetree_([0-9a-f]{16})_[0-9a-f]{64}\n$`)

// linkPattern matches what user add and user reset print after any other
// line: when to use the link, and the link, whose secret it captures.
var linkPattern = regexp.MustCompile(`(?:^|\n)To set alice's password, open (?:this link|this path on Shadetree's address) ` +
	`before \d{4}-\d\d-\d\d \d\d:\d\dZ\. It works once\.\n(?:https://shadetree\.example)?/password\?token=([0-9a-f]{64})\n$`)

// TestAccountCommands walks a user and a token through their lifecycle.
func TestAccountCommands(t *testing.T) {
	t.Parallel()
	url := migratedURL(t)
	must := func(args ...string) string {
		t.Helper()
		out, log, err := run(t, url, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, log)
		}
		return out
	}
	fails := func(want string, args ...string) {
		t.Helper()
		if _, _, err := run(t, url, args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v error = %v, want one mentioning %q", args, err, want)
		}
	}

	fails("not found", "token", "create", "-name", "laptop", "alice")
	out, log, err := run(t, url, "user", "add", "-admin", "-name", "Alice Example", "alice")
	link := linkPattern.FindStringSubmatch(out)
	if err != nil || !strings.HasPrefix(out, "Added user alice.\nTo set alice's password, open this path") || link == nil {
		t.Fatalf("user add = %q, %v; want the user added and a password link's path", out, err)
	}
	accounts := account.New(dbtest.OpenPool(t, url), account.Options{})
	if name, err := accounts.PasswordLink(t.Context(), link[1]); err != nil || name != "alice" {
		t.Fatalf("PasswordLink(printed link) = %q, %v; want alice", name, err)
	}
	// With a public URL, user reset prints the whole link, and only the
	// newest link works.
	var stdout, stderr bytes.Buffer
	if err := runme(t.Context(), &stdout, &stderr, []string{"user", "reset", "alice"}, mapEnv(map[string]string{
		config.DatabaseURLEnv: url, config.PublicURLEnv: "https://shadetree.example/"})); err != nil {
		t.Fatalf("user reset: %v\n%s", err, stderr.String())
	}
	reset := linkPattern.FindStringSubmatch(stdout.String())
	if !strings.HasPrefix(stdout.String(), "To set alice's password, open this link") || reset == nil ||
		!strings.Contains(stdout.String(), "\nhttps://shadetree.example/password?token=") {
		t.Fatalf("user reset output = %q, want a whole link", stdout.String())
	}
	if _, err := accounts.PasswordLink(t.Context(), link[1]); !errors.Is(err, account.ErrInvalidLink) {
		t.Fatalf("PasswordLink(replaced link) error = %v, want ErrInvalidLink", err)
	}
	for _, secret := range []string{link[1], reset[1]} {
		if strings.Contains(log+stderr.String(), secret) {
			t.Fatalf("the log holds a password link:\n%s%s", log, stderr.String())
		}
	}
	fails("not found", "user", "reset", "nobody")
	fails("already exists", "user", "add", "alice")

	out, log, err = run(t, url, "token", "create", "-name", "laptop", "-expires", "30d", "alice")
	if err != nil {
		t.Fatalf("token create: %v\n%s", err, log)
	}
	match := tokenPattern.FindStringSubmatch(out)
	if match == nil {
		t.Fatalf("token create output = %q, want exactly one token", out)
	}
	token, publicID := strings.TrimSpace(out), match[1]
	if strings.Contains(log, token[len(token)-64:]) {
		t.Fatalf("token create logged the secret:\n%s", log)
	}
	if !strings.Contains(log, `"token":"`+publicID+`"`) {
		t.Errorf("token create log does not name public ID %s:\n%s", publicID, log)
	}
	// The printed token must authenticate.
	principal, err := accounts.Authenticate(t.Context(), token)
	if err != nil || principal.Username != "alice" || !principal.Admin {
		t.Fatalf("Authenticate(printed token) = %+v, %v; want admin alice", principal, err)
	}

	list := must("token", "list")
	for _, want := range []string{"ID", publicID, "alice", "laptop", "active"} {
		if !strings.Contains(list, want) {
			t.Errorf("token list lacks %q:\n%s", want, list)
		}
	}
	if strings.Contains(list, token[len(token)-64:]) {
		t.Fatalf("token list shows the secret:\n%s", list)
	}
	if users := must("user", "list"); !strings.Contains(users, "alice") || !strings.Contains(users, "Alice Example") || !strings.Contains(users, "true") {
		t.Errorf("user list = %q, want alice, her name, and admin true", users)
	}
	if out := must("token", "revoke", publicID); out != "Revoked token "+publicID+".\n" {
		t.Errorf("token revoke output = %q", out)
	}
	if list := must("token", "list", "alice"); !strings.Contains(list, "revoked") {
		t.Errorf("token list after revoke = %q, want it revoked", list)
	}
	// A leaked token can be revoked by pasting it whole, without its secret
	// reaching the output or the log.
	leaked := strings.TrimSpace(must("token", "create", "-name", "leaked", "alice"))
	leakedID := tokenPattern.FindStringSubmatch(leaked + "\n")[1]
	out, log, err = run(t, url, "token", "revoke", leaked)
	if err != nil || out != "Revoked token "+leakedID+".\n" {
		t.Fatalf("token revoke <whole token> = %q, %v; want token %s revoked", out, err, leakedID)
	}
	if strings.Contains(out+log, leaked[len(leaked)-64:]) {
		t.Fatalf("token revoke repeated the secret:\n%s%s", out, log)
	}
	must("token", "create", "-name", "script", "alice")
	if out := must("user", "disable", "alice"); out != "Disabled user alice, revoked 1 token, and ended 0 sessions.\n" {
		t.Errorf("user disable output = %q", out)
	}
	if users := must("user", "list"); !strings.Contains(users, "disabled") {
		t.Errorf("user list after disable = %q, want alice disabled", users)
	}
	if out := must("user", "revoke-all"); out != "Revoked 0 tokens and ended 0 sessions and every password link.\n" {
		t.Errorf("user revoke-all output = %q", out)
	}
}

// TestAccountCommandsRefuse covers arguments and databases the commands
// must refuse.
func TestAccountCommandsRefuse(t *testing.T) {
	t.Parallel()
	url := migratedURL(t)
	unmigrated := dbtest.NewDatabase(t)
	tests := []struct {
		name string
		url  string
		args []string
		want string
	}{
		{name: "no subcommand", url: url, args: []string{"user"}, want: "usage"},
		{name: "unknown subcommand", url: url, args: []string{"token", "mint", "alice"}, want: "usage"},
		{name: "flag after the username", url: url, args: []string{"user", "add", "alice", "-admin"}, want: "usage"},
		{name: "no token name", url: url, args: []string{"token", "create", "alice"}, want: "token name is required"},
		{name: "bad lifetime", url: url, args: []string{"token", "create", "-name", "x", "-expires", "90x", "alice"}, want: "-expires"},
		{name: "zero days", url: url, args: []string{"token", "create", "-name", "x", "-expires", "0d", "alice"}, want: "-expires"},
		{name: "lifetime too long", url: url, args: []string{"token", "create", "-name", "x", "-expires", "400d", "alice"}, want: "outside"},
		{name: "unmigrated database", url: unmigrated, args: []string{"user", "list"}, want: "no migrations"},
		{name: "no database URL", url: "", args: []string{"user", "list"}, want: config.DatabaseURLEnv},
		{name: "reset without a username", url: url, args: []string{"user", "reset"}, want: "usage"},
	}
	if _, _, err := run(t, url, "user", "add", "alice"); err != nil {
		t.Fatalf("user add: %v", err)
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := run(t, test.url, test.args...)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("%v error = %v, want one mentioning %q", test.args, err, test.want)
			}
		})
	}
}

// TestAccountCommandsDoNotEchoArguments checks that a token pasted into the
// wrong place never reaches the error, which runme logs.
func TestAccountCommandsDoNotEchoArguments(t *testing.T) {
	t.Parallel()
	secret := strings.Repeat("5e", 32)
	token := "shadetree_0123456789abcdef_" + secret
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "as a flag value", args: []string{"user", "add", "-admin=" + token, "alice"}, want: "flag"},
		{name: "as an unknown flag", args: []string{"token", "list", "-" + token}, want: "flag"},
		{name: "as an unknown revoke flag", args: []string{"token", "revoke", "-" + token}, want: "flag"},
		{name: "as a lifetime", args: []string{"token", "create", "-name", "x", "-expires", token, "alice"}, want: "-expires"},
		{name: "as a lifetime in days", args: []string{"token", "create", "-name", "x", "-expires", token + "d", "alice"}, want: "-expires"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, log, err := run(t, "", test.args...)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want one mentioning %q", err, test.want)
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(log, secret) {
				t.Errorf("the error or log repeats the token's secret: %v\n%s", err, log)
			}
		})
	}
}
