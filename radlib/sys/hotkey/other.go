//go:build !unix && !windows

package hotkey

import "context"

// Manager holds registered hotkeys.
type Manager struct{}

// Binding is a hotkey as registered.
type Binding struct{ ID, Keys string }

// Register returns ErrUnavailable on this system.
func Register(context.Context, *Options, ...Hotkey) (*Manager, error) { return nil, ErrUnavailable }

func (*Manager) Bindings() []Binding                     { return nil }
func (*Manager) Events() <-chan Event                    { return nil }
func (*Manager) Configure(context.Context, string) error { return nil }
func (*Manager) HandleEvent(uintptr) bool                { return false }
func (*Manager) Close() error                            { return nil }
