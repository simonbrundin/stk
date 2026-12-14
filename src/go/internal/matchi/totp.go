package matchi

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// totpPeriod är hur länge en engångskod gäller.
const totpPeriod = 30 * time.Second

// totpDigits är antalet siffror i koden.
const totpDigits = 6

// totpCode räknar ut engångskoden för en TOTP-hemlighet (RFC 6238).
//
// Hemligheten är base32-kodad, så som den står i en otpauth-URL.
func totpCode(secret string, now time.Time) (string, error) {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	if normalized == "" {
		return "", fmt.Errorf("matchi: engångskodshemligheten är tom")
	}

	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(normalized)
	if err != nil {
		return "", fmt.Errorf("matchi: ogiltig engångskodshemlighet: %w", err)
	}

	return hotp(key, uint64(now.Unix()/int64(totpPeriod/time.Second)), totpDigits), nil
}

// hotp räknar ut en engångskod för en räknare (RFC 4226).
func hotp(key []byte, counter uint64, digits int) string {
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(message[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff

	modulo := uint32(1)
	for i := 0; i < digits; i++ {
		modulo *= 10
	}

	return fmt.Sprintf("%0*d", digits, value%modulo)
}
