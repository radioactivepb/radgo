//go:build linux

package power

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// A system bus without logind: the documented ErrUnsupported, with the
// bus's own error still in it.
func TestInhibitWithoutLogind(t *testing.T) {
	startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, what := range []Inhibition{InhibitIdle, InhibitSleep} {
		release, err := Inhibit(ctx, what, "Backing up")
		var ce *dbus.CallError
		if !errors.Is(err, ErrUnsupported) || !errors.As(err, &ce) || release != nil {
			t.Errorf("Inhibit(%d): %v, want ErrUnsupported", what, err)
		}
	}
}
