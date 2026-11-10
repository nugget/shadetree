// Package config reads the settings that Shadetree's commands share from the
// environment and fails closed on missing or invalid values.
package config

import (
	"errors"
	"fmt"
	"net"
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
)

// DefaultListen is the address `serve` listens on when ListenEnv is unset.
const DefaultListen = "127.0.0.1:8080"

// Serve holds the settings that only `serve` reads.
type Serve struct {
	// Listen is a loopback host:port. Until accounts arrive, Shadetree has no
	// sign-in, so it refuses any other address.
	Listen string
	// GarageName titles the pages; it is "Shadetree" when unset.
	GarageName string
}

// LoadServe reads the `serve` settings through getenv.
func LoadServe(getenv func(string) string) (Serve, error) {
	listen := getenv(ListenEnv)
	if listen == "" {
		listen = DefaultListen
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return Serve{}, fmt.Errorf("%s: %w", ListenEnv, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return Serve{}, fmt.Errorf("%s must be a loopback IP address and port, such as %s; Shadetree has no sign-in yet", ListenEnv, DefaultListen)
	}
	name := strings.TrimSpace(getenv(GarageNameEnv))
	if name == "" {
		name = "Shadetree"
	}
	return Serve{Listen: listen, GarageName: name}, nil
}
