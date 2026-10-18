package auth

import (
	"testing"
	"time"
)

// These define "done" for password.go — once HashPassword/VerifyPassword
// are implemented, `go test ./internal/auth/...` should pass.

func TestHashAndVerifyPassword_RoundTrip(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	ok, err := VerifyPassword(hash, "correct horse battery staple")
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("VerifyPassword returned false for the correct password")
	}
}

func TestVerifyPassword_WrongPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	ok, err := VerifyPassword(hash, "wrong password")
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if ok {
		t.Fatal("VerifyPassword returned true for an incorrect password")
	}
}

func TestHashPassword_SaltsAreUnique(t *testing.T) {
	// Two hashes of the same password must differ, because the salt must
	// be freshly random each call. If this fails, HashPassword is reusing
	// a salt (or not randomizing it) — the single most important property
	// a password hash needs.
	a, err := HashPassword("same password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	b, err := HashPassword("same password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if a == b {
		t.Fatal("two hashes of the same password are identical — salt is not being randomized")
	}
}

// Hashing waits for a free slot, so concurrent logins can't each claim
// argonMemoryKiB at once.
func TestPasswordHashingIsBounded(t *testing.T) {
	for range cap(argonSlots) {
		argonSlots <- struct{}{}
	}
	done := make(chan struct{})
	go func() {
		HashPassword("waits-for-a-slot")
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("hashed while every slot was taken")
	case <-time.After(200 * time.Millisecond):
	}
	<-argonSlots
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not hash after a slot was freed")
	}
	for range cap(argonSlots) - 1 {
		<-argonSlots
	}
}
