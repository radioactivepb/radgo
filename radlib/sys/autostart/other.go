//go:build !unix && !windows

package autostart

import "context"

// Enable is not supported on this system.
func Enable(context.Context, App) error { return ErrUnsupported }

// Disable is not supported on this system.
func Disable(context.Context, string) error { return ErrUnsupported }

// Enabled is not supported on this system.
func Enabled(string) (bool, error) { return false, ErrUnsupported }
