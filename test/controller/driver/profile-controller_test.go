package driver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/driver"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
	ct "ryde-service/test/controller/controllertest"
)

const (
	driverMePath = ct.APIPrefix + "/drivers/me"
	vehicleBody  = `{"type":"motorbike","make":"Honda","model":"Vario","colour":"Black","year":2023,` +
		`"plate_number":"B 77 XY","seats":1}`
	payoutBody = `{"bank_code":"BCA","account_number":"1234567890","account_holder_name":"Andi"}`
)

// fakeDriverProfiles is a driver.ProfileUseCase with a canned profile; it records its inputs.
type fakeDriverProfiles struct {
	profile    service.DriverProfile
	profileErr error
	changeErr  error

	vehicles []service.VehicleInput
	payouts  []service.PayoutAccountInput
}

func (f *fakeDriverProfiles) Profile(context.Context, string) (service.DriverProfile, error) {
	return f.profile, f.profileErr
}

func (f *fakeDriverProfiles) ReplaceVehicle(_ context.Context, _ string, in service.VehicleInput) error {
	f.vehicles = append(f.vehicles, in)
	return f.changeErr
}

func (f *fakeDriverProfiles) UpdatePayoutAccount(_ context.Context, _ string, in service.PayoutAccountInput) error {
	f.payouts = append(f.payouts, in)
	return f.changeErr
}

func driverProfile() service.DriverProfile {
	rating := 4.9
	return service.DriverProfile{
		Driver: model.Driver{
			ID: ct.TestUserID, Email: "andi@example.com", Phone: "+628129876543", FullName: "Andi",
			Status: model.DriverStatusActive, RatingAvg: &rating, RatingCount: 230, PasswordHash: "secret",
			LicenceNumberEnc: "cipher", CreatedAt: time.Date(2026, 11, 30, 9, 17, 0, 0, time.UTC),
		},
		Vehicle: model.Vehicle{ID: "v-1", DriverID: ct.TestUserID, Type: model.VehicleTypeCar, Make: "Toyota",
			Model: "Avanza", Colour: "Silver", Year: 2021, PlateNumber: "B 1234 XYZ", Seats: 6},
		LicenceLast4: "5678",
	}
}

func newDriverMeRouter(profiles *fakeDriverProfiles, account *ct.FakeAccount) *gin.Engine {
	router := ct.NewRouter()
	driver.NewProfileController(profiles, account, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestDriverMe_Get(t *testing.T) {
	router := newDriverMeRouter(&fakeDriverProfiles{profile: driverProfile()}, &ct.FakeAccount{})

	rec := ct.DoRequestWithToken(router, http.MethodGet, driverMePath, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, "")
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id": ct.TestUserID, "email": "andi@example.com", "phone": "+628129876543", "full_name": "Andi",
		"profile_photo_url": nil, "licence_number_last4": "5678", "account_status": "active",
		"rating_avg": 4.9, "rating_count": float64(230), "payout_account_linked": false,
		"created_at": "2026-11-30T16:17:00+07:00",
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %v, want %v", k, body[k], v)
		}
	}
	if len(body) != len(want)+1 { // + vehicle
		t.Errorf("body has %d fields, want %d (no hash, no licence ciphertext): %s", len(body), len(want)+1, rec.Body)
	}
	vehicle, _ := body["vehicle"].(map[string]any)
	if vehicle["id"] != "v-1" || vehicle["type"] != "car" || vehicle["plate_number"] != "B 1234 XYZ" ||
		vehicle["seats"] != float64(6) || vehicle["year"] != float64(2021) || len(vehicle) != 8 {
		t.Errorf("vehicle = %v", vehicle)
	}
}

func TestDriverMe_NeedsToken(t *testing.T) {
	router := newDriverMeRouter(&fakeDriverProfiles{}, &ct.FakeAccount{})
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, driverMePath}, {http.MethodPatch, driverMePath},
		{http.MethodPut, driverMePath + "/vehicle"}, {http.MethodPut, driverMePath + "/payout-account"},
		{http.MethodPut, driverMePath + "/photo"}, {http.MethodDelete, driverMePath + "/photo"},
	} {
		rec := ct.DoRequestWithToken(router, r.method, r.path, "{}", "wrong-token")
		ct.AssertResponse(t, rec, http.StatusUnauthorized, `"UNAUTHORIZED"`)
	}
}

func TestDriverMe_PatchPassesLicence(t *testing.T) {
	account := &ct.FakeAccount{}
	router := newDriverMeRouter(&fakeDriverProfiles{profile: driverProfile()}, account)

	rec := ct.DoRequestWithToken(router, http.MethodPatch, driverMePath,
		`{"full_name":"Andi P","licence_number":"9999-0000"}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"licence_number_last4":"5678"`)
	in := account.Changes[0]
	if *in.FullName != "Andi P" || *in.LicenceNumber != "9999-0000" || in.Email != nil {
		t.Errorf("input = %+v", in)
	}
}

