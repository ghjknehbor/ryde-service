package passenger_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const mePath = ct.APIPrefix + "/passengers/me"

func profilePassenger() model.Passenger {
	photo, rating := "https://api.example/p.jpg", 4.5
	return model.Passenger{
		ID: ct.TestUserID, Email: "rina@example.com", Phone: "+628123456789", FullName: "Rina",
		ProfilePhotoURL: &photo, RatingAvg: &rating, RatingCount: 2, PasswordHash: "secret-hash",
		CreatedAt: time.Date(2026, 11, 30, 9, 17, 0, 0, time.UTC),
	}
}

// TestPassengerMe_ReachesTheOwnProfileNotTheIDRoute: /passengers/me is the static route, so the
// ID comes from the token and never from the path parameter of GET /passengers/:id.
func TestPassengerMe_ReachesTheOwnProfileNotTheIDRoute(t *testing.T) {
	var asked string
	router := newMeRouter(fakeProfiles{passenger: profilePassenger(), profileOf: &asked}, &ct.FakeAccount{})

	rec := ct.DoRequestWithToken(router, http.MethodGet, mePath, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, "")
	if asked != ct.TestUserID {
		t.Errorf("Profile asked for %q, want the token's user %q", asked, ct.TestUserID)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id": ct.TestUserID, "email": "rina@example.com", "phone": "+628123456789", "full_name": "Rina",
		"profile_photo_url": "https://api.example/p.jpg", "rating_avg": 4.5, "rating_count": float64(2),
		"created_at": "2026-11-30T16:17:00+07:00",
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %v, want %v", k, body[k], v)
		}
	}
	if len(body) != len(want) {
		t.Errorf("body has %d fields, want exactly %d (no password hash): %s", len(body), len(want), rec.Body)
	}
}

func TestPassengerMe_NeedsToken(t *testing.T) {
	router := newMeRouter(fakeProfiles{}, &ct.FakeAccount{})

	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		rec := ct.DoRequest(router, method, mePath, `{"full_name":"x"}`)
		ct.AssertResponse(t, rec, http.StatusUnauthorized, `"UNAUTHORIZED"`)
	}
	rec := ct.DoRequest(router, http.MethodDelete, mePath+"/photo", "")
	ct.AssertResponse(t, rec, http.StatusUnauthorized, `"UNAUTHORIZED"`)
}

func TestPassengerMe_AccountGoneIsUnauthorized(t *testing.T) {
	router := newMeRouter(fakeProfiles{err: model.ErrUnauthorized}, &ct.FakeAccount{})

	rec := ct.DoRequestWithToken(router, http.MethodGet, mePath, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusUnauthorized, `"UNAUTHORIZED"`)
}

func TestPassengerMe_Patch(t *testing.T) {
	account := &ct.FakeAccount{}
	router := newMeRouter(fakeProfiles{passenger: profilePassenger()}, account)

	rec := ct.DoRequestWithToken(router, http.MethodPatch, mePath,
		`{"full_name":"Rina W","email":"rina@example.com","phone":"0812","password":"n3w-pass-word","licence_number":"x"}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"full_name":"Rina"`)
	if len(account.Changes) != 1 {
		t.Fatalf("UpdateAccount called %d times, want 1", len(account.Changes))
	}
	in := account.Changes[0]
	if *in.FullName != "Rina W" || *in.Email != "rina@example.com" || *in.Phone != "0812" || *in.Password != "n3w-pass-word" {
		t.Errorf("input = %+v", in)
	}
	if in.LicenceNumber != nil {
		t.Error("a passenger PATCH passed a licence number on")
	}
	if account.UserIDs[0] != ct.TestUserID {
		t.Errorf("user = %q, want the token's", account.UserIDs[0])
	}
}

