package security_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"ryde-service/internal/security"
)

const (
	testSecret     = "0123456789abcdef0123456789abcdef"
	rolePassenger  = "PASSENGER"
	roleDriver     = "DRIVER"
	testUserID     = "a1b2c3d4-0000-4000-8000-000000000001"
	tokenLifetime  = 5 * time.Minute
	testTOTPSecret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	totpStepSecs   = 30
)

var fixedNow = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func newIssuerAt(t *testing.T, now time.Time) *security.TokenIssuer {
	t.Helper()
	issuer, err := security.NewTokenIssuer([]byte(testSecret), func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewTokenIssuer() error = %v", err)
	}
	return issuer
}

func issueMFAToken(t *testing.T) string {
	t.Helper()
	token, err := newIssuerAt(t, fixedNow).Issue(testUserID, rolePassenger, security.TokenTypeMFA, tokenLifetime)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	return token
}

func TestTokenIssuer_RoundTrip(t *testing.T) {
	token := issueMFAToken(t)

	claims, err := newIssuerAt(t, fixedNow).Parse(token, security.TokenTypeMFA, rolePassenger)

	if err != nil || claims.Subject != testUserID || claims.Role != rolePassenger || claims.ID == "" {
		t.Errorf("Parse() = %+v, %v; want subject, role and jti", claims, err)
	}
}

