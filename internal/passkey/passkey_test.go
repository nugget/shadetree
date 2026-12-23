package passkey

import "testing"

func TestOrigin(t *testing.T) {
	t.Parallel()
	if site, err := New(""); site != nil || err != nil {
		t.Fatal("empty configuration must disable browser authentication")
	}
	for _, origin := range []string{"https://garage.example", "https://garage.example:8443"} {
		site, err := New(origin)
		if err != nil || site == nil || site.Origin() != origin || site.RP() != "garage.example" {
			t.Errorf("unexpected configuration for %q: %v", origin, err)
		}
	}
	for _, origin := range []string{
		"http://garage.example", "https://Garage.example", "https://garage.example/",
		"https://garage.example:443", "https://garage.example:0", "https://garage.example:001",
		"https://garage.example:65536", "https://garage.example:", "https://garage.example/#secret",
		"https://user:secret@garage.example", "https://garage.example?secret", "https://*.example",
		"https://garage..example", "https://garage.example.", "https://127.0.0.1", "https://[::1]",
	} {
		if site, err := New(origin); site != nil || err == nil {
			t.Errorf("accepted invalid origin %q", origin)
		}
	}
}
