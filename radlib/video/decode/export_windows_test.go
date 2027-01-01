package decode

import (
	"context"
	"testing"

	"git.radon.win/radon/radgo/internal/vidframe"
)

// UseAnyCard gives the decoders of a test the device of a card that says it
// does not decode the video, so that pictures go the way through textures on a
// computer without a video unit.
func UseAnyCard(t testing.TB) {
	vidframe.AnyCard = true
	t.Cleanup(func() { vidframe.AnyCard = false })
}

// KeepLoaded has frames go on to stay on the card after others were loaded.
func KeepLoaded(t testing.TB) {
	was := mfPlainFrames
	mfPlainFrames = 0
	t.Cleanup(func() { mfPlainFrames = was })
}

// Session tells how a decoder's thread and the memory it lent are. ok is
// false for a decoder that isn't the system's.
func Session(d *Decoder) (alive func() bool, loans func() int, ok bool) {
	under := d.b
	if f, ok := under.(*fields); ok {
		under = f.backend
	}
	b, ok := under.(*mfBackend)
	if !ok {
		return nil, nil, false
	}
	s := b.s
	alive = func() bool { return s.thread.Run(context.Background(), func() error { return nil }) == nil }
	loans = func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.loans
	}
	return alive, loans, true
}
