//go:build linux

package window

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
)

// readStalling waits as long as data keeps coming, however long that
// takes in all, and no longer than stall for nothing.
func TestReadStalling(t *testing.T) {
	pipe := func() (r, w *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		return r, w
	}
	ctx := context.Background()

	r, w := pipe()
	go func(w *os.File) {
		for range 10 {
			time.Sleep(60 * time.Millisecond)
			w.Write([]byte("ab"))
		}
		w.Close()
	}(w)
	if d, err := readStalling(ctx, r, 100, 400*time.Millisecond); err != nil || string(d) != strings.Repeat("ab", 10) {
		t.Errorf("a slow owner: %q, %v", d, err)
	}

	r, w = pipe()
	w.Write([]byte("part"))
	if d, err := readStalling(ctx, r, 100, 30*time.Millisecond); !errors.Is(err, ErrClipboardStalled) || d != nil {
		t.Errorf("an owner that stops: %q, %v", d, err)
	}
	w.Close()

	for n, want := range map[int]error{0: nil, 10: nil, 11: ErrClipboardTooLarge} {
		r, w = pipe()
		w.Write(make([]byte, n))
		w.Close()
		if d, err := readStalling(ctx, r, 10, time.Second); !errors.Is(err, want) || err == nil && len(d) != n {
			t.Errorf("%d of at most 10 bytes: %d, %v", n, len(d), err)
		}
	}

	r, w = pipe()
	defer w.Close()
	ctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(30*time.Millisecond, cancel)
	if _, err := readStalling(ctx, r, 10, -1); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// The window goes on while another client takes its time, for longer
// than Clipboard would wait.
func TestWaylandRequestClipboard(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	c := newWlClipFake(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	next := func(what string) ClipboardEvent {
		t.Helper()
		var got []ClipboardEvent
		var evs []Event
		for end := time.Now().Add(5 * time.Second); len(got) == 0 && time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				evs = append(evs, e)
				if ce, ok := e.(ClipboardEvent); ok {
					got = append(got, ce)
				}
			}
		}
		if len(got) != 1 {
			t.Fatalf("%s: answers %+v in %+v", what, got, evs)
		}
		return got[0]
	}

	id := w.RequestClipboard(ClipboardRequest{})
	if e := next("nothing offered"); e.ID != id || !errors.Is(e.Err, ErrNoClipboardData) {
		t.Errorf("nothing offered: %+v", e)
	}

	html := bytes.Repeat([]byte("<b>x</b>"), 50000)
	hold := make(chan struct{})
	c.mu.Lock()
	c.hold = hold
	c.mu.Unlock()
	c.offer(map[string][]byte{"text/plain": []byte("plain"), MimeHTML: html}, "")
	wlPump(t, a, "offer", func() bool { return a.be.(*wlBackend).clip.offer != nil })
	start := time.Now()
	id = w.RequestClipboard(ClipboardRequest{Types: []string{MimePNG, MimeHTML, MimeText}})
	gone := w.RequestClipboard(ClipboardRequest{})
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("RequestClipboard took %v", d)
	}
	for start := time.Now(); time.Since(start) < 100*time.Millisecond; {
		for e := range a.PollTimeout(10 * time.Millisecond) {
			if _, ok := e.(ClipboardEvent); ok {
				t.Fatalf("an answer before the owner sent anything: %+v", e)
			}
		}
	}
	w.CancelClipboard(gone)
	// A new selection ends the offer, not the read.
	c.offer(map[string][]byte{"UTF8_STRING": []byte("new")}, "")
	close(hold)
	if e := next("html"); e.ID != id || e.Err != nil || e.Type != MimeHTML || !bytes.Equal(e.Data, html) {
		t.Errorf("html: ID %d, %s, %d bytes, %v", e.ID, e.Type, len(e.Data), e.Err)
	}
	// The app may hold the old offer still, whose owner has nothing to give.
	wlPump(t, a, "new offer", func() bool {
		o := a.be.(*wlBackend).clip.offer
		return o != nil && slices.Contains(o.Mimes, "UTF8_STRING")
	})
	w.RequestClipboard(ClipboardRequest{})
	if e := next("text"); e.Err != nil || e.Type != MimeText || string(e.Data) != "new" {
		t.Errorf("text: %+v", e)
	}

	// An owner that sends nothing.
	c.mu.Lock()
	c.hold = make(chan struct{})
	defer close(c.hold)
	c.mu.Unlock()
	w.RequestClipboard(ClipboardRequest{Stall: 50 * time.Millisecond})
	if e := next("stall"); !errors.Is(e.Err, ErrClipboardStalled) {
		t.Errorf("stalled: %+v", e)
	}

	// Our own needs nobody.
	a.SetClipboard("mine")
	w.RequestClipboard(ClipboardRequest{})
	if e := next("own"); e.Err != nil || string(e.Data) != "mine" {
		t.Errorf("own: %+v", e)
	}
}

