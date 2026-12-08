package service

import (
	"context"
	"fmt"
	"strings"

	"ryde-service/internal/dto"
	"ryde-service/internal/model"
	"ryde-service/internal/repository"
)

const (
	minVehicleYear     = 1980 // older vehicles are not accepted for ride-hailing
	maxPlateLength     = 15   // vehicles.plate_number VARCHAR(15)
	futureModelYearGap = 1    // next year's models are already sold
)

// VehicleInput is the one vehicle registered with a driver.
type VehicleInput struct {
	Type        string
	Make        string
	Model       string
	Colour      string
	Year        int
	PlateNumber string
	Seats       int
}

// PayoutAccountInput is the bank account for payouts. It is validated but not stored:
// the payment gateway that turns it into payout_account_ref is not integrated yet.
type PayoutAccountInput struct {
	BankCode          string
	AccountNumber     string
	AccountHolderName string
}

// RegisterDriverInput is the data needed to create a driver account.
type RegisterDriverInput struct {
	AccountInput
	LicenceNumber string
	Vehicle       VehicleInput
	PayoutAccount PayoutAccountInput
}

// RegisteredDriver is the new account, its vehicle and the token for the authenticator setup.
type RegisteredDriver struct {
	Driver     model.Driver
	Vehicle    model.Vehicle
	SetupToken IssuedToken
}

// DriverStore is what DriverService needs from the data layer.
type DriverStore interface {
	CreateWithVehicle(ctx context.Context, d model.Driver, v model.Vehicle) (model.Driver, model.Vehicle, error)
}

// DriverService implements the driver use cases.
type DriverService struct {
	driverRepo repository.DriverRepository

	store       DriverStore
	hasher      PasswordHasher
	cipher      FieldEncrypter
	setupTokens SetupTokenIssuer
	now         Clock
}

// NewDriverService returns a DriverService.
func NewDriverService(store DriverStore, hasher PasswordHasher, cipher FieldEncrypter, setupTokens SetupTokenIssuer, now Clock) *DriverService {
	return &DriverService{store: store, hasher: hasher, cipher: cipher, setupTokens: setupTokens, now: clockOrDefault(now)}
}

// Register validates the input, stores the driver with one vehicle and issues a setup token.
// The licence number is stored encrypted. The driver becomes active once the authenticator setup
// is finished (no manual review).
// Errors: model.ErrInvalidInput, model.ErrWeakPassword, model.ErrEmailTaken, model.ErrPhoneTaken,
// model.ErrPlateTaken.
func (s *DriverService) Register(ctx context.Context, in RegisterDriverInput) (RegisteredDriver, error) {
	account, err := validateAccount(in.AccountInput)
	if err != nil {
		return RegisteredDriver{}, err
	}
	licence := strings.TrimSpace(in.LicenceNumber)
	if licence == "" {
		return RegisteredDriver{}, fmt.Errorf("%w: licence number is required", model.ErrInvalidInput)
	}
	now := s.now()
	vehicle, err := validateVehicle(in.Vehicle, now.Year())
	if err != nil {
		return RegisteredDriver{}, err
	}
	if err := validatePayoutAccount(in.PayoutAccount); err != nil {
		return RegisteredDriver{}, err
	}

	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return RegisteredDriver{}, fmt.Errorf("service: hash password: %w", err)
	}
	licenceEnc, err := s.cipher.Encrypt(licence)
	if err != nil {
		return RegisteredDriver{}, fmt.Errorf("service: encrypt licence number: %w", err)
	}

	driver, vehicle, err := s.store.CreateWithVehicle(ctx, model.Driver{
		Email:            account.Email,
		Phone:            account.Phone,
		FullName:         account.FullName,
		PasswordHash:     hash,
		LicenceNumberEnc: licenceEnc,
		PayoutAccountRef: nil, // PLACEHOLDER: payment gateway not integrated; see README "Known gaps" G-2.
		ConsentVersion:   account.ConsentVersion,
		ConsentAt:        now,
	}, vehicle)
	if err != nil {
		return RegisteredDriver{}, err
	}
	setup, err := s.setupTokens.IssueSetupToken(driver.ID)
	if err != nil {
		return RegisteredDriver{}, err
	}
	return RegisteredDriver{Driver: driver, Vehicle: vehicle, SetupToken: setup}, nil
}

