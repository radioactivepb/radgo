//go:build windows

package idle

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWindowsTime(t *testing.T) {
	d, err := Time(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d < 0 || d > 50*24*time.Hour {
		t.Errorf("idle time %v", d)
	}
	t.Logf("idle for %v", d)
}

func TestWindowsLocked(t *testing.T) {
	l, err := Locked(context.Background())
	if errors.Is(err, ErrUnsupported) {
		t.Skip("no lock state in this session:", err)
	}
	if err != nil {
		t.Skip("lock state unknown in this session (a service session on CI):", err)
	}
	t.Logf("locked: %v", l)
}

func TestWindowsWatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch, err := Watch(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ch:
		t.Logf("first event: %+v", ev)
	case <-ctx.Done():
		t.Fatal("no first event")
	}
	cancel()
	for range ch {
	}
}
