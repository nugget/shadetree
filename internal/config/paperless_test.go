package config_test

import (
	"net/netip"
	neturl "net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/config"
)

// paperlessToken is a synthetic paperless-ngx token, which no error may
// repeat.
const paperlessToken = "feedfacecafebeef0123456789abcdef00c0ffee"

// paperlessEnv returns a valid environment for the scanner, with change
// applied: a key set to "" is unset.
func paperlessEnv(change map[string]string) func(string) string {
	env := map[string]string{
		config.DataDirEnv:          "/data",
		config.PaperlessURLEnv:     "https://scans.example.org/paperless/",
		config.PaperlessAddressEnv: "198.51.100.7:8443",
		config.PaperlessTokenEnv:   paperlessToken,
		config.PaperlessTagsEnv:    "6,9",
	}
	for key, value := range change {
		env[key] = value
	}
	return func(key string) string { return env[key] }
}

func TestLoadServeTakesPaperlessSettings(t *testing.T) {
	t.Parallel()
	// twenty are 20 tag IDs, from 20 down to 1.
	twenty := make([]string, 20)
	for i := range twenty {
		twenty[i] = strconv.Itoa(20 - i)
	}
	tests := []struct {
		name   string
		change map[string]string
		// url, address, and tags are what Paperless must hold.
		url, address string
		tags         []int64
	}{
		{name: "a path prefix", url: "https://scans.example.org/paperless/", address: "198.51.100.7:8443", tags: []int64{6, 9}},
		{name: "no path", change: map[string]string{config.PaperlessURLEnv: "https://scans.example.org"},
			url: "https://scans.example.org", address: "198.51.100.7:8443", tags: []int64{6, 9}},
		{name: "an IP address and port as the host", change: map[string]string{config.PaperlessURLEnv: "https://198.51.100.7:8443/"},
			url: "https://198.51.100.7:8443/", address: "198.51.100.7:8443", tags: []int64{6, 9}},
		{name: "an IPv6 address", change: map[string]string{config.PaperlessAddressEnv: "[2001:db8::7]:443"},
			url: "https://scans.example.org/paperless/", address: "[2001:db8::7]:443", tags: []int64{6, 9}},
		{name: "one tag", change: map[string]string{config.PaperlessTagsEnv: "6"},
			url: "https://scans.example.org/paperless/", address: "198.51.100.7:8443", tags: []int64{6}},
		{name: "20 tags, in the order given", change: map[string]string{config.PaperlessTagsEnv: strings.Join(twenty, ",")},
			url: "https://scans.example.org/paperless/", address: "198.51.100.7:8443",
			tags: []int64{20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := config.LoadServe(paperlessEnv(test.change))
			if err != nil {
				t.Fatalf("LoadServe() error = %v", err)
			}
			p := got.Paperless
			if p == nil || p.URL.String() != test.url || p.Address != netip.MustParseAddrPort(test.address) ||
				p.Token != paperlessToken || !slices.Equal(p.Tags, test.tags) {
				t.Errorf("LoadServe().Paperless = %+v, want %s, %s, the token, and %v", p, test.url, test.address, test.tags)
			}
		})
	}
}

func TestLoadServeLeavesThePaperlessScannerOff(t *testing.T) {
	t.Parallel()
	for _, dataDir := range []string{"", "/data"} {
		got, err := config.LoadServe(func(key string) string {
			if key == config.DataDirEnv {
				return dataDir
			}
			return ""
		})
		if err != nil || got.Paperless != nil {
			t.Errorf("LoadServe() with %s=%q = %+v, %v; want the scanner off", config.DataDirEnv, dataDir, got.Paperless, err)
		}
	}
}

