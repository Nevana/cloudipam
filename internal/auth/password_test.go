package auth

import (
	"strings"
	"testing"
	"time"
)

func TestValidatePassword(t *testing.T) {
	for pw, ok := range map[string]bool{
		"Short-pass1":                  false, // 11
		"Longer-pass1":                 true,
		"longer-pass1":                 true,  // no upper case
		"längër-päss1":                 true,  // 12 characters, 16 bytes
		"längër-pass":                  false, // 11 characters, 13 bytes
		"longpassword":                 false, // one kind
		"longpassword1":                false, // two kinds
		"correct horse battery staple": true,
		"change-me-on-first-login":     true, // the default of docker-compose.yml
		strings.Repeat("a", 30):        false,
		strings.Repeat("aA1-", 5):      false, // 4 different characters
		strings.Repeat("abcdefgh", 32): true,  // 256
		strings.Repeat("abcdefgh", 33): false,
	} {
		if err := ValidatePassword(pw); (err == nil) != ok {
			t.Errorf("%q: err = %v, want ok=%v", pw, err, ok)
		}
	}
}

func TestVerifyPasswordMalformedHash(t *testing.T) {
	for _, h := range []string{
		"$argon2id$v=19$m=x,t=2,p=1$c2FsdA$a2V5", // bad params
		"$argon2id$v=19$m=1024,t=2,p=1$!!$a2V5",  // bad salt encoding
		"$argon2id$v=19$m=1024,t=2,p=1$c2FsdA$!", // bad key encoding
		"$argon2id$v=19$m=1024,t=2,p=1$c2FsdA",   // too few parts
	} {
		if VerifyPassword(h, "whatever") {
			t.Errorf("malformed hash %q accepted", h)
		}
	}
}

func TestHashSlotsCapConcurrency(t *testing.T) {
	for range cap(hashSlots) {
		hashSlots <- struct{}{}
	}
	done := make(chan struct{})
	go func() { VerifyPassword("", "x"); close(done) }()
	select {
	case <-done:
		t.Fatal("hash ran while every slot was taken")
	case <-time.After(100 * time.Millisecond):
	}
	<-hashSlots
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hash did not run after a slot was freed")
	}
	for len(hashSlots) > 0 {
		<-hashSlots
	}
}
