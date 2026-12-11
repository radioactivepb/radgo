//go:build unix

package portal

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
)

// OpenContext's errors wrap both ErrUnavailable and the cause, so
// callers can match the D-Bus or network error and the context error.
func TestOpenContextErrors(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "none"))
	_, err := OpenContext(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("no bus: %v does not wrap ErrUnavailable", err)
	}
	var op *net.OpError
	if !errors.As(err, &op) {
		t.Errorf("no bus: %v does not wrap the dial error", err)
	}
	if _, err := Open(); !errors.Is(err, ErrUnavailable) || !errors.As(err, &op) {
		t.Errorf("Open, no bus: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = OpenContext(ctx)
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v does not wrap ErrUnavailable and context.Canceled", err)
	}
}

func TestOpenContext(t *testing.T) {
	startBus(t)
	p, err := OpenContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Bus() == nil {
		t.Error("no bus")
	}
}
