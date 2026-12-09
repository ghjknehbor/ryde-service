package server_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/booking"
	"ryde-service/internal/controller/driver"
	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/controller/system"
	"ryde-service/internal/model"
	"ryde-service/internal/security"
	"ryde-service/internal/server"
	"ryde-service/internal/service"
)

// profileRoutes are the 11 routes of passenger_profile.yaml and driver_profile.yaml.
var profileRoutes = []string{
	"GET /api/v1/passengers/me",
	"PATCH /api/v1/passengers/me",
	"PUT /api/v1/passengers/me/photo",
	"DELETE /api/v1/passengers/me/photo",
	"GET /api/v1/drivers/me",
	"PATCH /api/v1/drivers/me",
	"PUT /api/v1/drivers/me/vehicle",
	"PUT /api/v1/drivers/me/payout-account",
	"PUT /api/v1/drivers/me/photo",
	"DELETE /api/v1/drivers/me/photo",
	"GET /api/v1/media/profile-photos/:file_name",
}

func TestNewRouter_MountsProfileRoutes(t *testing.T) {
	mounted := map[string]bool{}
	for _, r := range newRouter().Routes() {
		mounted[r.Method+" "+r.Path] = true
	}

	for _, want := range append(profileRoutes, "GET /api/v1/passengers/:id") {
		if !mounted[want] {
			t.Errorf("route %s not mounted", want)
		}
	}
}

