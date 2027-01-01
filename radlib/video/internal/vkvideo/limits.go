//go:build linux && (amd64 || arm64)

package vkvideo

import "time"

// Nobody waits long for a helper or a card that hangs.

const (
	openTimeout = 30 * time.Second // the driver may load its firmware and compile first
	// A card that takes longer for a picture hangs.
	gpuTimeout = 10 * time.Second
	// How long the helper waits for the card before it answers that it isn't
	// done yet.
	waitTurn = 100 * time.Millisecond
)

// limits are how long the decoder waits before it gives up.
type limits struct {
	batch   time.Duration // for an answer of the helper, see run
	picture time.Duration // for the card to decode what it was sent
}

var (
	openLimits = limits{batch: openTimeout, picture: gpuTimeout}
	// A batch only records, submits and copies. New images and sessions take
	// longer than that, but not much.
	cardLimits = limits{batch: 5 * time.Second, picture: gpuTimeout}
)

// run runs the batch, which copies or makes ready n bytes. The helper is
// ended when it takes too long. 100 MB a second is slower than any of it.
func (d *Decoder) run(n int) error {
	d.b.Timeout = d.lim.batch + time.Duration(n)*10*time.Nanosecond
	return d.b.Run()
}
