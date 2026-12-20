//go:build darwin

package window

import (
	"errors"
	"testing"
)

// A backend that failed to start must leave App.be a nil interface, not
// a nil *cocoaBackend inside one: Close and Post call the backend when
// "a.be != nil", and both read through the pointer (#265). This is what
// NewApp does when newCocoa fails (AppKit does not load, or there is no
// NSApplication).
func TestIssue265FailedBackendIsNil(t *testing.T) {
	failed := errors.New("no AppKit")
	a := &App{}
	a.be, a.err = cocoaOrNil(nil, failed)
	if a.be != nil {
		t.Fatalf("App.be = %#v after a failed start, want a nil interface", a.be)
	}
	if a.Err() != failed || a.Running() {
		t.Errorf("Err() = %v, Running() = %v; want the start error and false", a.Err(), a.Running())
	}
	// The usual "app := window.NewApp(); defer app.Close()" and a Post
	// from a worker: neither may panic.
	a.Post(CloseEvent{})
	a.Close()

	b := &cocoaBackend{}
	if be, err := cocoaOrNil(b, nil); be != backend(b) || err != nil {
		t.Errorf("cocoaOrNil(b, nil) = %v, %v; want b, nil", be, err)
	}
}
