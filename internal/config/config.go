// Package config reads the settings that Shadetree's commands share from the
// environment and fails closed on missing or invalid values.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// Environment variable names.
const (
	DatabaseURLEnv = "SHADETREE_DATABASE_URL"
	TimezoneEnv    = "SHADETREE_TIMEZONE"
)

// Config holds the settings that `serve` and `import` share.
type Config struct {
	// DatabaseURL is the Shadetree database's connection URL. It can hold a
	// password, so it never appears in errors or logs.
	DatabaseURL string
	// Location is the garage timezone, used to read a source's naive local
	// times and dates.
	Location *time.Location
}

// Load reads the configuration through getenv, normally os.Getenv.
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
// as UTC and "Local" as the host's zone, so both are refused.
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

// Settings that only `serve` reads.
const (
	ListenEnv     = "SHADETREE_LISTEN"
	GarageNameEnv = "SHADETREE_GARAGE_NAME"
	PublicURLEnv  = "SHADETREE_PUBLIC_URL"
)

// DefaultListen is the address `serve` listens on when ListenEnv is unset.
const DefaultListen = "127.0.0.1:8080"

// Serve holds the settings that only `serve` reads.
type Serve struct {
	// Listen is the host:port to listen on. Until accounts arrive, Shadetree
	// has no sign-in, so it is a loopback address unless PublicHost is set.
	Listen string
	// GarageName titles the pages; it is "Shadetree" when unset.
	GarageName string
	// PublicHost is the host name from PublicURLEnv, such as a tailnet-only
	// name that a reverse proxy routes to Shadetree, or "" when unset.
	// Requests may use it as well as localhost and loopback addresses.
	PublicHost string
}

// LoadServe reads the `serve` settings through getenv. A listen address other
// than loopback, which a reverse proxy in another container needs, requires a
// public URL, so that only requests for that one name are answered.
func LoadServe(getenv func(string) string) (Serve, error) {
	listen := getenv(ListenEnv)
	if listen == "" {
		listen = DefaultListen
	}
	host, _, err := net.SplitHostPort(listen)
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
