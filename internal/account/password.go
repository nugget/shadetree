package account

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Password lengths, in characters. The minimum is what NIST SP 800-63B
// asks of a password that is the only thing a person signs in with; the
// maximum bounds the work of hashing one.
const (
	MinPasswordLength = 15
	MaxPasswordLength = 256
)

// ErrPasswordRules reports a password that is not [MinPasswordLength] to
// [MaxPasswordLength] characters of valid text. Its text is fit to show the
// person choosing the password.
var ErrPasswordRules = fmt.Errorf("a password must be %d to %d characters", MinPasswordLength, MaxPasswordLength)

// CheckPassword returns [ErrPasswordRules] for a password that breaks the
// rules, and nil otherwise.
func CheckPassword(password string) error {
	if n := utf8.RuneCountInString(password); !utf8.ValidString(password) || n < MinPasswordLength ||
		n > MaxPasswordLength {
		return ErrPasswordRules
	}
	return nil
}

// argonParams are Argon2id's cost parameters, with memory in KiB.
type argonParams struct {
	memory  uint32
	time    uint32
	threads uint8
}

// newHashParams are the parameters of every new hash: RFC 9106's second
// recommended option. A stored hash names the parameters it was made with,
// so these can change without locking anyone out.
var newHashParams = argonParams{memory: 64 * 1024, time: 3, threads: 4}

// cheapHashParams are Argon2id's least cost, for [Options.CheapHashes].
var cheapHashParams = argonParams{memory: 8, time: 1, threads: 1}

// Salt and key lengths, in bytes, of a new hash.
const (
	saltBytes = 16
	keyBytes  = 32
)

// maxConcurrentHashes bounds the Argon2id work in progress, since each
// hash holds 64 MiB and a core per thread for most of a second. Sign-ins
// beyond it wait their turn.
const maxConcurrentHashes = 2

// dummyHash stands in for a stored hash when there is none to check, so an
// unknown username or a user without a password costs what a wrong password
// does. It is a hash of a random password nobody kept, made with
// newHashParams, as a test checks.
const dummyHash = "$argon2id$v=19$m=65536,t=3,p=4$ZWKIbMZtmFw5y7qO98/J7Q$" +
	"dOv+lgMe2N9F/IIW3vdWoiddovCXRlXkMGnApoHq6DM"

// hashPassword returns the encoded Argon2id hash of password at cost p,
// with a salt read from random, in the PHC string format that names its
// parameters.
func hashPassword(random io.Reader, p argonParams, password string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := io.ReadFull(random, salt); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, p.time, p.memory, p.threads, keyBytes)
	return encodeHash(p, salt, key), nil
}

func encodeHash(p argonParams, salt, key []byte) string {
	return fmt.Sprintf("$argon2id$v=%d$%s$%s$%s", argon2.Version, p, base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key))
}

// String formats p as a PHC string's parameter field.
func (p argonParams) String() string {
	return fmt.Sprintf("m=%d,t=%d,p=%d", p.memory, p.time, p.threads)
}

// passwordMatches reports whether password hashes to encoded. A hash it
// can't read, or whose cost is out of bounds, matches nothing, so a
// damaged row can't make sign-in hash with a gigabyte.
func passwordMatches(password, encoded string) bool {
	p, salt, key, ok := decodeHash(encoded)
	if !ok {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, p.time, p.memory, p.threads, uint32(len(key))) //nolint:gosec // decodeHash bounds the key's length to 64.
	return subtle.ConstantTimeCompare(got, key) == 1
}

// decodeHash reads an encoded hash, refusing anything but the exact form
// encodeHash writes, with parameters and lengths within bounds.
func decodeHash(encoded string) (p argonParams, salt, key []byte, ok bool) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return argonParams{}, nil, nil, false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil ||
		p.String() != parts[3] || p.threads < 1 || p.threads > 16 || p.time < 1 || p.time > 16 ||
		p.memory < 8*uint32(p.threads) || p.memory > 256*1024 {
		return argonParams{}, nil, nil, false
	}
	salt, saltErr := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	key, keyErr := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err := errors.Join(saltErr, keyErr); err != nil || len(salt) < 8 || len(salt) > 64 || len(key) < 16 || len(key) > 64 {
		return argonParams{}, nil, nil, false
	}
	return p, salt, key, true
}

// hashSlot waits for a turn to hash, and returns the function that ends
// it, or ctx's error if ctx ends first.
func (s *Service) hashSlot(ctx context.Context) (done func(), err error) {
	select {
	case s.hashing <- struct{}{}:
		return func() { <-s.hashing }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait to hash a password: %w", ctx.Err())
	}
}
