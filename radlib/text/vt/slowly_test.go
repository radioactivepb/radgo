package vt

import (
	"runtime"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Slowly is how much longer than d a test may take: the race detector
// makes touching large buffers many times slower, and GitHub's Intel Macs
// read files more than 20 times slower than other machines.
func Slowly(d time.Duration) time.Duration {
	if testutil.RaceEnabled || runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" {
		return 10 * d
	}
	return d
}
