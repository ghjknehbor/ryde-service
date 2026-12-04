package passenger_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const passengersPath = ct.APIPrefix + "/passengers"

// fakeProfiles is a hand-written passenger.ProfileUseCase that returns canned results.
type fakeProfiles struct {
	passenger model.Passenger
	err       error
}

func (f fakeProfiles) Get(_ context.Context, _ string) (model.Passenger, error) {
	return f.passenger, f.err
}

func newProfileRouter(uc passenger.ProfileUseCase) *gin.Engine {
	router := ct.NewRouter()
	passenger.NewProfileController(uc).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestOldCreatePassengerRouteIsGone(t *testing.T) {
	router := newProfileRouter(fakeProfiles{})

	rec := ct.DoRequest(router, http.MethodPost, passengersPath, validBody)

	ct.AssertResponse(t, rec, http.StatusNotFound, "")
}

func TestGetPassenger(t *testing.T) {
	tests := []struct {
		name       string
		useCase    fakeProfiles
		wantStatus int
	}{
		{name: "found", useCase: fakeProfiles{passenger: model.Passenger{ID: "p-1"}}, wantStatus: http.StatusOK},
		{name: "not found", useCase: fakeProfiles{err: model.ErrPassengerNotFound}, wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newProfileRouter(tt.useCase)

			rec := ct.DoRequest(router, http.MethodGet, passengersPath+"/p-1", "")

			ct.AssertResponse(t, rec, tt.wantStatus, "")
		})
	}
}
