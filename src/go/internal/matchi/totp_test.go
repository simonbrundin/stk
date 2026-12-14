package matchi

import (
	"testing"
	"time"
)

// TestTOTPCode kontrollerar koden mot RFC 6238:s testvektorer (SHA-1).
func TestTOTPCode(t *testing.T) {
	// "12345678901234567890" i base32.
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

	tests := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1234567890, "005924"},
	}

	for _, test := range tests {
		got, err := totpCode(secret, time.Unix(test.unix, 0))
		if err != nil {
			t.Fatalf("totpCode(%d): %v", test.unix, err)
		}

		if got != test.want {
			t.Errorf("kod vid %d = %s, vill ha %s", test.unix, got, test.want)
		}
	}
}

// TestTOTPCodeRejectsInvalidSecret kontrollerar att en trasig hemlighet ger
// ett tydligt fel i stället för en tyst felaktig kod.
func TestTOTPCodeRejectsInvalidSecret(t *testing.T) {
	if _, err := totpCode("inte-base32!", time.Now()); err == nil {
		t.Fatal("ogiltig hemlighet accepterades")
	}

	if _, err := totpCode("", time.Now()); err == nil {
		t.Fatal("tom hemlighet accepterades")
	}
}
