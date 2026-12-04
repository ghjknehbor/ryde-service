package dto

// ErrorResponse is the body of every error response: {"error": {"code": ..., "message": ...}}.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody holds the machine-readable code and the message for the app to show.
// SetupToken is set only with TOTP_SETUP_REQUIRED, LockedUntil only with ACCOUNT_LOCKED.
type ErrorBody struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	SetupToken  string `json:"setup_token,omitempty"`
	LockedUntil string `json:"locked_until,omitempty"`
}
