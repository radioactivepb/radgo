package decode

import (
	"context"
	"testing"
)

// UseWARP gives the decoders of a test Microsoft's program that stands for a
// card, so that pictures go the way through textures where there is none.
func UseWARP(t testing.TB) {
	driver, any := mfDriver, mfAnyCard
	mfDriver, mfAnyCard = 5, true // D3D_DRIVER_TYPE_WARP
	t.Cleanup(func() { mfDriver, mfAnyCard = driver, any })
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