func TestTokenIssuer_Rejects(t *testing.T) {
	otherKey, err := security.NewTokenIssuer([]byte(strings.Repeat("x", 32)), func() time.Time { return fixedNow })
	if err != nil {
		t.Fatalf("NewTokenIssuer() error = %v", err)
	}
	tests := []struct {
		name    string
		issuer  *security.TokenIssuer
		token   string
		typ     security.TokenType
		role    string
		wantErr error
	}{
		{name: "wrong type", issuer: newIssuerAt(t, fixedNow), token: issueMFAToken(t),
			typ: security.TokenTypeAccess, role: rolePassenger, wantErr: security.ErrTokenInvalid},
		{name: "wrong role", issuer: newIssuerAt(t, fixedNow), token: issueMFAToken(t),
			typ: security.TokenTypeMFA, role: roleDriver, wantErr: security.ErrTokenInvalid},
		{name: "other key", issuer: otherKey, token: issueMFAToken(t),
			typ: security.TokenTypeMFA, role: rolePassenger, wantErr: security.ErrTokenInvalid},
		{name: "garbage", issuer: newIssuerAt(t, fixedNow), token: "not-a-jwt",
			typ: security.TokenTypeMFA, role: rolePassenger, wantErr: security.ErrTokenInvalid},
		{name: "expired", issuer: newIssuerAt(t, fixedNow.Add(tokenLifetime+time.Second)), token: issueMFAToken(t),
			typ: security.TokenTypeMFA, role: rolePassenger, wantErr: security.ErrTokenExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.issuer.Parse(tt.token, tt.typ, tt.role)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Parse() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestNewTokenIssuer_RejectsShortSecret(t *testing.T) {
	if _, err := security.NewTokenIssuer([]byte("short"), nil); !errors.Is(err, security.ErrWeakSecret) {
		t.Errorf("NewTokenIssuer(short) error = %v, want ErrWeakSecret", err)
	}
}

func TestTOTP_GenerateGivesAuthenticatorURI(t *testing.T) {
	enrollment, err := security.NewTOTP().Generate("budi@example.com")

	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if !strings.HasPrefix(enrollment.URI, "otpauth://totp/Ryde:budi@example.com?") ||
		!strings.Contains(enrollment.URI, "secret="+enrollment.Secret) ||
		!strings.Contains(enrollment.URI, "issuer=Ryde") {
		t.Errorf("URI = %q, want an otpauth URI with secret and issuer", enrollment.URI)
	}
}

func TestTOTP_ValidateAllowsOneStepSkew(t *testing.T) {
	helper := security.NewTOTP()
	tests := []struct {
		name   string
		codeAt time.Time
		wantOK bool
	}{
		{name: "current step", codeAt: fixedNow, wantOK: true},
		{name: "previous step", codeAt: fixedNow.Add(-totpStepSecs * time.Second), wantOK: true},
		{name: "next step", codeAt: fixedNow.Add(totpStepSecs * time.Second), wantOK: true},
		{name: "two steps old", codeAt: fixedNow.Add(-2 * totpStepSecs * time.Second), wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := helper.Code(testTOTPSecret, tt.codeAt)
			if err != nil {
				t.Fatalf("Code() error = %v", err)
			}

			step, ok := helper.Validate(testTOTPSecret, code, fixedNow)

			if ok != tt.wantOK {
				t.Fatalf("Validate() ok = %v, want %v", ok, tt.wantOK)
			}
			if ok && step != tt.codeAt.Unix()/totpStepSecs {
				t.Errorf("Validate() step = %d, want %d", step, tt.codeAt.Unix()/totpStepSecs)
			}
		})
	}
}

func TestTOTP_ValidateRejectsWrongCode(t *testing.T) {
	helper := security.NewTOTP()
	valid, err := helper.Code(testTOTPSecret, fixedNow)
	if err != nil {
		t.Fatalf("Code() error = %v", err)
	}
	// Flip the last digit so the code is guaranteed wrong for the current step.
	wrong := valid[:5] + string('0'+(valid[5]-'0'+1)%10)

	if _, ok := helper.Validate(testTOTPSecret, wrong, fixedNow); ok {
		t.Errorf("Validate(%s) ok = true, want false (valid is %s)", wrong, valid)
	}
}

func TestFieldCipher_RoundTrip(t *testing.T) {
	c, err := security.NewFieldCipher([]byte(testSecret))
	if err != nil {
		t.Fatalf("NewFieldCipher() error = %v", err)
	}

	first, err := c.Encrypt(testTOTPSecret)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}
	second, _ := c.Encrypt(testTOTPSecret)

	if first == second {
		t.Error("Encrypt() twice gave the same ciphertext, want a fresh nonce each time")
	}
	if plain, err := c.Decrypt(first); err != nil || plain != testTOTPSecret {
		t.Errorf("Decrypt() = %q, %v; want the plaintext", plain, err)
	}
}

func TestFieldCipher_RejectsTamperedCiphertextAndBadKey(t *testing.T) {
	c, err := security.NewFieldCipher([]byte(testSecret))
	if err != nil {
		t.Fatalf("NewFieldCipher() error = %v", err)
	}
	encrypted, _ := c.Encrypt(testTOTPSecret)
	tampered := []byte(encrypted)
	tampered[len(tampered)-3] ^= 1

	if _, err := c.Decrypt(string(tampered)); !errors.Is(err, security.ErrCiphertext) {
		t.Errorf("Decrypt(tampered) error = %v, want ErrCiphertext", err)
	}
	if _, err := security.NewFieldCipher([]byte("short")); !errors.Is(err, security.ErrBadKeyLength) {
		t.Errorf("NewFieldCipher(short) error = %v, want ErrBadKeyLength", err)
	}
}

func TestBackupCodes(t *testing.T) {
	format := regexp.MustCompile(`^[2-9A-HJKMNP-Z]{4}-[2-9A-HJKMNP-Z]{4}$`)

	code, err := security.NewBackupCode()

	if err != nil || !format.MatchString(code) {
		t.Fatalf("NewBackupCode() = %q, %v; want XXXX-XXXX", code, err)
	}
	if got := security.NormalizeBackupCode(" 7kq2-9xma "); got != "7KQ29XMA" {
		t.Errorf("NormalizeBackupCode() = %q, want 7KQ29XMA", got)
	}
}

func TestRefreshTokenAndHash(t *testing.T) {
	token, err := security.NewRefreshToken()

	if err != nil || !strings.HasPrefix(token, "rt_") || len(token) != len("rt_")+43 {
		t.Fatalf("NewRefreshToken() = %q, %v; want rt_ plus 43 chars", token, err)
	}
	if h := security.SHA256Hex("abc"); h != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("SHA256Hex(abc) = %s, want the FIPS 180-2 test vector", h)
	}
}

func TestIsCommonPassword(t *testing.T) {
	tests := []struct {
		password string
		want     bool
	}{
		{password: "12345678", want: true},
		{password: "QWERTYUIOP", want: true}, // case-insensitive
		{password: "S3cure-pass!x", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.password, func(t *testing.T) {
			if got := security.IsCommonPassword(tt.password); got != tt.want {
				t.Errorf("IsCommonPassword(%q) = %v, want %v", tt.password, got, tt.want)
			}
		})
	}
}
