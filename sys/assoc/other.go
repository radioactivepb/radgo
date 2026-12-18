//go:build !unix && !windows

package assoc

import "context"

// RegisterContext is not supported on this system.
func RegisterContext(context.Context, App, Types) error { return ErrUnsupported }

// UnregisterContext is not supported on this system.
func UnregisterContext(context.Context, App) error { return ErrUnsupported }

// Default is not supported on this system.
func Default(string) (string, error) { return "", ErrUnsupported }

// IsDefault is not supported on this system.
func IsDefault(App, Types) (bool, error) { return false, ErrUnsupported }
