package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// AES256KeyLen is the key size for AES-256, in bytes.
const AES256KeyLen = 32

// Cipher errors.
var (
	ErrBadKeyLength = fmt.Errorf("security: encryption key must be %d bytes", AES256KeyLen)
	ErrCiphertext   = errors.New("security: ciphertext invalid or tampered")
)

// FieldCipher encrypts single database fields with AES-256-GCM, the "(enc)" columns of the schema
// (totp_secret, licence_number). Output is base64(nonce || ciphertext || tag); a fresh random nonce
// is used per call, so the same plaintext never produces the same ciphertext.
type FieldCipher struct {
	aead cipher.AEAD
}

// NewFieldCipher returns a cipher for a 32-byte key.
func NewFieldCipher(key []byte) (*FieldCipher, error) {
	if len(key) != AES256KeyLen {
		return nil, ErrBadKeyLength
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("security: create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("security: create gcm: %w", err)
	}
	return &FieldCipher{aead: aead}, nil
}

// Encrypt returns the base64 ciphertext of plaintext.
func (c *FieldCipher) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("security: generate nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt reverses Encrypt. It returns ErrCiphertext when the value was changed or uses another key.
func (c *FieldCipher) Decrypt(encoded string) (string, error) {
	sealed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(sealed) < c.aead.NonceSize() {
		return "", ErrCiphertext
	}
	nonce, body := sealed[:c.aead.NonceSize()], sealed[c.aead.NonceSize():]
	plain, err := c.aead.Open(nil, nonce, body, nil)
	if err != nil {
		return "", ErrCiphertext
	}
	return string(plain), nil
}
