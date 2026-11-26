package fuel

import (
	"math"
	"testing"
)

// TestScale guards the written-out scale constant, which Go cannot derive
// from VolumeScale at compile time.
func TestScale(t *testing.T) {
	t.Parallel()
	if want := math.Pow10(VolumeScale); scale != want {
		t.Fatalf("scale = %v, want 10^VolumeScale = %v", float64(scale), want)
	}
}
