package a11y

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenCancelled checks that a context that is already done makes
// Open fail at once, on every platform, with the context's error and
// not ErrUnsupported. No bus is needed: Open must not touch one.
func TestOpenCancelled(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "none"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, opt := range []*Options{nil, {AppName: "x", Native: func(uint32) uintptr { return 1 }}} {
		a, err := Open(ctx, opt)
		if a != nil {
			a.Close()
			t.Fatal("got an adapter from a cancelled context")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want one wrapping context.Canceled", err)
		}
		if errors.Is(err, ErrUnsupported) {
			t.Errorf("err = %v wraps ErrUnsupported", err)
		}
	}
}

func TestResolveDefaults(t *testing.T) {
	o := resolve(nil)
	if o.AppName != filepath.Base(os.Args[0]) || o.Toolkit != "radui" {
		t.Errorf("resolve(nil) = %+v", o)
	}
	in := &Options{AppName: "Notes", Toolkit: "kit", Version: "9"}
	o = resolve(in)
	if o.AppName != "Notes" || o.Toolkit != "kit" || o.Version != "9" {
		t.Errorf("resolve kept %+v", o)
	}
	o.AppName = "changed"
	if in.AppName != "Notes" {
		t.Error("resolve did not copy")
	}
}