// TestLoadServeRefusesPaperlessSettings checks each refusal names the
// variable and repeats none of the values set, which may be secrets or
// anything pasted into the wrong place.
func TestLoadServeRefusesPaperlessSettings(t *testing.T) {
	t.Parallel()
	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = strconv.Itoa(i + 1)
	}
	url, address, token, tags := config.PaperlessURLEnv, config.PaperlessAddressEnv, config.PaperlessTokenEnv, config.PaperlessTagsEnv
	withUser := (&neturl.URL{Scheme: "https", User: neturl.UserPassword("sentinel-user", "sentinel-pass"), Host: "scans.example.org", Path: "/"}).String()
	tests := []struct {
		name   string
		change map[string]string
		// names are the variables the error must name, and want what it
		// must say.
		names []string
		want  string
	}{
		{name: "http", change: map[string]string{url: "http://scans.example.org/"}, names: []string{url}, want: "https"},
		{name: "user info", change: map[string]string{url: withUser},
			names: []string{url}, want: "user name or password"},
		{name: "a query", change: map[string]string{url: "https://scans.example.org/?token=sentinel-query"}, names: []string{url}, want: "query"},
		{name: "an empty query", change: map[string]string{url: "https://scans.example.org/?"}, names: []string{url}, want: "query"},
		{name: "a fragment", change: map[string]string{url: "https://scans.example.org/#sentinel-fragment"}, names: []string{url}, want: "fragment"},
		{name: "no host", change: map[string]string{url: "https:///sentinel-path/"}, names: []string{url}, want: "host"},
		{name: "an opaque URL", change: map[string]string{url: "https:scans.example.org"}, names: []string{url}, want: "host"},
		{name: "not a URL", change: map[string]string{url: "https://scans.example.org/%zz-sentinel"}, names: []string{url}, want: "must be a URL"},
		{name: "a host name as the address", change: map[string]string{address: "scans.example.org:443"}, names: []string{address}, want: "IP address"},
		{name: "an address without a port", change: map[string]string{address: "198.51.100.7"}, names: []string{address}, want: "IP address"},
		{name: "port 0", change: map[string]string{address: "198.51.100.7:0"}, names: []string{address}, want: "port"},
		{name: "an unspecified address", change: map[string]string{address: "0.0.0.0:8443"}, names: []string{address}, want: "unspecified"},
		{name: "an unspecified IPv6 address", change: map[string]string{address: "[::]:8443"}, names: []string{address}, want: "unspecified"},
		{name: "an unspecified IPv4 address mapped into IPv6", change: map[string]string{address: "[::ffff:0.0.0.0]:8443"},
			names: []string{address}, want: "unspecified"},
		{name: "an unspecified IPv6 address with a zone", change: map[string]string{address: "[::%eth0]:8443"},
			names: []string{address}, want: "unspecified"},
		{name: "no address", change: map[string]string{address: ""}, names: []string{address, url}, want: "required"},
		{name: "a placeholder token", change: map[string]string{token: "change-me-to-the-paperless-token-0000000"}, names: []string{token},
			want: "40 lowercase hex digits"},
		{name: "an upper-case token", change: map[string]string{token: strings.ToUpper(paperlessToken)}, names: []string{token},
			want: "40 lowercase hex digits"},
		{name: "39 digits", change: map[string]string{token: paperlessToken[:39]}, names: []string{token}, want: "40 lowercase hex digits"},
		{name: "41 digits", change: map[string]string{token: paperlessToken + "0"}, names: []string{token}, want: "40 lowercase hex digits"},
		{name: "a pasted Token prefix", change: map[string]string{token: "Token " + paperlessToken}, names: []string{token}, want: "prefix"},
		{name: "no token", change: map[string]string{token: ""}, names: []string{token, url}, want: "required"},
		{name: "no tags", change: map[string]string{tags: ""}, names: []string{tags, url}, want: "required"},
		{name: "tag 0", change: map[string]string{tags: "6,0"}, names: []string{tags}, want: "positive"},
		{name: "a negative tag", change: map[string]string{tags: "-1"}, names: []string{tags}, want: "decimal"},
		{name: "a signed tag", change: map[string]string{tags: "+6"}, names: []string{tags}, want: "decimal"},
		{name: "an empty item", change: map[string]string{tags: "6,,9"}, names: []string{tags}, want: "without spaces"},
		{name: "a trailing comma", change: map[string]string{tags: "6,9,"}, names: []string{tags}, want: "without spaces"},
		{name: "a space", change: map[string]string{tags: "6, 9"}, names: []string{tags}, want: "without spaces"},
		{name: "a tag past int64", change: map[string]string{tags: "99999999999999999999"}, names: []string{tags}, want: "positive"},
		{name: "a repeated tag", change: map[string]string{tags: "6,9,6"}, names: []string{tags}, want: "repeat"},
		{name: "21 tags", change: map[string]string{tags: strings.Join(tooMany, ",")}, names: []string{tags}, want: "1 to 20"},
		{name: "the URL without a data directory", change: map[string]string{config.DataDirEnv: ""},
			names: []string{url, config.DataDirEnv}, want: "file store"},
		{name: "an address without the URL", change: map[string]string{url: "", token: "", tags: ""}, names: []string{address, url}, want: "is not"},
		{name: "a token without the URL", change: map[string]string{url: "", address: "", tags: ""}, names: []string{token, url}, want: "is not"},
		{name: "tags without the URL", change: map[string]string{url: "", address: "", token: ""}, names: []string{tags, url}, want: "is not"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			getenv := paperlessEnv(test.change)
			got, err := config.LoadServe(getenv)
			if err == nil {
				t.Fatalf("LoadServe() = %+v, want an error", got)
			}
			for _, name := range test.names {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("LoadServe() error = %q, want it to name %s", err, name)
				}
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("LoadServe() error = %q, want it to say %q", err, test.want)
			}
			for _, key := range []string{url, address, token, tags} {
				if value := getenv(key); len(value) >= 3 && strings.Contains(err.Error(), value) {
					t.Errorf("LoadServe() error = %q repeats %s's value", err, key)
				}
			}
			for _, sentinel := range []string{"sentinel", paperlessToken, strings.ToUpper(paperlessToken), paperlessToken[:39]} {
				if strings.Contains(err.Error(), sentinel) {
					t.Errorf("LoadServe() error = %q repeats %q", err, sentinel)
				}
			}
		})
	}
}