func TestPassengerMe_PatchOnlySentFields(t *testing.T) {
	account := &ct.FakeAccount{}
	router := newMeRouter(fakeProfiles{}, account)

	rec := ct.DoRequestWithToken(router, http.MethodPatch, mePath, `{"full_name":"Rina"}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, "")
	if in := account.Changes[0]; in.Email != nil || in.Phone != nil || in.Password != nil {
		t.Errorf("unsent fields set: %+v", in)
	}
}

func TestPassengerMe_PatchErrors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		accountErr error
		wantStatus int
		wantCode   string
	}{
		{name: "malformed email", body: `{"email":"not-an-email"}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "name too long", body: `{"full_name":"` + strings.Repeat("a", 151) + `"}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "not json", body: `{`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "nothing to change", body: `{}`, accountErr: model.ErrNothingToApply, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "weak password", body: `{"password":"x"}`, accountErr: model.ErrWeakPassword, wantStatus: http.StatusBadRequest, wantCode: "WEAK_PASSWORD"},
		{name: "email taken", body: `{"email":"a@b.co"}`, accountErr: model.ErrEmailTaken, wantStatus: http.StatusConflict, wantCode: "EMAIL_TAKEN"},
		{name: "phone taken", body: `{"phone":"0812"}`, accountErr: model.ErrPhoneTaken, wantStatus: http.StatusConflict, wantCode: "PHONE_TAKEN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newMeRouter(fakeProfiles{}, &ct.FakeAccount{Err: tt.accountErr})

			rec := ct.DoRequestWithToken(router, http.MethodPatch, mePath, tt.body, ct.ValidAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"`+tt.wantCode+`"`)
		})
	}
}

func TestPassengerMe_UploadPhoto(t *testing.T) {
	account := &ct.FakeAccount{}
	router := newMeRouter(fakeProfiles{passenger: profilePassenger()}, account)

	rec := ct.DoUpload(router, mePath+"/photo", "photo", []byte("jpeg bytes"))

	ct.AssertResponse(t, rec, http.StatusOK, `"profile_photo_url":"https://api.example/p.jpg"`)
	if len(account.Photos) != 1 || string(account.Photos[0]) != "jpeg bytes" {
		t.Errorf("photos = %q, want the uploaded file", account.Photos)
	}
}

func TestPassengerMe_UploadPhotoErrors(t *testing.T) {
	t.Run("wrong field", func(t *testing.T) {
		account := &ct.FakeAccount{}
		rec := ct.DoUpload(newMeRouter(fakeProfiles{}, account), mePath+"/photo", "picture", []byte("x"))
		ct.AssertResponse(t, rec, http.StatusBadRequest, `"PHOTO_INVALID"`)
		if len(account.Photos) != 0 {
			t.Error("use case called without a photo")
		}
	})
	t.Run("json body", func(t *testing.T) {
		rec := ct.DoRequestWithToken(newMeRouter(fakeProfiles{}, &ct.FakeAccount{}), http.MethodPut, mePath+"/photo", `{}`, ct.ValidAccess)
		ct.AssertResponse(t, rec, http.StatusBadRequest, `"PHOTO_INVALID"`)
	})
	for _, tt := range []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{model.ErrPhotoInvalid, http.StatusBadRequest, "PHOTO_INVALID"},
		{model.ErrPhotoTooLarge, http.StatusRequestEntityTooLarge, "PHOTO_TOO_LARGE"},
		{model.ErrUnauthorized, http.StatusUnauthorized, "UNAUTHORIZED"},
	} {
		t.Run(tt.wantCode, func(t *testing.T) {
			rec := ct.DoUpload(newMeRouter(fakeProfiles{}, &ct.FakeAccount{Err: tt.err}), mePath+"/photo", "photo", []byte("x"))
			ct.AssertResponse(t, rec, tt.wantStatus, `"`+tt.wantCode+`"`)
		})
	}
}

func TestPassengerMe_RemovePhoto(t *testing.T) {
	account := &ct.FakeAccount{}
	router := newMeRouter(fakeProfiles{}, account)

	rec := ct.DoRequestWithToken(router, http.MethodDelete, mePath+"/photo", "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"profile_photo_url":null`)
	if account.Removed != 1 {
		t.Errorf("RemovePhoto called %d times, want 1", account.Removed)
	}
}
