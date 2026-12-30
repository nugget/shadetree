package vehicle

import (
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/wheel"
)

// NewVehicle adds an initial wheel set to a profile at creation only.
// An omitted set creates Road wheels with an unknown layout.
type NewVehicle struct {
	Vehicle
	InitialWheelSet *wheel.InitialSet `json:"initial_wheel_set,omitempty"`
}

// Validate checks the profile and initial set. Readings and attachments
// can only be linked after the vehicle exists.
func (v NewVehicle) Validate() error {
	if err := v.Vehicle.Validate(); err != nil {
		return err
	}
	if v.OdometerInID != nil || v.OdometerOutID != nil {
		return validation.Error("create the vehicle before linking odometer checkpoints")
	}
	if v.ThumbnailAttachmentID != nil {
		return validation.Error("create the vehicle before selecting a thumbnail attachment")
	}
	if v.InitialWheelSet != nil {
		return v.InitialWheelSet.Validate()
	}
	return nil
}
