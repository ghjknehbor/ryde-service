package dto

// RegisterDriverRequest is the body of POST /api/v1/driver/auth/register.
type RegisterDriverRequest struct {
	AccountRequest
	LicenceNumber string               `json:"licence_number" binding:"required,max=50"`
	Vehicle       VehicleRegistration  `json:"vehicle" binding:"required"`
	PayoutAccount PayoutAccountRequest `json:"payout_account" binding:"required"`
}

// VehicleRegistration is the one vehicle a driver registers with.
type VehicleRegistration struct {
	Type        string `json:"type" binding:"required,oneof=car motorbike"`
	Make        string `json:"make" binding:"required,max=60"`
	Model       string `json:"model" binding:"required,max=60"`
	Colour      string `json:"colour" binding:"required,max=30"`
	Year        int    `json:"year" binding:"required"`
	PlateNumber string `json:"plate_number" binding:"required,max=15"`
	Seats       int    `json:"seats" binding:"required,min=1"`
}

// PayoutAccountRequest is passed to the payment gateway, never stored.
type PayoutAccountRequest struct {
	BankCode          string `json:"bank_code" binding:"required,max=20"`
	AccountNumber     string `json:"account_number" binding:"required,max=34"`
	AccountHolderName string `json:"account_holder_name" binding:"required,max=150"`
}

// RegisterDriverResponse is the 201 body of driver registration.
type RegisterDriverResponse struct {
	UserID              string `json:"user_id"`
	Role                string `json:"role"`
	VehicleID           string `json:"vehicle_id"`
	Status              string `json:"status"`
	SetupToken          string `json:"setup_token"`
	SetupTokenExpiresIn int    `json:"setup_token_expires_in"`
}
