package auth

import "testing"

func TestHashVerifyRoundTrip(t *testing.T) {
	h, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !VerifyPassword("correct-horse-battery", h) {
		t.Fatal("verify failed for correct password")
	}
	if VerifyPassword("wrong-password-value", h) {
		t.Fatal("verify accepted wrong password")
	}
}

func TestHashFormat(t *testing.T) {
	h, err := HashPassword("minimum-length-ok")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if len(h) < len("scrypt$16384$8$1$") {
		t.Fatalf("unexpected hash format: %q", h)
	}
	if h[:6] != "scrypt" {
		t.Fatalf("hash must start with scrypt: %q", h[:6])
	}
}

func TestVerifyMalformed(t *testing.T) {
	for _, bad := range []string{"", "bcrypt$x", "scrypt$bad", "scrypt$16384$8$1$zz$zz", "scrypt$$"} {
		if VerifyPassword("anything", bad) {
			t.Fatalf("malformed hash %q must not verify", bad)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("short"); err == nil {
		t.Fatal("short password must fail")
	}
	if err := ValidatePassword("exactly10!"); err != nil {
		t.Fatalf("10-char password must pass: %v", err)
	}
}