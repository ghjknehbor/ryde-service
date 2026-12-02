package dto

// Status values of the auth responses.
const (
	StatusTOTPSetupRequired = "totp_setup_required"
	StatusActive            = "active"
)

// TOTPSetupResponse is the body of POST .../auth/totp/setup.
type TOTPSetupResponse struct {
	OTPAuthURI string `json:"otpauth_uri"`
	Secret     string `json:"secret"`
}

// TOTPVerifyRequest is the body of POST .../auth/totp/verify.
type TOTPVerifyRequest struct {
	Code string `json:"code" binding:"required,len=6,numeric"`
}

// TOTPVerifyResponse is the body of a successful setup verification. It holds no tokens:
// the user logs in afterwards with password and authenticator code.
type TOTPVerifyResponse struct {
	Status      string   `json:"status"`
	BackupCodes []string `json:"backup_codes"`
}

// LoginRequest is the body of POST .../auth/login.
type LoginRequest struct {
	Identifier string `json:"identifier" binding:"required,max=150"`
	Password   string `json:"password" binding:"required,max=128"`
}

// LoginResponse is the body of a successful login step 1.
type LoginResponse struct {
	MFAToken  string `json:"mfa_token"`
	ExpiresIn int    `json:"expires_in"`
}

// LoginTwoFactorRequest is the body of POST .../auth/login/2fa. Exactly one of Code and BackupCode
// must be set; the service checks that.
type LoginTwoFactorRequest struct {
	MFAToken   string `json:"mfa_token" binding:"required"`
	Code       string `json:"code" binding:"omitempty,len=6,numeric"`
	BackupCode string `json:"backup_code" binding:"omitempty,max=20"`
}

// LoginTwoFactorResponse is the body of a successful login.
type LoginTwoFactorResponse struct {
	TokenResponse
	User UserResponse `json:"user"`
}

// RefreshRequest is the body of POST .../auth/refresh.
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required,max=100"`
}

// LogoutRequest is the body of POST .../auth/logout.
type LogoutRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required,max=100"`
}

// TokenResponse is an access and refresh token pair.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

// UserResponse is the basic profile returned at login.
type UserResponse struct {
	ID              string  `json:"id"`
	Role            string  `json:"role"`
	FullName        string  `json:"full_name"`
	ProfilePhotoURL *string `json:"profile_photo_url"`
}
