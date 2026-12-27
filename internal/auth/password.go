// Package auth holds credential primitives: password hashing, opaque tokens,
// login throttling and the OpenID Connect client used for Google, Microsoft
// Entra ID and generic OIDC providers.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters (OWASP baseline: m=19 MiB, t=2, p=1).
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16

	MinPasswordLength = 12
	// From this length on a password may be a passphrase of one kind of character.
	passphraseLength = 20
)

// hashSlots caps concurrent argon2 runs: each takes 19 MiB, so unbounded
// parallel sign-ins with different emails would exhaust the pod's memory.
// shortcut: callers wait without a deadline, add a context if queues grow long.
var hashSlots = make(chan struct{}, 4)

func argon(password, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey(password, salt, t, m, p, n)
}

// HashPassword returns a PHC-formatted argon2id hash.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// dummyHash is verified when a user does not exist, so that unknown and known
// emails take the same time to reject.
var dummyHash, _ = HashPassword("not-a-real-password-just-timing")

// VerifyPassword reports whether password matches the PHC hash. An empty
// hash (no local password) never matches but still costs one hash.
func VerifyPassword(hash, password string) bool {
	if hash == "" {
		hash = dummyHash
		password += "\x00" // never matches the dummy
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[4])
	want, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon([]byte(password), salt, t, m, p, uint32(len(want))) //nolint:gosec // want comes from our own hash, always small
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ValidatePassword enforces the policy for passwords that people choose.
func ValidatePassword(pw string) error {
	if err := ValidatePasswordLength(pw); err != nil {
		return err
	}
	var lower, upper, digit, other int
	seen := map[rune]bool{}
	for _, r := range pw {
		seen[r] = true
		switch {
		case unicode.IsLower(r):
			lower = 1
		case unicode.IsUpper(r):
			upper = 1
		case unicode.IsDigit(r):
			digit = 1
		default:
			other = 1
		}
	}
	if len(seen) < 5 {
		return errors.New("must have at least 5 different characters")
	}
	if utf8.RuneCountInString(pw) < passphraseLength && lower+upper+digit+other < 3 {
		return fmt.Errorf("must mix three of lower case, upper case, digits and other characters, or have at least %d characters", passphraseLength)
	}
	return nil
}

// ValidatePasswordLength is all that is asked of the bootstrap password: an
// operator sets it, often from a generator, and a refusal would stop the server.
func ValidatePasswordLength(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return fmt.Errorf("must be at least %d characters", MinPasswordLength)
	}
	if len(pw) > 256 {
		return errors.New("must be at most 256 characters")
	}
	return nil
}

// NewToken returns a random opaque token with a recognisable prefix
// ("ipam_s_" for sessions, "ipam_t_" for API tokens) and its SHA-256 hash.
func NewToken(prefix string) (token string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token = prefix + base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// RandomString returns n random bytes, base64url-encoded (states, nonces, PKCE).
func RandomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
