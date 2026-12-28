package decode

import (
	"context"
	"testing"
)

// UseAnyCard gives the decoders of a test the device of a card that says it
// does not decode the video, so that pictures go the way through textures on a
// computer without a video unit.
func UseAnyCard(t testing.TB) {
	mfAnyCard = true
	t.Cleanup(func() { mfAnyCard = false })
}

// Session tells how a decoder's thread and the memory it lent are. ok is
// false for a decoder that isn't the system's.
func Session(d *Decoder) (alive func() bool, loans func() int, ok bool) {
	b, ok := d.b.(*mfBackend)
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
