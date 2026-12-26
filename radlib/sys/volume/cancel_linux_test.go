package volume

import (
	"context"
	"errors"
	"testing"
)

// A cancelled call must not read as "this system cannot do it".
func TestCancelledIsNotUnsupported(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, merr := Mount(ctx, "/dev/sdz1", nil)
	for _, err := range []error{merr, Unmount(ctx, "/dev/sdz1", nil), Eject(ctx, "/dev/sdz1", nil)} {
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnsupported) {
			t.Errorf("got %v", err)
		}
	}
}
