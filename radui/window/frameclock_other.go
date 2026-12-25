//go:build !windows

package window

import "time"

var refreshStart = time.Now()

// refreshTime is a time that only goes forward.
func refreshTime() time.Duration { return time.Since(refreshStart) }
