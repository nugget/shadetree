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

func TestPasswordHashes(t *testing.T) {
	t.Parallel()
	hash, err := hashPassword(rand.Reader, "correct horse battery staple")
	if err != nil {
		t.Fatalf("hashPassword() error = %v", err)
	}
	if !passwordMatches("correct horse battery staple", hash) || passwordMatches("correct horse battery stapler", hash) {
		t.Fatalf("passwordMatches() disagrees with the hash %q", hash)
	}
	again, err := hashPassword(rand.Reader, "correct horse battery staple")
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
