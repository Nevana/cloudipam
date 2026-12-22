package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 authenticator apps use HMAC-SHA1
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const totpPeriod = 30

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit secret.
func NewTOTPSecret() []byte {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b
}

// TOTPURI is the otpauth:// URI authenticator apps read.
func TOTPURI(issuer, account string, secret []byte) string {
	q := url.Values{"secret": {b32.EncodeToString(secret)}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + q.Encode()
}

// TOTPSecretText is the secret as an app wants it typed in.
func TOTPSecretText(secret []byte) string { return b32.EncodeToString(secret) }

// totpCode is the RFC 4226 code of counter (RFC 6238 with the step as counter), six digits.
func totpCode(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], uint64(step)) //nolint:gosec // step is positive
	mac.Write(c[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

// VerifyTOTP accepts the code of the current step or one step either side. It
// returns the step that matched, which must be greater than lastStep: a code
// is never accepted twice.
func VerifyTOTP(secret []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for _, step := range []int64{cur - 1, cur, cur + 1} {
		if step > lastStep && hmac.Equal([]byte(totpCode(secret, step)), []byte(code)) {
			return step, true
		}
	}
	return 0, false
}

// ParseMFAKey reads IPAM_MFA_KEY: 32 bytes, base64.
func ParseMFAKey(s string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(k) != 32 {
		return nil, errors.New("IPAM_MFA_KEY must be 32 bytes, base64 encoded (openssl rand -base64 32)")
	}
	return k, nil
}

// SealSecret encrypts with AES-256-GCM; the nonce leads the result.
func SealSecret(key, plain []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, nil), nil
}

// OpenSecret reverses SealSecret.
func OpenSecret(key, sealed []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("sealed secret is too short")
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], nil)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// NewRecoveryCodes returns n one-time codes like "k3f9a-2x7qp" and their hashes.
func NewRecoveryCodes(n int) (codes []string, hashes [][]byte) {
	for range n {
		b := make([]byte, 7)
		if _, err := rand.Read(b); err != nil {
			panic(err) // crypto/rand never fails on supported platforms
		}
		c := strings.ToLower(b32.EncodeToString(b))[:10]
		c = c[:5] + "-" + c[5:]
		codes = append(codes, c)
		hashes = append(hashes, HashRecoveryCode(c))
	}
	return codes, hashes
}

// HashRecoveryCode ignores case and the dash.
func HashRecoveryCode(c string) []byte {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(c)), "-", "")))
	return sum[:]
}

// TOTPCode is the code an authenticator shows for secret at t (tests and tools).
func TOTPCode(secret []byte, t time.Time) string { return totpCode(secret, t.Unix()/totpPeriod) }

// ParseTOTPSecret reads the text form of a secret.
func ParseTOTPSecret(s string) ([]byte, error) { return b32.DecodeString(s) }
