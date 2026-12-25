package window

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11/x11test"
	"git.radon.win/radon/radgo/radui/gfx"
)

// x11Kept is how many replies the connection holds that nobody took.
func x11Kept(b *x11Backend) int {
	return reflect.ValueOf(b.c).Elem().FieldByName("replies").Len()
}

// Lost areas that a completion event lets go out are a new put: the buffer
// is busy again until the server has read that one too, and its fence is
// not left behind.
func TestX11FakeExposeAfterPut(t *testing.T) {
	var (
		mu   sync.Mutex
		puts int
		held []*x11test.Request
	)
	s, a, xb := x11Fake(t, x11test.Options{Shm: true, Handle: func(r *x11test.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmPutImage {
			puts++
		}
		if puts != 2 {
			return false
		}
		held = append(held, r)
		return true
	}})
	release := func() {
		mu.Lock()
		defer mu.Unlock()
		puts = 3
		for _, r := range held {
			if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmPutImage {
				r.C.ShmCompletion(r)
			} else {
				r.C.Answer(r)
			}
		}
		held = nil
	}
	defer release() // so Close can sync if the test fails early
	w, ww := x11FakeWindow(t, a)

	w.Framebuffer().Clear(gfx.RGB(255, 0, 0))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	first := ww.buf.putSeq
	ww.exposed = []x11Rect{{0, 0, 8, 8}}
	x11Watchdog(t, s, func() {
		// Reads the completion event and the fence's reply, and handles
		// neither.
		for x11Kept(xb) == 0 || !xb.c.Pending() {
			if err := xb.c.Wait(20 * time.Millisecond); err != nil {
				t.Error(err)
				return
			}
		}
		if ww.checkIdle() || !ww.buf.busy {
			t.Error("the buffer is idle while the server may still read the areas put back")
		}
	})
	if ww.buf.putSeq == first {
		t.Fatal("the lost area was not put back")
	}
	if ww.full {
		t.Error("the put of the lost area counts as failed")
	}

	release()
	x11Watchdog(t, s, func() {
		for end := time.Now().Add(3 * time.Second); (w.FramePending() || ww.buf.busy) && time.Now().Before(end); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
		xb.c.Sync()
	})
	if n := x11Kept(xb); n != 0 {
		t.Errorf("%d replies kept that nobody will take", n)
	}
}

// A frame presented before the last one was paced leaves no fence behind.
func TestX11FakePresentEarly(t *testing.T) {
	s, a, xb := x11Fake(t, x11test.Options{})
	w, _ := x11FakeWindow(t, a)
	x11Watchdog(t, s, func() {
		for range 5 {
			w.Framebuffer().Clear(gfx.RGB(255, 0, 0))
			if err := w.Present(); err != nil {
				t.Error(err)
				return
			}
		}
		for end := time.Now().Add(3 * time.Second); w.FramePending() && time.Now().Before(end); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
		xb.c.Sync()
	})
	if n := x11Kept(xb); n != 0 {
		t.Errorf("%d replies kept that nobody will take", n)
	}
}
