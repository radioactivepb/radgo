package media_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radlib-go/v2/media"
)

// Timestamps are kept in each track's time base (Track.Timescale ticks
// per second), as containers store them; convert at the edges.
func Example() {
	const timescale = 90000 // MPEG's 90 kHz clock
	ticks := media.FromDuration(1500*time.Millisecond, timescale)
	fmt.Println(ticks, media.ToDuration(ticks, timescale))
	fmt.Println(media.ToDuration(1001, 30000)) // one NTSC frame
	// Output:
	// 135000 1.5s
	// 33.366666ms
}
