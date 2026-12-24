package widget

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// clipReadHost is a host that answers clipboard requests later.
type clipReadHost struct {
	*testHost
	asked     []window.ClipboardRequest
	cancelled []int
}

func (h *clipReadHost) RequestClipboard(q window.ClipboardRequest) int {
	h.asked = append(h.asked, q)
	return len(h.asked)
}
func (h *clipReadHost) CancelClipboard(id int) { h.cancelled = append(h.cancelled, id) }

func TestRootRequestClipboard(t *testing.T) {
	h := &clipReadHost{testHost: newTestHost(100, 100)}
	r := NewRoot(h, testTheme(t, Light))
	var got []string
	var unclaimed int
	r.OnEvent = func(e window.Event) {
		if _, ok := e.(window.ClipboardEvent); ok {
			unclaimed++
		}
	}
	done := func(e window.ClipboardEvent) { got = append(got, string(e.Data)) }
	cancel1 := r.RequestClipboard(window.ClipboardRequest{}, done)
	cancel2 := r.RequestClipboard(window.ClipboardRequest{Primary: true}, done)
	if len(got) != 0 || len(h.asked) != 2 || !h.asked[1].Primary {
		t.Fatalf("asked %+v, got %q", h.asked, got)
	}
	r.Handle(window.ClipboardEvent{ID: 1, Data: []byte("one")})
	cancel1() // answered already
	cancel2()
	cancel2()
	if len(got) != 1 || got[0] != "one" || len(h.cancelled) != 1 || h.cancelled[0] != 2 {
		t.Errorf("got %q, cancelled %v", got, h.cancelled)
	}
	r.Handle(window.ClipboardEvent{ID: 7}) // the app's own request to the window
	if unclaimed != 1 {
		t.Errorf("OnEvent got %d ClipboardEvents, want 1", unclaimed)
	}
}

// Without a host that reads later, the answer comes at once.
func TestRootRequestClipboardAtOnce(t *testing.T) {
	r := NewRoot(newTestHost(100, 100), testTheme(t, Light))
	ask := func(q window.ClipboardRequest) (e window.ClipboardEvent) {
		called := false
		r.RequestClipboard(q, func(a window.ClipboardEvent) { e, called = a, true })()
		if !called {
			t.Fatalf("%+v: no answer", q)
		}
		return e
	}
	if e := ask(window.ClipboardRequest{}); !errors.Is(e.Err, window.ErrNoClipboardData) {
		t.Errorf("empty clipboard: %+v", e)
	}
	r.SetClipboard("text")
	r.SetPrimarySelection("primary")
	if e := ask(window.ClipboardRequest{Types: []string{window.MimePNG, window.MimeText}}); e.Err != nil || e.Type != window.MimeText || string(e.Data) != "text" {
		t.Errorf("text: %+v", e)
	}
	if e := ask(window.ClipboardRequest{Primary: true}); e.Err != nil || string(e.Data) != "primary" {
		t.Errorf("primary: %+v", e)
	}
}
