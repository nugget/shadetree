//go:build unix

package files_test

import (
	"path/filepath"
	"syscall"
	"testing"
)

// TestModesIgnoreTheUmask checks that what the store creates gets its modes
// under a umask that would shut its group out, since a backup service reads
// the store through that group. The umask belongs to the whole process, so
// this test does not run in parallel; the package's parallel tests wait
// until it returns.
func TestModesIgnoreTheUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })
	s, dir := openStore(t)
	d := commit(t, s, pdf)
	for path, want := range map[string]uint32{
		"sha256":                            0o750,
		"tmp":                               0o750,
		filepath.Join("sha256", d.String()): 0o640,
	} {
		if got := mode(t, filepath.Join(dir, path)); uint32(got) != want {
			t.Errorf("%s has mode %v under umask 077, want %#o", path, got, want)
		}
	}
}
