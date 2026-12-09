package profile

import (
	"ryde-service/internal/dto"
	"ryde-service/internal/service"
)

// ChangesInput maps the shared fields of a PATCH <me> body to the service input. The driver
// controller adds the licence number.
func ChangesInput(req dto.UpdateProfileRequest) service.ProfileChangesInput {
	return service.ProfileChangesInput{
		FullName: req.FullName,
		Email:    req.Email,
		Phone:    req.Phone,
		Password: req.Password,
	}
}
