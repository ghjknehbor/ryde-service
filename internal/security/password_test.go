package security_test

import (
	"errors"
	"strings"
	"testing"

	"ryde-service/internal/security"
)

func TestHash_ProducesVerifiablePHCString(t *testing.T) {
	hasher := security.NewArgon2idHasher()

	hash, err := hasher.Hash("correct horse")

	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("Hash() = %q, want PHC argon2id prefix", hash)
	}
	ok, err := hasher.Verify("correct horse", hash)
	if err != nil || !ok {
		t.Errorf("Verify(correct password) = %v, %v; want true, nil", ok, err)
	}
}

func TestHash_UsesRandomSalt(t *testing.T) {
	hasher := security.NewArgon2idHasher()

	first, _ := hasher.Hash("same password")
	second, _ := hasher.Hash("same password")

	if first == second {
		t.Error("two hashes of the same password are equal; salt is not random")
	}
}

func TestVerify_WrongPassword(t *testing.T) {
	hasher := security.NewArgon2idHasher()
	hash, _ := hasher.Hash("correct horse")

	ok, err := hasher.Verify("wrong horse", hash)

	if err != nil || ok {
		t.Errorf("Verify(wrong password) = %v, %v; want false, nil", ok, err)
	}
}

func TestVerify_MalformedHash(t *testing.T) {
	hasher := security.NewArgon2idHasher()

	for _, encoded := range []string{"", "plain", "$bcrypt$v=19$m=1,t=1,p=1$a$b", "$argon2id$v=19$m=x$a$b"} {
		if _, err := hasher.Verify("pw", encoded); !errors.Is(err, security.ErrMalformedHash) {
			t.Errorf("Verify(%q) error = %v, want ErrMalformedHash", encoded, err)
		}
	}
}
