//go:build !linux && !darwin && !windows

package power

import "context"

// Read returns an empty status: this system's battery isn't read.
func Read(context.Context) (Status, error) { return Status{Percent: -1}, nil }

// Inhibit is not supported on this system.
func Inhibit(context.Context, Inhibition, string) (func(), error) { return nil, ErrUnsupported }

func sleepEvents(context.Context) (<-chan bool, func()) { return nil, func() {} }
