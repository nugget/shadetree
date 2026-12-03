// Package config reads Shadetree's settings from environment variables and
// fails closed: a required setting has no default, and a missing or invalid
// value is an error rather than a guess.
//
// [Load] reads the settings that `serve` and `import` share, the database URL
// and garage timezone, and [LoadDatabaseURL] reads the database URL alone for
// the administrative commands, and [LoadPublicURL] the address at which
// they say people reach Shadetree. [LoadServe] reads the optional settings
// that only `serve` uses: its listen address, which defaults to loopback,
// an optional one for the API alone, the file store's directory,
// without which `serve` keeps no files, and turns on the scanner that copies
// documents from paperless-ngx into that store. All take a getenv function,
// normally [os.Getenv], so callers and tests supply the environment
// explicitly. An import source's database URL is read by the import command
// that uses it, not here.
//
// No error about the database URL, the data directory, or a paperless-ngx
// setting repeats its value, which may be a secret or anything pasted into
// the wrong variable; each names the variable instead.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// PublicURLEnv names the address at which people reach Shadetree, such as
// https://shadetree.example.com; see [LoadPublicURL].
const PublicURLEnv = "SHADETREE_PUBLIC_URL"

// LoadPublicURL reads [PublicURLEnv] through getenv and returns it without
// a trailing slash, or "" when it is unset or empty. Links that the
// administrative commands print start with it. It must be an http or https
// URL with a host and nothing after it but an optional slash, and an error
// that names the variable, without its value, says so.
func LoadPublicURL(getenv func(string) string) (string, error) {
	raw := getenv(PublicURLEnv)
	if raw == "" {
		return "", nil
	}
	// url.Parse drops an empty fragment, so a bare # is looked for in the
	// text: a link printed after it would never reach the server.
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", fmt.Errorf("%s must be an http or https URL with a host and no path, such as https://shadetree.example.com",
			PublicURLEnv)
	}
	return strings.TrimSuffix(raw, "/"), nil
}

// Names of the environment variables that [Load] reads. Both are required.
const (
	// DatabaseURLEnv names the PostgreSQL connection URL for the Shadetree
	// database.
	DatabaseURLEnv = "SHADETREE_DATABASE_URL"
	// TimezoneEnv names the garage timezone, an IANA name such as
	// "America/Chicago".
	TimezoneEnv = "SHADETREE_TIMEZONE"
)

// Config holds the settings that `serve` and `import` share. [Load] returns
// it with every field set.
type Config struct {
	// DatabaseURL is the Shadetree database's connection URL, exactly as set.
	// It can hold a password, so it never appears in errors or logs. Load
	// checks only that it is non-empty; opening the database parses it.
	DatabaseURL string
	// Location is the garage timezone. Importers read a source's naive local
	// times and dates in it, and pages show times in it. Load never sets it
	// to nil or [time.Local].
	Location *time.Location
}

// Load reads [DatabaseURLEnv] and [TimezoneEnv] through getenv, normally
// [os.Getenv]. It returns an error that names the variable when either is
// unset or empty, checking DatabaseURLEnv first, or when the timezone is
// "Local" or not a known IANA name; an unknown name's error wraps the one from
// [time.LoadLocation]. No error includes the database URL.
func Load(getenv func(string) string) (Config, error) {
	databaseURL, err := LoadDatabaseURL(getenv)
	if err != nil {
		return Config{}, err
	}
	location, err := loadLocation(getenv(TimezoneEnv))
	if err != nil {
		return Config{}, err
	}
	return Config{DatabaseURL: databaseURL, Location: location}, nil
}

// LoadDatabaseURL reads [DatabaseURLEnv] alone through getenv, for commands
// that need the database but not the garage timezone. It returns an error
// naming the variable when it is unset or empty; no error includes the URL.
func LoadDatabaseURL(getenv func(string) string) (string, error) {
	databaseURL := getenv(DatabaseURLEnv)
	if databaseURL == "" {
		return "", fmt.Errorf("%s is required", DatabaseURLEnv)
	}
	return databaseURL, nil
}

// loadLocation requires an IANA timezone name. time.LoadLocation would read ""
// as UTC and "Local" as the host's zone, so both are refused: the garage
// timezone must not change with the container or machine Shadetree runs on.
func loadLocation(name string) (*time.Location, error) {
	if name == "" {
		return nil, fmt.Errorf("%s is required", TimezoneEnv)
	}
	if name == "Local" {
		return nil, errors.New(TimezoneEnv + ` must be an IANA timezone name, not "Local"`)
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", TimezoneEnv, err)
	}
	return location, nil
}

// Names of the environment variables that [LoadServe] reads besides the
// paperless-ngx scanner's. All are optional.
const (
	// ListenEnv names the address `serve` listens on; see [Serve.Listen].
	ListenEnv = "SHADETREE_LISTEN"
	// APIListenEnv names an address where `serve` also answers the API
	// alone; see [Serve.APIListen].
	APIListenEnv = "SHADETREE_API_LISTEN"
	// GarageNameEnv names the garage name that titles the pages.
	GarageNameEnv = "SHADETREE_GARAGE_NAME"
	// DataDirEnv names the directory that holds the file store; see
	// [Serve.DataDir].
	DataDirEnv = "SHADETREE_DATA_DIR"
)

