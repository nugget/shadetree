package wheel

import (
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// InitialSet names the first set on a new vehicle. Positions lists the
// preferred position of each new rim in order. Omit it when the layout is
// unknown. Neither case records a tire mounting or installation.
type InitialSet struct {
	Name        string       `json:"name"`
	Description *string      `json:"description,omitempty"`
	AcquiredOn  *pgtype.Date `json:"acquired_on,omitempty"`
	Positions   []string     `json:"positions,omitempty"`
}

// Set returns the group details before assignment to the new vehicle.
func (s InitialSet) Set() Set {
	return Set{Name: s.Name, Description: s.Description, AcquiredOn: s.AcquiredOn}
}

// Validate checks the group details and accepts any number of distinct
// position names using the same spelling as [Change].
func (s InitialSet) Validate() error {
	if err := s.Set().Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(s.Positions))
	for _, position := range s.Positions {
		if !validPosition(position) || seen[position] {
			return validation.Error("supply distinct lowercase position names starting with a letter")
		}
		seen[position] = true
	}
	return nil
}
