// Package config reads Shadetree's settings from environment variables and
// fails closed: a required setting has no default, and a missing or invalid
// value is an error rather than a guess.
//
// [Load] reads the settings that `serve` and `import` share, the database URL
// and garage timezone. [LoadServe] reads the optional settings that only
// `serve` uses and refuses a listen address that is not loopback unless a
// public URL pins `serve` to one host name behind a proxy. Both take
// a getenv function, normally [os.Getenv], so callers and tests supply the
// environment explicitly. An import source's database URL is read by the
// import command that uses it, not here.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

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
	databaseURL := getenv(DatabaseURLEnv)
	if databaseURL == "" {
		return Config{}, fmt.Errorf("%s is required", DatabaseURLEnv)
	}
	location, err := loadLocation(getenv(TimezoneEnv))
	if err != nil {
		return Config{}, err
	}
	return Config{DatabaseURL: databaseURL, Location: location}, nil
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

// Names of the environment variables that [LoadServe] reads. All are
// optional.
const (
	// ListenEnv names the address `serve` listens on; see [Serve.Listen].
	ListenEnv = "SHADETREE_LISTEN"
	// GarageNameEnv names the garage name that titles the pages.
	GarageNameEnv = "SHADETREE_GARAGE_NAME"
	// PublicURLEnv names the URL people use to reach `serve` through a
	// reverse proxy; see [Serve.PublicHost].
	PublicURLEnv = "SHADETREE_PUBLIC_URL"
)

// DefaultListen is the address `serve` listens on when [ListenEnv] is unset or
// empty.
const DefaultListen = "127.0.0.1:8080"

// Serve holds the settings that only `serve` reads.
type Serve struct {
	// Listen is a host:port to listen on. Until accounts arrive, Shadetree has
	// no sign-in, so LoadServe accepts only a literal loopback IP address, such
	// as 127.0.0.1 or [::1], unless PublicHost is set for a reverse proxy in
	// another container. Without PublicHost it refuses any other host,
	// including host names such as localhost and an empty host that would
	// listen on every interface. The port must be decimal digits naming a port
	// from 1 to 65535, so a missing or zero port, which would listen on an
	// ephemeral port, and a service name such as http are refused.
	Listen string
	// GarageName titles the pages. LoadServe trims surrounding white space
	// and uses "Shadetree" when nothing remains.
	GarageName string
	// PublicHost is the host name from PublicURLEnv, such as a tailnet-only
	// name that a reverse proxy routes to Shadetree, or "" when unset.
	// Requests may use it as well as localhost and loopback addresses.
	PublicHost string
}

// LoadServe reads [ListenEnv], [GarageNameEnv], and [PublicURLEnv] through
// getenv, normally [os.Getenv]. It uses [DefaultListen] when ListenEnv is unset
// or empty, and sets GarageName and PublicHost as described on [Serve]. It
// returns an error naming ListenEnv when the address is not host:port, when
// its host is not a loopback IP address and PublicURLEnv is unset, or when its
// port is not a number from 1 to 65535, and one naming PublicURLEnv when that
// URL is not an http or https URL with only a host and optional port.
func LoadServe(getenv func(string) string) (Serve, error) {
	listen := getenv(ListenEnv)
	if listen == "" {
		listen = DefaultListen
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return Serve{}, fmt.Errorf("%s: %w", ListenEnv, err)
	}
	publicHost, err := publicHost(getenv(PublicURLEnv))
	if err != nil {
		return Serve{}, err
	}
	if ip := net.ParseIP(host); (ip == nil || !ip.IsLoopback()) && publicHost == "" {
		return Serve{}, fmt.Errorf("%s must be a loopback IP address and port, such as %s, unless %s is set; Shadetree has no sign-in yet",
			ListenEnv, DefaultListen, PublicURLEnv)
	}
	if err := checkPort(port); err != nil {
		return Serve{}, fmt.Errorf("%s: %w", ListenEnv, err)
	}
	name := strings.TrimSpace(getenv(GarageNameEnv))
	if name == "" {
		name = "Shadetree"
	}
	return Serve{Listen: listen, GarageName: name, PublicHost: publicHost}, nil
}

// publicHost returns the host name of an http or https URL with no path,
// query, or credentials, or "" when raw is empty.
func publicHost(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" ||
		parsed.User != nil || strings.Trim(parsed.Path, "/") != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("%s must be an http or https URL with only a host and optional port, such as https://shadetree.example.ts.net", PublicURLEnv)
	}
	return strings.ToLower(parsed.Hostname()), nil
}

// checkPort requires a port number from 1 to 65535 in decimal digits.
// net.Listen would read an empty port or 0 as a request for an ephemeral port
// and resolve a service name, so both would hide a misconfiguration.
func checkPort(port string) error {
	// ParseUint with base 10 accepts only digits: no sign, prefix, or
	// separator.
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return fmt.Errorf("port %q must be a number from 1 to 65535", port)
	}
	return nil
}
