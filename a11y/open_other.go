//go:build !linux && !darwin

package a11y

// Adapter serves trees to the platform's accessibility service.
type Adapter struct{}

// Open returns ErrUnsupported on this platform.
func Open(Options) (*Adapter, error) { return nil, ErrUnsupported }

// Active reports whether assistive technologies are listening.
func (a *Adapter) Active() bool { return false }

// Update replaces a window's tree.
func (a *Adapter) Update(uint32, *Tree) {}

// Remove forgets a window.
func (a *Adapter) Remove(uint32) {}

// Close unregisters the application.
func (a *Adapter) Close() {}
