//go:build !windows

package assoc

import "context"

// RegisterAllUsers registers for every user of a Windows computer. It is
// not supported on this system, where packages do that.
//
// Experimental: new in 1.2.
func RegisterAllUsers(context.Context, App, Types) error { return ErrUnsupported }

// UnregisterAllUsers is not supported on this system.
//
// Experimental: new in 1.2.
func UnregisterAllUsers(context.Context, App) error { return ErrUnsupported }