func TestDriverMe_PatchErrors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		accountErr error
		wantStatus int
		wantCode   string
	}{
		{name: "licence too long", body: `{"licence_number":"` + strings.Repeat("1", 51) + `"}`,
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "email taken", body: `{"email":"a@b.co"}`, accountErr: model.ErrEmailTaken, wantStatus: http.StatusConflict, wantCode: "EMAIL_TAKEN"},
		{name: "blank licence", body: `{"licence_number":" "}`, accountErr: model.ErrInvalidInput, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newDriverMeRouter(&fakeDriverProfiles{}, &ct.FakeAccount{Err: tt.accountErr})

			rec := ct.DoRequestWithToken(router, http.MethodPatch, driverMePath, tt.body, ct.ValidAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"`+tt.wantCode+`"`)
		})
	}
}

func TestDriverMe_ReplaceVehicle(t *testing.T) {
	profiles := &fakeDriverProfiles{profile: driverProfile()}
	router := newDriverMeRouter(profiles, &ct.FakeAccount{})

	rec := ct.DoRequestWithToken(router, http.MethodPut, driverMePath+"/vehicle", vehicleBody, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"vehicle":{`)
	want := service.VehicleInput{Type: "motorbike", Make: "Honda", Model: "Vario", Colour: "Black", Year: 2023,
		PlateNumber: "B 77 XY", Seats: 1}
	if len(profiles.vehicles) != 1 || profiles.vehicles[0] != want {
		t.Errorf("vehicles = %+v, want %+v", profiles.vehicles, want)
	}
}

func TestDriverMe_ReplaceVehicleErrors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		useCaseErr error
		wantStatus int
		wantCode   string
	}{
		{name: "missing field", body: `{"type":"car"}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "unknown type", body: strings.Replace(vehicleBody, "motorbike", "truck", 1), wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "busy", body: vehicleBody, useCaseErr: model.ErrDriverBusy, wantStatus: http.StatusConflict, wantCode: "DRIVER_BUSY"},
		{name: "plate taken", body: vehicleBody, useCaseErr: model.ErrPlateTaken, wantStatus: http.StatusConflict, wantCode: "PLATE_TAKEN"},
		{name: "rule broken", body: vehicleBody, useCaseErr: model.ErrInvalidInput, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newDriverMeRouter(&fakeDriverProfiles{changeErr: tt.useCaseErr}, &ct.FakeAccount{})

			rec := ct.DoRequestWithToken(router, http.MethodPut, driverMePath+"/vehicle", tt.body, ct.ValidAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"`+tt.wantCode+`"`)
		})
	}
}

func TestDriverMe_UpdatePayoutAccount(t *testing.T) {
	profiles := &fakeDriverProfiles{profile: driverProfile()}
	router := newDriverMeRouter(profiles, &ct.FakeAccount{})

	rec := ct.DoRequestWithToken(router, http.MethodPut, driverMePath+"/payout-account", payoutBody, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"payout_account_linked":false`)
	want := service.PayoutAccountInput{BankCode: "BCA", AccountNumber: "1234567890", AccountHolderName: "Andi"}
	if len(profiles.payouts) != 1 || profiles.payouts[0] != want {
		t.Errorf("payouts = %+v, want %+v", profiles.payouts, want)
	}
	if strings.Contains(rec.Body.String(), "1234567890") {
		t.Error("the account number is echoed in the response")
	}

	rec = ct.DoRequestWithToken(router, http.MethodPut, driverMePath+"/payout-account", `{"bank_code":"BCA"}`, ct.ValidAccess)
	ct.AssertResponse(t, rec, http.StatusBadRequest, `"VALIDATION_ERROR"`)
}

func TestDriverMe_Photo(t *testing.T) {
	account := &ct.FakeAccount{}
	router := newDriverMeRouter(&fakeDriverProfiles{profile: driverProfile()}, account)

	rec := ct.DoUpload(router, driverMePath+"/photo", "photo", []byte("jpeg"))
	ct.AssertResponse(t, rec, http.StatusOK, `"licence_number_last4"`)

	rec = ct.DoRequestWithToken(router, http.MethodDelete, driverMePath+"/photo", "", ct.ValidAccess)
	ct.AssertResponse(t, rec, http.StatusOK, "")

	if len(account.Photos) != 1 || account.Removed != 1 {
		t.Errorf("photos %d, removed %d; want 1 and 1", len(account.Photos), account.Removed)
	}
}
