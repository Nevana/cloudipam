package auth

import (
	"bytes"
	"testing"
	"time"
)

// RFC 6238 appendix B, SHA-1, secret "12345678901234567890"; the RFC lists 8
// digits, these are their last six.
func TestTOTPRFCVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"} {
		if got := totpCode(secret, unix/30); got != want {
			t.Errorf("t=%d: got %s, want %s", unix, got, want)
		}
	}
}

func TestVerifyTOTPWindowAndReplay(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1111111109, 0)
	step, ok := VerifyTOTP(secret, "081804", now, 0)
	if !ok || step != 1111111109/30 {
		t.Fatalf("current code: %d %v", step, ok)
	}
	if _, ok := VerifyTOTP(secret, "081804", now, step); ok {
		t.Error("the same step must not be accepted twice")
	}
	if _, ok := VerifyTOTP(secret, "081804", now.Add(30*time.Second), 0); !ok {
		t.Error("one step late is accepted")
	}
	if _, ok := VerifyTOTP(secret, "081804", now.Add(90*time.Second), 0); ok {
		t.Error("three steps late is refused")
	}
	if _, ok := VerifyTOTP(secret, "08 18 04", now, 0); !ok {
		t.Error("spaces are ignored")
	}
	if _, ok := VerifyTOTP(secret, "12345", now, 0); ok {
		t.Error("a short code is refused")
	}
}

func TestSealSecret(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	sealed, err := SealSecret(key, []byte("hunter2"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hunter2")) {
		t.Error("the secret is stored in the clear")
	}
	if got, err := OpenSecret(key, sealed); err != nil || string(got) != "hunter2" {
		t.Errorf("round trip: %q %v", got, err)
	}
	if _, err := OpenSecret(bytes.Repeat([]byte{8}, 32), sealed); err == nil {
		t.Error("a wrong key must fail")
	}
	if _, err := ParseMFAKey("short"); err == nil {
		t.Error("short key accepted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := NewRecoveryCodes(10)
	if len(codes) != 10 || len(codes[0]) != 11 || !bytes.Equal(HashRecoveryCode(" "+codes[0]+" "), hashes[0]) {
		t.Errorf("codes: %v", codes)
	}
	if !bytes.Equal(HashRecoveryCode(codes[1]), HashRecoveryCode(codes[1][:5]+codes[1][6:])) {
		t.Error("the dash is optional")
	}
}
