package account

import (
	"crypto/rand"
	"strings"
	"testing"
)

// TestDummyHash checks that the stand-in hash costs what a new hash does,
// so an unknown username takes as long as a wrong password.
func TestDummyHash(t *testing.T) {
	t.Parallel()
	p, salt, key, ok := decodeHash(dummyHash)
	if !ok || p != newHashParams || len(salt) != saltBytes || len(key) != keyBytes {
		t.Fatalf("decodeHash(dummyHash) = %v, %d-byte salt, %d-byte key, %v; want newHashParams", p, len(salt), len(key), ok)
	}
}

// TestCheapHashes checks that cheap hashes are what tests ask for, and
// verify like any other.
func TestCheapHashes(t *testing.T) {
	t.Parallel()
	if s := New(nil, Options{}); s.hashParams != newHashParams {
		t.Fatalf("New() hashes at %v, want %v", s.hashParams, newHashParams)
	}
	s := New(nil, Options{CheapHashes: true})
	hash, err := hashPassword(rand.Reader, s.hashParams, "correct horse battery staple")
	if err != nil || !strings.HasPrefix(hash, "$argon2id$v=19$m=8,t=1,p=1$") ||
		!passwordMatches("correct horse battery staple", hash) {
		t.Fatalf("a cheap hash = %q, %v; want one that verifies", hash, err)
	}
}

func TestPasswordHashes(t *testing.T) {
	t.Parallel()
	hash, err := hashPassword(rand.Reader, newHashParams, "correct horse battery staple")
	if err != nil {
		t.Fatalf("hashPassword() error = %v", err)
	}
	if !passwordMatches("correct horse battery staple", hash) || passwordMatches("correct horse battery stapler", hash) {
		t.Fatalf("passwordMatches() disagrees with the hash %q", hash)
	}
	again, err := hashPassword(rand.Reader, newHashParams, "correct horse battery staple")
	if err != nil || again == hash {
		t.Fatalf("hashPassword() twice = %q, %v; want a fresh salt each time", again, err)
	}
	parts := strings.Split(hash, "$")
	for name, damaged := range map[string]string{
		"empty":            "",
		"another kind":     strings.Replace(hash, "argon2id", "argon2i", 1),
		"another version":  strings.Replace(hash, "v=19", "v=16", 1),
		"a gigabyte":       strings.Replace(hash, "m=65536", "m=1048576", 1),
		"no time":          strings.Replace(hash, "t=3", "t=0", 1),
		"spaced params":    strings.Replace(hash, "m=65536,", "m=65536, ", 1),
		"padded salt":      strings.Replace(hash, parts[4], parts[4]+"==", 1),
		"short key":        strings.Replace(hash, parts[5], parts[5][:10], 1),
		"an extra field":   hash + "$x",
		"a plain password": "correct horse battery staple",
	} {
		if passwordMatches("correct horse battery staple", damaged) {
			t.Errorf("passwordMatches() accepted a hash with %s", name)
		}
	}
}
