//go:build !unix && !windows

package assoc

import "context"

// Register is not supported on this system.
func Register(context.Context, App, Types) error { return ErrUnsupported }

// Unregister is not supported on this system.
func Unregister(context.Context, App) error { return ErrUnsupported }

// Default is not supported on this system.
func Default(string) (string, error) { return "", ErrUnsupported }

// IsDefault is not supported on this system.
func IsDefault(App, Types) (bool, error) { return false, ErrUnsupported }