// DefaultListen is the address `serve` listens on when [ListenEnv] is unset or
// empty.
const DefaultListen = "127.0.0.1:8080"

// Serve holds the settings that only `serve` reads.
type Serve struct {
	// Listen is the host:port where serve answers the pages, which need a
	// signed-in browser, the API, which needs a token, and the health check.
	// Its host is a literal IP address, such as 127.0.0.1 or [::1], or
	// empty to listen on every interface; a host name, even localhost, is
	// refused, so the address never depends on name resolution. The port
	// must be decimal digits naming a port from 1 to 65535, so a missing or
	// zero port, which would listen on an ephemeral port, and a service name
	// such as http are refused.
	Listen string
	// APIListen is empty, or a host:port where serve also listens and answers
	// only the API, never the pages, for a proxy that should expose the API
	// alone. Its host and port follow Listen's rules, and its port must
	// differ from Listen's.
	APIListen string
	// GarageName titles the pages. LoadServe trims surrounding white space
	// and uses "Shadetree" when nothing remains.
	GarageName string
	// DataDir is empty, when serve keeps no files, or the directory that
	// holds the file store; see package
	// [github.com/nugget/shadetree/internal/files]. It is an absolute path
	// with no trailing slash, repeated slash, or . or .. element, so it
	// names one directory, whatever the working directory, in one spelling.
	// It is never /, where the store's tmp/ would be the system's /tmp.
	DataDir string
	// Paperless is nil when the paperless-ngx scanner is off, and otherwise
	// its settings. It is set only when DataDir is, since the scanner
	// copies into the file store.
	Paperless *Paperless
}

// LoadServe reads [ListenEnv], [APIListenEnv], [GarageNameEnv],
// [DataDirEnv], and the paperless-ngx scanner's variables, such as
// [PaperlessURLEnv], through getenv, normally [os.Getenv]. It uses
// [DefaultListen] when ListenEnv is unset or empty, and sets GarageName as
// described on [Serve]. It returns an error naming ListenEnv or APIListenEnv
// when that address breaks the rules on [Serve.Listen] or
// [Serve.APIListen], an error naming
// DataDirEnv when that directory breaks the rules on [Serve.DataDir], and
// an error naming the variable when a scanner setting breaks the rules on
// [Paperless], is missing while PaperlessURLEnv is set, or is set without
// it. PaperlessURLEnv without DataDirEnv is an error too. It checks only
// what the values say; serve opens the directory, and the scanner's first
// pass is the first to reach paperless-ngx.
func LoadServe(getenv func(string) string) (Serve, error) {
	listen := getenv(ListenEnv)
	if listen == "" {
		listen = DefaultListen
	}
	listenPort, err := checkListen(ListenEnv, listen)
	if err != nil {
		return Serve{}, err
	}
	apiListen := getenv(APIListenEnv)
	if apiListen != "" {
		apiPort, err := checkListen(APIListenEnv, apiListen)
		if err != nil {
			return Serve{}, err
		}
		// Ports compare as numbers, since 08080 and 8080 are one port.
		if apiPort == listenPort {
			return Serve{}, fmt.Errorf("%s must use a different port from %s", APIListenEnv, ListenEnv)
		}
	}
	name := strings.TrimSpace(getenv(GarageNameEnv))
	if name == "" {
		name = "Shadetree"
	}
	dataDir := getenv(DataDirEnv)
	if err := checkDataDir(dataDir); err != nil {
		return Serve{}, err
	}
	scanner, err := loadPaperless(getenv, dataDir)
	if err != nil {
		return Serve{}, err
	}
	return Serve{Listen: listen, APIListen: apiListen, GarageName: name, DataDir: dataDir, Paperless: scanner}, nil
}

// checkListen applies the rules on [Serve.Listen] to address, which the
// variable env holds, and returns its port.
func checkListen(env, address string) (uint64, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", env, err)
	}
	if host != "" && net.ParseIP(host) == nil {
		return 0, fmt.Errorf("%s must be a literal IP address and port, such as %s, or a port alone such as :8080",
			env, DefaultListen)
	}
	n, err := checkPort(port)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", env, err)
	}
	return n, nil
}

// checkDataDir applies the rules on [Serve.DataDir] to dir. Its errors never
// repeat dir, which may be anything pasted into the wrong variable.
func checkDataDir(dir string) error {
	switch {
	case dir == "":
		return nil
	case !filepath.IsAbs(dir):
		return errors.New(DataDirEnv + " must be an absolute path, such as /data")
	case filepath.Clean(dir) != dir:
		return errors.New(DataDirEnv + " must have no trailing slash, repeated slash, or . or .. element")
	case dir == string(filepath.Separator):
		return errors.New(DataDirEnv + " must not be the root directory; give the file store a directory of its own")
	}
	return nil
}

// checkPort requires a port number from 1 to 65535 in decimal digits, and
// returns it. net.Listen would read an empty port or 0 as a request for an
// ephemeral port and resolve a service name, so both would hide a
// misconfiguration.
func checkPort(port string) (uint64, error) {
	// ParseUint with base 10 accepts only digits: no sign, prefix, or
	// separator.
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("port %q must be a number from 1 to 65535", port)
	}
	return n, nil
}