func (s *DriverService) ToggleAvail(ctx context.Context, id string) (*dto.AvailabilityResponseDto, error) {
	driver, err := s.driverRepo.ToggleAvail(ctx, id)

	if err != nil {
		return nil, err
	}

	online := driver.DriverAvailability == model.DriverAvailabilityAvailable

	return &dto.AvailabilityResponseDto{
		Online:             &online,
		DriverAvailability: driver.DriverAvailability,
		Since:              driver.Since,
	}, nil
}

func (s *DriverService) GetStatus(ctx context.Context, id string) (*dto.DriverStatusResponseDto, error) {
	status, err := s.driverRepo.GetStatus(ctx, id)

	if err != nil {
		return nil, err
	}

	return &dto.DriverStatusResponseDto{
		DriverAvailability: status.DriverAvailability,
		Since:              status.Since,
		OfferID:            status.OfferID,
		OfferExpiry:        status.OfferExpiry,
		BookingID:          status.BookingID,
		PaymentDueBy:       status.PaymentDueBy,
	}, nil
}

func (s *DriverService) PostLocation(ctx context.Context, req dto.LocationUpdateRequestDto) error {
	err := s.driverRepo.PostLocation(ctx, req)

	if err != nil {
		return err
	}

	return nil
}

// validateVehicle checks the vehicle rules of the schema (seats per type) and normalizes the plate.
func validateVehicle(in VehicleInput, currentYear int) (model.Vehicle, error) {
	v := model.Vehicle{
		Type:        model.VehicleType(strings.ToLower(strings.TrimSpace(in.Type))),
		Make:        strings.TrimSpace(in.Make),
		Model:       strings.TrimSpace(in.Model),
		Colour:      strings.TrimSpace(in.Colour),
		Year:        in.Year,
		PlateNumber: normalizePlate(in.PlateNumber),
		Seats:       in.Seats,
	}
	if v.Make == "" || v.Model == "" || v.Colour == "" || v.PlateNumber == "" {
		return model.Vehicle{}, fmt.Errorf("%w: vehicle make, model, colour and plate number are required", model.ErrInvalidInput)
	}
	if len(v.PlateNumber) > maxPlateLength {
		return model.Vehicle{}, fmt.Errorf("%w: plate number has at most %d characters", model.ErrInvalidInput, maxPlateLength)
	}
	if v.Year < minVehicleYear || v.Year > currentYear+futureModelYearGap {
		return model.Vehicle{}, fmt.Errorf("%w: vehicle year must be between %d and %d", model.ErrInvalidInput, minVehicleYear, currentYear+futureModelYearGap)
	}

	maxSeats, ok := model.MaxSeats(v.Type)
	if !ok {
		return model.Vehicle{}, fmt.Errorf("%w: vehicle type must be car or motorbike", model.ErrInvalidInput)
	}
	if v.Seats < 1 || v.Seats > maxSeats {
		return model.Vehicle{}, fmt.Errorf("%w: a %s has 1 to %d passenger seats", model.ErrInvalidInput, v.Type, maxSeats)
	}
	return v, nil
}

func validatePayoutAccount(in PayoutAccountInput) error {
	if strings.TrimSpace(in.BankCode) == "" || strings.TrimSpace(in.AccountNumber) == "" ||
		strings.TrimSpace(in.AccountHolderName) == "" {
		return fmt.Errorf("%w: bank code, account number and account holder name are required", model.ErrInvalidInput)
	}
	return nil
}

// normalizePlate upper-cases the plate and collapses whitespace: " b  1234 xyz" becomes "B 1234 XYZ",
// so the UNIQUE constraint catches the same plate typed differently.
func normalizePlate(raw string) string {
	return strings.ToUpper(strings.Join(strings.Fields(raw), " "))
}
