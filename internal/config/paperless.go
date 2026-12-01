package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Names of the environment variables that configure the paperless-ngx
// scanner, which [LoadServe] reads. Setting [PaperlessURLEnv] turns the
// scanner on and requires the other three. While it is unset or empty,
// setting any of the others is an error, since a half-configured scanner
// is more likely a mistake than a choice.
const (
	// PaperlessURLEnv names paperless-ngx's address; see [Paperless.URL].
	PaperlessURLEnv = "SHADETREE_PAPERLESS_URL"
	// PaperlessAddressEnv names the IP address and port that the scanner
	// dials; see [Paperless.Address].
	PaperlessAddressEnv = "SHADETREE_PAPERLESS_ADDRESS"
	// PaperlessTokenEnv names the scanner's paperless-ngx API token; see
	// [Paperless.Token].
	PaperlessTokenEnv = "SHADETREE_PAPERLESS_TOKEN"
	// PaperlessTagsEnv names the tags whose documents the scanner copies;
	// see [Paperless.Tags].
	PaperlessTagsEnv = "SHADETREE_PAPERLESS_TAGS"
)

// maxPaperlessTags is the most tag IDs that [PaperlessTagsEnv] may list. A
// few tags describe what intake wants; a long list is more likely a
// mistake.
const maxPaperlessTags = 20

// Paperless holds the settings of the scanner that copies documents from
// paperless-ngx. Package paperless checks them again when it builds its
// client, so a setting that slipped past these rules still never runs.
type Paperless struct {
	// URL is paperless-ngx's address: https, with a host name or an IP
	// address, and no user info, query, or fragment. Its path, if any, is
	// the prefix that paperless-ngx is served under. TLS verifies the
	// certificate against its host name, and requests name it as their
	// Host.
	URL *url.URL
	// Address is the literal IP address and port that every connection
	// dials instead of looking URL's host up, so the scanner depends on no
	// name lookup, which the example stack's container can't make. It is
	// never unspecified, as 0.0.0.0, ::, :: with a zone, and the IPv4-mapped
	// ::ffff:0.0.0.0 are, and its port is never 0.
	Address netip.AddrPort
	// Token is the API token of the paperless-ngx user that the scanner
	// reads as: 40 lowercase hex digits, as paperless-ngx issues them. Like
	// [Config.DatabaseURL], it never appears in errors or logs.
	Token string
	// Tags are the IDs of the paperless-ngx tags whose documents the
	// scanner copies: 1 to 20 distinct positive IDs, in the order given.
	Tags []int64
}

// loadPaperless reads the scanner's settings through getenv, given the
// file store's directory, which the scanner copies into. It returns nil
// when [PaperlessURLEnv] is unset or empty and no other setting is set.
// Otherwise it returns an error naming the variable, and never its value,
// for a setting that breaks the rules on [Paperless], a required one that
// is missing, or one set without the URL.
func loadPaperless(getenv func(string) string, dataDir string) (*Paperless, error) {
	rawURL := getenv(PaperlessURLEnv)
	if rawURL == "" {
		for _, name := range []string{PaperlessAddressEnv, PaperlessTokenEnv, PaperlessTagsEnv} {
			if getenv(name) != "" {
				return nil, fmt.Errorf("%s is set, but %s is not; set %s to turn the paperless-ngx scanner on, or unset %s",
					name, PaperlessURLEnv, PaperlessURLEnv, name)
			}
		}
		return nil, nil
	}
	if dataDir == "" {
		return nil, fmt.Errorf("%s needs %s, the file store that the scanner copies documents into", PaperlessURLEnv, DataDirEnv)
	}
	u, err := parsePaperlessURL(rawURL)
	if err != nil {
		return nil, err
	}
	address, err := parsePaperlessAddress(getenv(PaperlessAddressEnv))
	if err != nil {
		return nil, err
	}
	token := getenv(PaperlessTokenEnv)
	if err := checkPaperlessToken(token); err != nil {
		return nil, err
	}
	tags, err := parsePaperlessTags(getenv(PaperlessTagsEnv))
	if err != nil {
		return nil, err
	}
	return &Paperless{URL: u, Address: address, Token: token, Tags: tags}, nil
}