// TestX11RequestClipboardE2E reads another client's selections while the
// app's loop runs:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11RequestClipboard ./window
func TestX11RequestClipboardE2E(t *testing.T) {
	needX11E2E(t)
	a, b := NewApp(), NewApp()
	defer a.Close()
	defer b.Close()
	if a.Err() != nil || b.Err() != nil {
		t.Fatal(a.Err(), b.Err())
	}
	w, err := b.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	next := func(what string) ClipboardEvent {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			for range a.PollTimeout(time.Millisecond) {
			}
			for e := range b.PollTimeout(time.Millisecond) {
				if ce, ok := e.(ClipboardEvent); ok {
					return ce
				}
			}
		}
		t.Fatalf("%s: no answer", what)
		return ClipboardEvent{}
	}
	img := bytes.Repeat([]byte("\x89PNG-ish"), 300000) // INCR
	if err := a.SetClipboardData(map[string][]byte{MimeText: []byte("tëxt"), MimePNG: img}); err != nil {
		t.Fatal(err)
	}
	a.SetPrimarySelection("primary ✓")
	for _, tc := range []struct {
		q    ClipboardRequest
		typ  string
		want []byte
	}{
		{ClipboardRequest{}, MimeText, []byte("tëxt")},
		{ClipboardRequest{Types: []string{"image/x-nobody", MimeHTML, MimePNG}}, MimePNG, img},
		{ClipboardRequest{Primary: true}, MimeText, []byte("primary ✓")},
	} {
		w.RequestClipboard(tc.q)
		if e := next(tc.typ); e.Err != nil || e.Type != tc.typ || !bytes.Equal(e.Data, tc.want) {
			t.Errorf("%+v: %s, %d bytes, %v", tc.q, e.Type, len(e.Data), e.Err)
		}
	}
	w.RequestClipboard(ClipboardRequest{Types: []string{MimeHTML}})
	if e := next("not offered"); !errors.Is(e.Err, ErrNoClipboardData) {
		t.Errorf("not offered: %+v", e)
	}
	b.SetClipboard("mine")
	w.RequestClipboard(ClipboardRequest{Types: []string{MimeHTML, MimeText}})
	if e := next("own"); e.Err != nil || string(e.Data) != "mine" {
		t.Errorf("own: %+v", e)
	}

	// An owner that never answers.
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	win, _ := ctl.NewID()
	ctl.CreateWindow(win, ctl.Screen().Root, 0, 0, 1, 1, 0, 0, nil)
	ctl.SetSelectionOwner(win, clip, 0)
	ctl.Sync()
	for range b.PollTimeout(50 * time.Millisecond) { // b sees that it lost the clipboard
	}
	w.RequestClipboard(ClipboardRequest{Stall: 200 * time.Millisecond})
	if e := next("stall"); !errors.Is(e.Err, ErrClipboardStalled) {
		t.Errorf("stalled: %+v", e)
	}
	w.CancelClipboard(w.RequestClipboard(ClipboardRequest{Stall: -1}))
	for range b.PollTimeout(50 * time.Millisecond) {
	}
	if len(b.clipReads) != 0 {
		t.Error("a cancelled read is left")
	}
}