// TestNewRouter_ProfileRoutesNeedTheirRolesToken: no token, a token of the other role and a
// non-access token are all refused before any use case runs (the use cases here are nil).
func TestNewRouter_ProfileRoutesNeedTheirRolesToken(t *testing.T) {
	router, tokens := newRouterWithAuth(t)
	passengerToken := issue(t, tokens, model.RolePassenger, security.TokenTypeAccess)
	driverToken := issue(t, tokens, model.RoleDriver, security.TokenTypeAccess)
	driverSetupToken := issue(t, tokens, model.RoleDriver, security.TokenTypeSetup)

	for _, route := range profileRoutes {
		method, path, _ := strings.Cut(route, " ")
		if strings.HasPrefix(path, "/api/v1/media/") {
			continue // public
		}
		wrong := driverToken
		if strings.HasPrefix(path, "/api/v1/drivers/") {
			wrong = passengerToken
		}
		for name, token := range map[string]string{"none": "", "other role": wrong, "setup token": driverSetupToken} {
			req := httptest.NewRequest(method, path, strings.NewReader("{}"))
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"UNAUTHORIZED"`) {
				t.Errorf("%s with %s token: status %d body %s, want 401 UNAUTHORIZED", route, name, rec.Code, rec.Body)
			}
		}
	}
}

func TestNewRouter_MediaRouteIsPublic(t *testing.T) {
	router, _ := newRouterWithAuth(t)
	rec := httptest.NewRecorder()

	// A malformed name is a 404 from the controller, not a 401 from a token check.
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/media/profile-photos/nope.jpg", nil))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 (no token needed)", rec.Code)
	}
}

// TestNewRouter_PhotoUploadGetsLargerBodyCap: a photo over 64 KiB passes the body cap of the photo
// route but not of other routes; over 5 MiB it is refused with 413.
func TestNewRouter_PhotoUploadGetsLargerBodyCap(t *testing.T) {
	photos := &recordingPhotos{}
	gin.SetMode(gin.TestMode)
	router := server.NewRouter(server.Controllers{
		PassengerAuth:      passenger.NewAuthController(nil, nil),
		PassengerBooking:   passenger.NewBookingController(nil, nil),
		PassengerProfile:   passenger.NewProfileController(fixedProfiles{}, photos, allowAll{}),
		PassengerPayment:   passenger.NewPaymentController(nil, nil),
		PassengerPlaces:    passenger.NewPlacesController(nil, nil),
		PassengerTracking:  passenger.NewTrackingController(nil, nil),
		PassengerAfterTrip: passenger.NewAfterTripController(nil, nil),
		DriverAuth:         driver.NewAuthController(nil, nil),
		DriverAvailability: driver.NewAvailabilityController(nil, nil),
		DriverOffer:        driver.NewOfferController(nil, nil),
		DriverProfile:      driver.NewProfileController(nil, nil, nil),
		DriverTrip:         driver.NewTripController(nil, nil),
		BookingCancel:      booking.NewCancelController(nil, nil, nil, nil),
		ProfilePhoto:       system.NewProfilePhotoController(nil),
		PaymentWebhook:     system.NewPaymentWebhookController(nil),
	})

	rec := uploadPhoto(router, 200<<10)
	if rec.Code != http.StatusOK || photos.read != 200<<10 {
		t.Errorf("200 KiB photo: status %d, %d bytes read; want 200 and the whole photo (body %s)", rec.Code, photos.read, rec.Body)
	}

	rec = uploadPhoto(router, model.MaxPhotoBytes+(100<<10))
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), `"PHOTO_TOO_LARGE"`) {
		t.Errorf("over 5 MiB: status %d body %s, want 413 PHOTO_TOO_LARGE", rec.Code, rec.Body)
	}
}

func uploadPhoto(router http.Handler, size int) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("photo", "me.jpg")
	_, _ = part.Write(bytes.Repeat([]byte{1}, size))
	_ = form.Close()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/passengers/me/photo", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer any")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// newRouterWithAuth mounts every controller with nil use cases but real role-bound token checks.
func newRouterWithAuth(t *testing.T) (*gin.Engine, *security.TokenIssuer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens, err := security.NewTokenIssuer([]byte(strings.Repeat("s", security.MinJWTSecretLength)), nil)
	if err != nil {
		t.Fatal(err)
	}
	authFor := func(role model.Role) *service.AuthService {
		auth, err := service.NewAuthService(role, service.AuthDeps{Tokens: tokens, Hasher: plainHasher{}})
		if err != nil {
			t.Fatal(err)
		}
		return auth
	}
	passengerAuth, driverAuth := authFor(model.RolePassenger), authFor(model.RoleDriver)
	return server.NewRouter(server.Controllers{
		PassengerAuth:      passenger.NewAuthController(nil, passengerAuth),
		PassengerBooking:   passenger.NewBookingController(nil, passengerAuth),
		PassengerProfile:   passenger.NewProfileController(nil, nil, passengerAuth),
		PassengerPayment:   passenger.NewPaymentController(nil, passengerAuth),
		PassengerPlaces:    passenger.NewPlacesController(nil, passengerAuth),
		PassengerTracking:  passenger.NewTrackingController(nil, passengerAuth),
		PassengerAfterTrip: passenger.NewAfterTripController(nil, passengerAuth),
		DriverAuth:         driver.NewAuthController(nil, driverAuth),
		DriverAvailability: driver.NewAvailabilityController(nil, driverAuth),
		DriverOffer:        driver.NewOfferController(nil, driverAuth),
		DriverProfile:      driver.NewProfileController(nil, nil, driverAuth),
		DriverTrip:         driver.NewTripController(nil, driverAuth),
		BookingCancel:      booking.NewCancelController(nil, nil, passengerAuth, driverAuth),
		ProfilePhoto:       system.NewProfilePhotoController(noPhotos{}),
		PaymentWebhook:     system.NewPaymentWebhookController(nil),
	}), tokens
}

func issue(t *testing.T, tokens *security.TokenIssuer, role model.Role, typ security.TokenType) string {
	t.Helper()
	token, err := tokens.Issue("u-1", string(role), typ, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// plainHasher skips Argon2: the token checks never hash.
type plainHasher struct{}

func (plainHasher) Hash(p string) (string, error)          { return p, nil }
func (plainHasher) Verify(p, encoded string) (bool, error) { return p == encoded, nil }

// allowAll accepts any token as user u-1.
type allowAll struct{}

func (allowAll) Authenticate(string) (string, error) { return "u-1", nil }

// fixedProfiles returns an empty passenger.
type fixedProfiles struct{}

func (fixedProfiles) Get(_ context.Context, _ string) (model.Passenger, error) {
	return model.Passenger{}, nil
}
func (fixedProfiles) Profile(_ context.Context, _ string) (model.Passenger, error) {
	return model.Passenger{}, nil
}

// noPhotos knows no photo.
type noPhotos struct{}

func (noPhotos) Path(string) (string, error) { return "", model.ErrPhotoNotFound }

// recordingPhotos is a profile.AccountUseCase that reads the whole upload and counts its bytes.
type recordingPhotos struct{ read int64 }

func (r *recordingPhotos) UpdateAccount(context.Context, string, service.ProfileChangesInput) error {
	return nil
}

func (r *recordingPhotos) SetPhoto(_ context.Context, _ string, upload io.Reader) error {
	n, err := io.Copy(io.Discard, upload)
	r.read = n
	return err
}

func (r *recordingPhotos) RemovePhoto(context.Context, string) error { return nil }