// parsePaperlessURL applies the rules on [Paperless.URL] to raw. Its errors
// never repeat raw, which may hold a password or a token, and so never
// wrap url.Parse's, which quotes it.
func parsePaperlessURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, errors.New(PaperlessURLEnv + " must be a URL, such as https://paperless.example.net/")
	case u.Scheme != "https":
		return nil, errors.New(PaperlessURLEnv + " must use https, so the token is never sent in the clear")
	case u.User != nil:
		return nil, errors.New(PaperlessURLEnv + " must not hold a user name or password; the token is the only credential")
	case u.Opaque != "" || u.Hostname() == "":
		return nil, errors.New(PaperlessURLEnv + " must name paperless-ngx's host, such as https://paperless.example.net/")
	case u.RawQuery != "" || u.ForceQuery:
		return nil, errors.New(PaperlessURLEnv + " must not have a query")
	case u.Fragment != "":
		return nil, errors.New(PaperlessURLEnv + " must not have a fragment")
	}
	return u, nil
}

// parsePaperlessAddress applies the rules on [Paperless.Address] to raw.
// Its errors never wrap netip's, which quote raw.
func parsePaperlessAddress(raw string) (netip.AddrPort, error) {
	if raw == "" {
		return netip.AddrPort{}, fmt.Errorf("%s is required when %s is set: the IP address and port that reach paperless-ngx's HTTPS, such as 192.0.2.10:443",
			PaperlessAddressEnv, PaperlessURLEnv)
	}
	address, err := netip.ParseAddrPort(raw)
	switch {
	case err != nil:
		return netip.AddrPort{}, errors.New(PaperlessAddressEnv + " must be an IP address and a port, such as 192.0.2.10:443; a host name is never looked up")
	// A zone doesn't change the address, and an IPv4 address mapped into
	// IPv6 counts as the IPv4 address, so ::%eth0 and ::ffff:0.0.0.0 are as
	// unspecified as :: and 0.0.0.0, which dial this host.
	case address.Addr().WithZone("").Unmap().IsUnspecified():
		return netip.AddrPort{}, errors.New(PaperlessAddressEnv + " must not be unspecified, as 0.0.0.0 is")
	case address.Port() == 0:
		return netip.AddrPort{}, errors.New(PaperlessAddressEnv + " must have a port from 1 to 65535")
	}
	return address, nil
}

// checkPaperlessToken applies the rules on [Paperless.Token] to token.
// paperless-ngx keeps Django REST framework's tokens, whose keys are 20
// random bytes in lowercase hex, so this refuses a placeholder or a pasted
// "Token " prefix before the token is ever sent.
func checkPaperlessToken(token string) error {
	if token == "" {
		return fmt.Errorf("%s is required when %s is set", PaperlessTokenEnv, PaperlessURLEnv)
	}
	valid := len(token) == 40
	for i := 0; valid && i < len(token); i++ {
		c := token[i]
		valid = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
	}
	if !valid {
		return errors.New(PaperlessTokenEnv + ` must be 40 lowercase hex digits, the token as paperless-ngx shows it, without a "Token " prefix`)
	}
	return nil
}

// parsePaperlessTags applies the rules on [Paperless.Tags] to raw, a list
// of decimal IDs separated by commas. Spaces and empty items are refused
// rather than skipped, so what the scanner asks for is exactly what was
// written.
func parsePaperlessTags(raw string) ([]int64, error) {
	if raw == "" {
		return nil, fmt.Errorf("%s is required when %s is set: the IDs of the tags whose documents the scanner copies, such as 4,17",
			PaperlessTagsEnv, PaperlessURLEnv)
	}
	items := strings.Split(raw, ",")
	if len(items) > maxPaperlessTags {
		return nil, fmt.Errorf("%s must list 1 to %d tag IDs", PaperlessTagsEnv, maxPaperlessTags)
	}
	tags := make([]int64, 0, len(items))
	for _, item := range items {
		if item == "" || strings.Trim(item, "0123456789") != "" {
			return nil, errors.New(PaperlessTagsEnv + " must be tag IDs in decimal, separated by commas without spaces, such as 4,17")
		}
		tag, err := strconv.ParseInt(item, 10, 64)
		if err != nil || tag < 1 {
			return nil, errors.New(PaperlessTagsEnv + " must hold positive tag IDs, as paperless-ngx numbers its tags")
		}
		if slices.Contains(tags, tag) {
			return nil, errors.New(PaperlessTagsEnv + " must not repeat a tag ID")
		}
		tags = append(tags, tag)
	}
	return tags, nil
}
