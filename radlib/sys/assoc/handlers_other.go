//go:build !unix && !windows

package assoc

import "context"

// Handlers is not supported on this system.
func Handlers(string) ([]Handler, error) { return nil, ErrUnsupported }

// HandlersForFile is not supported on this system.
func HandlersForFile(string) ([]Handler, error) { return nil, ErrUnsupported }

// OpenWith is not supported on this system.
func OpenWith(context.Context, Handler, ...string) error { return ErrUnsupported }

// Reveal is not supported on this system.
func Reveal(context.Context, ...string) error { return ErrUnsupported }
