//go:build !linux && !darwin && !windows

package power

import "context"

// Read returns a Status without a battery and ErrUnsupported: this
// system's power state isn't read.
func Read(context.Context) (Status, error) { return Status{Percent: -1}, ErrUnsupported }

// Inhibit is not supported on this system: it returns ErrUnsupported.
// (Elsewhere ctx bounds only the call; the inhibition lasts until
// release.)
func Inhibit(context.Context, Inhibition, string) (func(), error) { return nil, ErrUnsupported }

func sleepEvents(context.Context) (<-chan bool, func()) { return nil, func() {} }
