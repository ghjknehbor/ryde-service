package security

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	// backupCodeAlphabet leaves out 0/O, 1/I/L so codes are easy to read and type.
	backupCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	backupCodeHalfLen  = 4
	// unbiasedByteLimit is the largest multiple of the alphabet size that fits in a byte (8 * 31 = 248).
	// Bytes at or above it are discarded so every symbol is equally likely.
	unbiasedByteLimit = 256 / len(backupCodeAlphabet) * len(backupCodeAlphabet)
	backupCodeSep     = "-"

	refreshTokenPrefix = "rt_"
	refreshTokenBytes  = 32
)

// NewBackupCode returns a random one-time code such as "7KQ2-9XMA" (8 symbols of 31, about 39.6 bits).
func NewBackupCode() (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for written := 0; written < 2*backupCodeHalfLen; {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("security: generate backup code: %w", err)
		}
		if int(buf[0]) >= unbiasedByteLimit {
			continue // rejection sampling: a modulo here would favour the first 8 symbols
		}
		if written == backupCodeHalfLen {
			b.WriteString(backupCodeSep)
		}
		b.WriteByte(backupCodeAlphabet[int(buf[0])%len(backupCodeAlphabet)])
		written++
	}
	return b.String(), nil
}

// NormalizeBackupCode makes user input comparable to the issued form: upper case, no spaces or
// dashes. Codes are hashed in this form, so "7kq2 9xma" matches "7KQ2-9XMA".
func NormalizeBackupCode(code string) string {
	replacer := strings.NewReplacer(backupCodeSep, "", " ", "")
	return strings.ToUpper(replacer.Replace(strings.TrimSpace(code)))
}

// NewRefreshToken returns an opaque refresh token "rt_<43 base64url chars>" (256 bits).
func NewRefreshToken() (string, error) {
	raw := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("security: generate refresh token: %w", err)
	}
	return refreshTokenPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// SHA256Hex returns the hex SHA-256 of value. Used to store refresh tokens: they carry 256 random
// bits, so a fast hash is enough (no salt or Argon2 needed) and allows lookup by hash.
func SHA256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
