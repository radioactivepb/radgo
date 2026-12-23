// Package seekat says where the Seek of a container reader has to begin.
package seekat

import "time"

// limit keeps times small enough for sums, and for a product of the seconds
// with any timescale of 32 bits. It is more than a year.
const limit = 1 << 55

// Before returns the time preroll nanoseconds before t. It can be less than
// 0, since a file that was cut can have packets from before its start.
func Before(t time.Duration, preroll int64) time.Duration {
	return max(t, -limit) - time.Duration(min(max(preroll, 0), limit))
}
