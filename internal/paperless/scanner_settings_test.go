package paperless

import (
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/document"
)

// TestScannerSettings pins the bounds that the behavior tests can't reach
// in reasonable time, such as an hour's pass or a 64 MiB original.
func TestScannerSettings(t *testing.T) {
	t.Parallel()
	s := NewScanner(nil, nil, nil, nil, nil)
	checks := []struct {
		name string
		ok   bool
	}{
		{"15 minutes between passes", Interval == 15*time.Minute},
		{"an hour for each pass", s.passTime == time.Hour},
		{"a stop after three failures in a row", maxFailuresInARow == 3},
		{"temporary files removed after a day", staleAfter == 24*time.Hour},
		{"originals up to document.MaxBytes", s.maxBytes == document.MaxBytes},
		{"nothing refused yet", s.refused != nil && len(s.refused) == 0},
		{"nothing failing yet", s.failing != nil && len(s.failing) == 0},
	}
	for _, check := range checks {
		if !check.ok {
			t.Errorf("the scanner lacks %s", check.name)
		}
	}
}
