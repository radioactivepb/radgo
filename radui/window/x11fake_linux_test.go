//go:build linux

package window

import (
	"encoding/binary"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/x11"
	"git.radon.win/radon/radui-go/v2/internal/x11/x11test"
)

// These tests run the X11 backend against the fake server in
// internal/x11/x11test, for paths Xvfb cannot be made to take (issue
// #58). They need no X server and run in every `go test`.

// x11Fake starts a fake X server with o and an App on it.
func x11Fake(t *testing.T, o x11test.Options) (*x11test.Server, *App, *x11Backend) {
	t.Helper()
	s := x11test.New(t, o)
	t.Setenv("DISPLAY", s.Display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
	t.Setenv("RADUI_BACKEND", "x11")
	t.Setenv("RADUI_X11_NOSHM", "")
	var a *App
	x11Watchdog(t, s, func() { a = NewApp() })
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	// Cleanups run last first: the app closes before the server stops.
	t.Cleanup(func() { x11Watchdog(t, s, a.Close) })
	return s, a, a.be.(*x11Backend)
}

// x11Watchdog runs f and fails the test if it takes more than five
// seconds; then it stops the server, so a client stuck waiting on it
// gets an error and f returns.
func x11Watchdog(t *testing.T, s *x11test.Server, f func()) {
	t.Helper()
	done := make(chan struct{})
	hung := make(chan bool, 1)
	go func() {
		select {
		case <-done:
			hung <- false
		case <-time.After(5 * time.Second):
			s.Close()
			hung <- true
		}
	}()
	func() {
		defer close(done) // also when f ends the test with t.Fatal
		f()
	}()
	if <-hung {
		t.Fatal("hung waiting on the X server")
	}
}

// x11FakeWindow opens a 64x48 window.
func x11FakeWindow(t *testing.T, a *App) (*Window, *x11Window) {
	t.Helper()
	w, err := a.NewWindow(Options{Title: "fake", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	return w, w.be.(*x11Window)
}

// x11FakeFrame draws a frame in c and presents it, then polls until the
// frame is paced out.
func x11FakeFrame(t *testing.T, s *x11test.Server, a *App, w *Window, c gfx.Color) {
	t.Helper()
	x11Watchdog(t, s, func() {
		w.Framebuffer().Clear(c)
		if err := w.Present(); err != nil {
			t.Error(err)
			return
		}
		for end := time.Now().Add(3 * time.Second); w.FramePending() && time.Now().Before(end); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
	})
	if w.FramePending() {
		t.Fatal("frame never completed")
	}
}

func shmPuts(s *x11test.Server) []x11test.Request {
	var out []x11test.Request
	for _, r := range s.Requests() {
		if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmPutImage {
			out = append(out, r)
		}
	}
	return out
}

// A ShmPutImage the server refuses sends an error and no completion
// event (#47 review S2). The buffer's idle fence must still free the
// buffer, so the frame is paced out and the next Framebuffer and
// Present neither hang nor stop using MIT-SHM.
func TestX11FakeShmPutImageFails(t *testing.T) {
	var mu sync.Mutex
	failed := false
	s, a, xb := x11Fake(t, x11test.Options{Shm: true, Handle: func(r *x11test.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmPutImage && !failed {
			failed = true
			r.C.Error(r.Seq, x11test.BadDrawable, x11test.ShmMajor, x11test.ShmPutImage, 0)
			return true
		}
		return false
	}})
	if xb.shm == nil {
		t.Fatal("MIT-SHM not in use")
	}
	w, ww := x11FakeWindow(t, a)

	x11FakeFrame(t, s, a, w, gfx.RGB(255, 0, 0))
	if e := xb.c.LastAsync; xb.c.AsyncErrors != 1 || e == nil || e.Code != x11test.BadDrawable || e.Major != x11test.ShmMajor {
		t.Fatalf("async errors %d, last %v; want the ShmPutImage's BadDrawable", xb.c.AsyncErrors, e)
	}
	if ww.buf.busy {
		t.Fatal("buffer still busy after the failed put's fence")
	}

	// The next frame goes out by MIT-SHM again and completes.
	x11FakeFrame(t, s, a, w, gfx.RGB(0, 0, 255))
	if xb.shm == nil || !ww.buf.shared {
		t.Fatal("MIT-SHM dropped after one failed put")
	}
	puts := shmPuts(s)
	if len(puts) != 2 {
		t.Fatalf("%d ShmPutImage requests, want 2", len(puts))
	}
	if ww.buf.busy || xb.c.AsyncErrors != 1 {
		t.Fatalf("after the second frame: busy %v, async errors %d", ww.buf.busy, xb.c.AsyncErrors)
	}
}

// When the server cannot map the shared memory (AttachFd fails), the
// backend drops MIT-SHM and sends the frame with core PutImage.
func TestX11FakeAttachFdFails(t *testing.T) {
	s, a, xb := x11Fake(t, x11test.Options{Shm: true, Handle: func(r *x11test.Request) bool {
		if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmAttachFd {
			r.C.Error(r.Seq, x11test.BadAccess, x11test.ShmMajor, x11test.ShmAttachFd, 0)
			return true
		}
		return false
	}})
	if xb.shm == nil {
		t.Fatal("MIT-SHM not found")
	}
	w, ww := x11FakeWindow(t, a)
	x11FakeFrame(t, s, a, w, gfx.RGB(255, 0, 0))
	if xb.shm != nil || ww.buf.shared {
		t.Fatal("MIT-SHM still in use after AttachFd failed")
	}
	if n := len(shmPuts(s)); n != 0 {
		t.Fatalf("%d ShmPutImage requests", n)
	}
	rows := 0
	for _, r := range s.Requests() {
		if r.Major != x11test.OpPutImage {
			continue
		}
		pw, ph := int(binary.LittleEndian.Uint16(r.Data[12:])), int(binary.LittleEndian.Uint16(r.Data[14:]))
		if r.Minor != 2 || len(r.Data) < 24+pw*ph*4 {
			t.Fatalf("PutImage format %d, %d bytes for %dx%d", r.Minor, len(r.Data), pw, ph)
		}
		for i := 0; i < pw*ph; i++ {
			if p := r.Data[24+4*i:][:3]; p[0] != 0 || p[1] != 0 || p[2] != 255 { // BGRX
				t.Fatalf("pixel %d is %v, want red", i, p)
			}
		}
		rows += ph
	}
	if rows != 48 {
		t.Fatalf("PutImage sent %d rows, want 48", rows)
	}
}

// A completion event from an older ShmPutImage that is dispatched after
// the next put must not mark the buffer idle for that put (#58 N1): only
// the event carrying the latest put's sequence number may. The fake
// answers the first put's fence but holds its completion event back and
// sends it once the second put arrives, as when the client reads the
// fence reply while the event is still queued; it then holds the second
// put's completion and fence until the test lets them go.
//
// The late event goes out after a reply with a higher sequence number,
// which a real server could not do. The test still matches the real
// ordering only because Conn.EventSeq widens an event's sequence number
// against the last request queued, not the last reply read. If that
// widening changes, this test may turn into a no-op or fail for the
// wrong reason.
func TestX11FakeStaleShmCompletion(t *testing.T) {
	var (
		mu      sync.Mutex
		puts    []*x11test.Request
		held    []*x11test.Request
		holding bool
	)
	s, a, xb := x11Fake(t, x11test.Options{Shm: true, Handle: func(r *x11test.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmPutImage {
			puts = append(puts, r)
			switch len(puts) {
			case 1:
				return true // completion sent late, below
			case 2:
				r.C.ShmCompletion(puts[0])
				holding = true
			}
		}
		if holding {
			held = append(held, r)
			return true
		}
		return false
	}})
	release := func() {
		mu.Lock()
		defer mu.Unlock()
		holding = false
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

	// The first put frees the buffer through its fence alone.
	x11FakeFrame(t, s, a, w, gfx.RGB(255, 0, 0))
	if ww.buf.busy {
		t.Fatal("buffer busy after the first frame's fence")
	}
	first := ww.buf.putSeq

	w.Framebuffer().Clear(gfx.RGB(0, 255, 0))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	if !ww.buf.busy || ww.buf.putSeq == first {
		t.Fatalf("second put: busy %v, sequence %d after %d", ww.buf.busy, ww.buf.putSeq, first)
	}
	// Read and dispatch until the first put's late event has been handled.
	seen := false
	x11Watchdog(t, s, func() {
		for !seen {
			if err := xb.c.Wait(20 * time.Millisecond); err != nil {
				t.Error(err)
				return
			}
			evs := xb.c.Events()
			for _, ev := range evs {
				if x11.Code(ev) == xb.shm.CompletionCode() && xb.c.EventSeq(ev) == first {
					seen = true
				}
			}
			xb.dispatch(evs)
		}
	})
	if !seen {
		t.Fatal("the late completion event never came")
	}
	if !ww.buf.busy {
		t.Fatal("the first put's late completion event marked the buffer idle while the second put may still be read")
	}

	release()
	x11Watchdog(t, s, func() {
		for end := time.Now().Add(3 * time.Second); (w.FramePending() || ww.buf.busy) && time.Now().Before(end); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
	})
	if w.FramePending() || ww.buf.busy {
		t.Fatalf("after the second put completed: pending %v, busy %v", w.FramePending(), ww.buf.busy)
	}
}

// x11FakeDamage draws a frame in c and presents only r, then polls until
// the frame is paced out.
func x11FakeDamage(t *testing.T, s *x11test.Server, a *App, w *Window, c gfx.Color, r gfx.Rect) {
	t.Helper()
	x11Watchdog(t, s, func() {
		w.Framebuffer().Clear(c)
		if err := w.PresentDamage(r); err != nil {
			t.Error(err)
			return
		}
		for end := time.Now().Add(3 * time.Second); w.FramePending() && time.Now().Before(end); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
	})
	if w.FramePending() {
		t.Fatal("frame never completed")
	}
}

// putSize returns the source width and height of a ShmPutImage request.
func putSize(r x11test.Request) (int, int) {
	return int(binary.LittleEndian.Uint16(r.Data[20:])), int(binary.LittleEndian.Uint16(r.Data[22:]))
}

// A failed ShmPutImage's pixels never reach the window, so the next
// present must send the whole buffer, not only its own damage (#73).
func TestX11FakeShmPutImageFailsResendsAll(t *testing.T) {
	var mu sync.Mutex
	failed := false
	s, a, _ := x11Fake(t, x11test.Options{Shm: true, Handle: func(r *x11test.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmPutImage && !failed {
			failed = true
			r.C.Error(r.Seq, x11test.BadDrawable, x11test.ShmMajor, x11test.ShmPutImage, 0)
			return true
		}
		return false
	}})
	w, ww := x11FakeWindow(t, a)
	small := gfx.Rect{X: 8, Y: 8, W: 4, H: 4}

	x11FakeFrame(t, s, a, w, gfx.RGB(255, 0, 0)) // the put fails
	if ww.buf.busy {
		t.Fatal("buffer still busy after the failed put's fence")
	}
	x11FakeDamage(t, s, a, w, gfx.RGB(0, 0, 255), small)
	puts := shmPuts(s)
	if len(puts) != 2 {
		t.Fatalf("%d ShmPutImage requests, want 2", len(puts))
	}
	if pw, ph := putSize(puts[1]); pw != 64 || ph != 48 {
		t.Fatalf("put after the failed one sent %dx%d, want the whole 64x48 window", pw, ph)
	}

	// That put completed, so the next one sends its damage only.
	x11FakeDamage(t, s, a, w, gfx.RGB(0, 255, 0), small)
	puts = shmPuts(s)
	if len(puts) != 3 {
		t.Fatalf("%d ShmPutImage requests, want 3", len(puts))
	}
	if pw, ph := putSize(puts[2]); pw != 4 || ph != 4 {
		t.Fatalf("damage put sent %dx%d, want 4x4", pw, ph)
	}
}

// A put whose completion event has been read but not yet dispatched when
// its idle fence is checked succeeded: it must not be taken for a failed
// put and force a full present (#73, the #58 N1 ordering).
func TestX11FakeShmCompletionQueuedNotFull(t *testing.T) {
	s, a, xb := x11Fake(t, x11test.Options{Shm: true})
	w, ww := x11FakeWindow(t, a)
	small := gfx.Rect{X: 8, Y: 8, W: 4, H: 4}
	x11FakeFrame(t, s, a, w, gfx.RGB(255, 0, 0))

	x11Watchdog(t, s, func() {
		w.Framebuffer().Clear(gfx.RGB(0, 0, 255))
		if err := w.PresentDamage(small); err != nil {
			t.Error(err)
			return
		}
		// A round trip reads the put's completion event and its fence's
		// reply, which come before the Sync reply, and dispatches nothing.
		if err := xb.c.Sync(); err != nil {
			t.Error(err)
		}
	})
	if !ww.buf.busy || !xb.c.Pending() {
		t.Fatalf("after Sync: busy %v, events queued %v; want the completion queued", ww.buf.busy, xb.c.Pending())
	}
	xb.pace() // the idle fence is done; the event is still queued
	if ww.buf.busy || ww.full {
		t.Fatalf("after pace: busy %v, full %v; want idle and no full present", ww.buf.busy, ww.full)
	}

	x11FakeDamage(t, s, a, w, gfx.RGB(0, 255, 0), small)
	puts := shmPuts(s)
	if len(puts) != 3 {
		t.Fatalf("%d ShmPutImage requests, want 3", len(puts))
	}
	if pw, ph := putSize(puts[2]); pw != 4 || ph != 4 {
		t.Fatalf("damage put sent %dx%d, want 4x4", pw, ph)
	}
}

// A failed AttachFd switches MIT-SHM off for new buffers only: a window
// that already has a shared buffer keeps using ShmPutImage, and its
// completions must still be recognised, or each put is taken for a failed
// one and every later present sends the whole window (#73, review 6378 S1).
func TestX11FakeShmOffKeepsDamage(t *testing.T) {
	var mu sync.Mutex
	attaches := 0
	s, a, xb := x11Fake(t, x11test.Options{Shm: true, Handle: func(r *x11test.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		if r.Major == x11test.ShmMajor && r.Minor == x11test.ShmAttachFd {
			attaches++
			if attaches == 2 {
				r.C.Error(r.Seq, x11test.BadAccess, x11test.ShmMajor, x11test.ShmAttachFd, 0)
				return true
			}
		}
		return false
	}})
	w, ww := x11FakeWindow(t, a)
	small := gfx.Rect{X: 8, Y: 8, W: 4, H: 4}
	x11FakeFrame(t, s, a, w, gfx.RGB(255, 0, 0))
	w2, ww2 := x11FakeWindow(t, a)
	x11FakeFrame(t, s, a, w2, gfx.RGB(255, 0, 0)) // its AttachFd fails
	if xb.shm != nil || ww2.buf.shared || !ww.buf.shared {
		t.Fatalf("setup: shm on %v, second shared %v, first shared %v; want false, false, true",
			xb.shm != nil, ww2.buf.shared, ww.buf.shared)
	}

	x11FakeDamage(t, s, a, w, gfx.RGB(0, 0, 255), small)
	if ww.full {
		t.Fatal("first window wants a full present after a completed damage put")
	}
	x11FakeDamage(t, s, a, w, gfx.RGB(0, 255, 0), small)
	puts := shmPuts(s)
	if len(puts) != 3 {
		t.Fatalf("%d ShmPutImage requests, want 3", len(puts))
	}
	want := [][2]int{{64, 48}, {4, 4}, {4, 4}}
	for i, p := range puts {
		if pw, ph := putSize(p); pw != want[i][0] || ph != want[i][1] {
			t.Fatalf("put %d sent %dx%d, want %dx%d", i, pw, ph, want[i][0], want[i][1])
		}
	}
}

// With a popup open, a ConfigureNotify on its top-level costs one
// TranslateCoordinates round trip, not two: topMoved's reply also serves
// findMonitor (#47 N3).
//
// The position is answered only once the setup is done (#60 comment 6428
// N1), so the check of rootX and rootY fails when topMoved does not store
// what it read.
func TestX11FakeConfigureOneTranslate(t *testing.T) {
	var live atomic.Bool
	s, a, xb := x11Fake(t, x11test.Options{Handle: func(r *x11test.Request) bool {
		if r.Major != 40 || !live.Load() {
			return false
		}
		// TranslateCoordinates: the window is at 100,200 on the root.
		body := make([]byte, 24)
		binary.LittleEndian.PutUint16(body[4:], 100)
		binary.LittleEndian.PutUint16(body[6:], 200)
		r.C.Reply(r.Seq, 1, body)
		return true
	}})
	w, ww := x11FakeWindow(t, a)
	if _, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 10}, Width: 30, Height: 30}); err != nil {
		t.Fatal(err)
	}
	translates := func() int {
		n := 0
		for _, r := range s.Requests() {
			if r.Major == 40 {
				n++
			}
		}
		return n
	}
	before := translates()
	if ww.rootX == 100 && ww.rootY == 200 {
		t.Fatal("rootX, rootY already 100, 200 before the ConfigureNotify")
	}
	ev := make([]byte, 32)
	ev[0] = 22 // ConfigureNotify
	binary.LittleEndian.PutUint32(ev[4:], uint32(ww.id))
	binary.LittleEndian.PutUint32(ev[8:], uint32(ww.id))
	binary.LittleEndian.PutUint16(ev[20:], 64)
	binary.LittleEndian.PutUint16(ev[22:], 48)
	live.Store(true)
	x11Watchdog(t, s, func() { xb.dispatch([][]byte{ev}) })
	if got := translates() - before; got != 1 {
		t.Fatalf("%d TranslateCoordinates for one ConfigureNotify, want 1", got)
	}
	if ww.rootX != 100 || ww.rootY != 200 {
		t.Fatalf("rootX, rootY = %d, %d, want 100, 200 from the one reply", ww.rootX, ww.rootY)
	}
	if ww.rootFresh || ww.geomDirty {
		t.Fatalf("rootFresh %v geomDirty %v after the batch", ww.rootFresh, ww.geomDirty)
	}
}
