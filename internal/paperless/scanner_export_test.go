package paperless

import "time"

// Test hooks for the scanner's tests in the external paperless_test
// package.

// SetMaxBytes lowers the largest original that s takes in, so a test's
// oversized original stays small. Call it before s scans.
func SetMaxBytes(s *Scanner, n int64) { s.maxBytes = n }

// SetPassTime lowers the time that each of s's passes has, so a test can
// run a pass out of time without waiting an hour. Call it before s scans.
func SetPassTime(s *Scanner, d time.Duration) { s.passTime = d }
