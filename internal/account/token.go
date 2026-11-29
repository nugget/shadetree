package account

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
)

// TokenPrefix starts every API token, so a leaked token is easy to recognize
// and to search for.
const TokenPrefix = "shadetree_"

// Token layout: TokenPrefix, the public ID, an underscore, and the secret,
// each part in lowercase hexadecimal. The public ID names the token in lists,
// logs, and revocation; only the secret proves it.
const (
	publicIDBytes = 8
	secretBytes   = 32
	publicIDLen   = 2 * publicIDBytes
	secretLen     = 2 * secretBytes
	tokenLen      = len(TokenPrefix) + publicIDLen + 1 + secretLen
)

// newToken returns a token's public ID and secret, read from random.
func newToken(random io.Reader) (publicID, secret string, err error) {
	buf := make([]byte, publicIDBytes+secretBytes)
	if _, err := io.ReadFull(random, buf); err != nil {
		return "", "", fmt.Errorf("read random bytes: %w", err)
	}
	return hex.EncodeToString(buf[:publicIDBytes]), hex.EncodeToString(buf[publicIDBytes:]), nil
}

// formatToken joins a public ID and secret into the token a client presents.
func formatToken(publicID, secret string) string {
	return TokenPrefix + publicID + "_" + secret
}

// parseToken splits a presented token into its public ID and secret. It
// reports false for anything that is not exactly the token layout, so a
// malformed token never reaches the database.
func parseToken(token string) (publicID, secret string, ok bool) {
	if len(token) != tokenLen || !strings.HasPrefix(token, TokenPrefix) {
		return "", "", false
	}
	rest := token[len(TokenPrefix):]
	if rest[publicIDLen] != '_' {
		return "", "", false
	}
	publicID, secret = rest[:publicIDLen], rest[publicIDLen+1:]
	if !isLowerHex(publicID) || !isLowerHex(secret) {
		return "", "", false
	}
	return publicID, secret, true
}

// isPublicID reports whether s has the form of a token's public ID.
func isPublicID(s string) bool {
	return len(s) == publicIDLen && isLowerHex(s)
}

func isLowerHex(s string) bool {
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// hashSecret is what auth_tokens.secret_hash stores. The secret holds 256
// random bits, so a fast hash is enough: there is nothing to guess.
func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// secretMatches compares a presented secret with a stored hash in constant
// time, so the comparison's duration reveals nothing about the hash.
func secretMatches(secret string, hash []byte) bool {
	return subtle.ConstantTimeCompare(hashSecret(secret), hash) == 1
}
