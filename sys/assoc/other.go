//go:build !unix

package assoc

import "context"

// Register is not supported on this system.
func Register(App, Types) error { return ErrUnsupported }

// Unregister is not supported on this system.
func Unregister(App) error { return ErrUnsupported }

// Default is not supported on this system.
func Default(string) (string, error) { return "", ErrUnsupported }

// IsDefault is not supported on this system.
func IsDefault(App, Types) (bool, error) { return false, ErrUnsupported }

// Open is not supported on this system.
func Open(context.Context, string) error { return ErrUnsupported }
