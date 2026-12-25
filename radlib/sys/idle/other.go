//go:build !unix && !windows

package idle

import (
	"context"
	"time"
)

// Time is not supported on this system.
func Time(context.Context) (time.Duration, error) { return 0, ErrUnsupported }

// Locked is not supported on this system.
func Locked(context.Context) (bool, error) { return false, ErrUnsupported }

func lockEvents(context.Context) (<-chan bool, func()) { return nil, func() {} }

func newSource(time.Duration) source { return plainSource{} }
