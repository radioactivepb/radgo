//go:build linux && (amd64 || arm64)

package vulkan

import (
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/chelper"
)

// The app's UI goroutine calls the device, so nothing waits long for a
// helper or a card that hangs.

const (
	openTimeout = 30 * time.Second // the driver may compile its own shaders first
	// A card that takes longer for a frame hangs.
	gpuTimeout = 10 * time.Second
	// How long the helper waits for a fence before it answers that it
	// isn't signalled yet.
	fenceTurn = 100 * time.Millisecond
)

// limits are how long the device waits before it gives up.
type limits struct {
	batch    time.Duration // for an answer of the helper, see within
	pipeline time.Duration // for a pipeline that Open didn't make
	slot     time.Duration // for frames in flight to finish
	frame    time.Duration // for the card to draw a frame, from its submission
}

var (
	openLimits = limits{batch: openTimeout, pipeline: openTimeout, slot: gpuTimeout, frame: gpuTimeout}
	// A real driver only records and submits in a batch and doesn't draw
	// then, so one that takes a second hangs. The frame limit is another
	// matter: a card that is busy with a game may take a while.
	cardLimits = limits{batch: time.Second, pipeline: 5 * time.Second, slot: 2 * time.Second, frame: gpuTimeout}
	// A software driver draws while it is submitting, which takes long for
	// a large frame on a busy machine, so here the limits stay long.
	softwareLimits = limits{batch: 10 * time.Second, pipeline: openTimeout, slot: gpuTimeout, frame: gpuTimeout}
)

// within is how long a batch may take that fills or makes ready n bytes.
// That takes time of its own on top: a large upload, memory that the card
// has not used yet. 100 MB a second is slower than any of it.
func (d *Device) within(n int) time.Duration {
	return d.lim.batch + time.Duration(n)*10*time.Nanosecond
}

// run runs a batch that fills or makes ready n bytes. The helper is ended
// when it takes too long.
func (d *Device) run(b *chelper.Batch, n int) error {
	b.Timeout = d.within(n)
	return b.Run()
}
