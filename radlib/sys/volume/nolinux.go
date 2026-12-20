//go:build !linux

package volume

import (
	"context"
	"time"
)

func mount(ctx context.Context, device string, opt Options) (string, error) {
	return "", ErrUnsupported
}

func unmount(ctx context.Context, device string, opt Options) error { return ErrUnsupported }

func eject(ctx context.Context, device string, opt Options) error { return ErrUnsupported }

func changes(ctx context.Context, interval time.Duration) (<-chan struct{}, func()) {
	return tick(ctx, interval)
}
