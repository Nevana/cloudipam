package auth

import (
	"strings"
	"testing"
	"time"
)

func TestValidatePassword(t *testing.T) {
	for pw, ok := range map[string]bool{
		strings.Repeat("a", MinPasswordLength-1): false,
		strings.Repeat("a", MinPasswordLength):   true,
		strings.Repeat("a", 256):                 true,
		strings.Repeat("a", 257):                 false,
	} {
		if err := ValidatePassword(pw); (err == nil) != ok {
			t.Errorf("len %d: err = %v, want ok=%v", len(pw), err, ok)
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
