//go:build !linux && !darwin && !windows

package a11y

import "context"

// Adapter serves trees to the platform's accessibility service. On this
// platform it is an empty stub: Open never returns one.
type Adapter struct{}

// Open returns a nil Adapter and ErrUnsupported on this platform; carry
// on without accessibility. When ctx is already done it returns an
// error wrapping ctx.Err() instead, as on Linux and macOS. opt is not
// used.
func Open(ctx context.Context, opt *Options) (*Adapter, error) {
	if ctx.Err() != nil {
		return nil, cancelled(ctx)
	}
	return nil, ErrUnsupported
}

// Active always reports false on this platform.
func (a *Adapter) Active() bool { return false }

// Update does nothing on this platform.
func (a *Adapter) Update(uint32, *Tree) {}

// Announce does nothing on this platform.
func (a *Adapter) Announce(uint32, string, Politeness) {}

// Remove does nothing on this platform. Do not call it from OnRequest
// or OnActive (see Options.OnRequest).
func (a *Adapter) Remove(uint32) {}

// Done returns nil, a channel that is never closed: Open never returns
// an Adapter on this platform, so there is nothing to wait for.
//
// Experimental: new in 0.6.
func (a *Adapter) Done() <-chan struct{} { return nil }

// Close does nothing on this platform. Do not call it from OnRequest
// or OnActive (see Options.OnRequest).
func (a *Adapter) Close() {}
