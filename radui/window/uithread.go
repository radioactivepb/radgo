package window

import (
	"runtime"
	"time"

	"git.radon.win/radon/radgo/internal/threadexit"
)

// uiThread runs a backend's window-system code on a goroutine locked to
// its own OS thread (the UI thread) and passes control back and forth
// with the app's goroutine, so that exactly one of the two runs at any
// time. The Windows backend uses it: Windows runs a modal loop inside
// DispatchMessage while the user drags a window's edge or title bar, and
// with the windows on their own thread the app's goroutine can still be
// handed events and draw while that loop runs (yield).
//
// The app's goroutine sends one request at a time and blocks until it is
// answered, and the UI thread touches shared state only while it holds a
// request, so the hand-offs through the channels order every access and
// no locks are needed. The app's code is never run on the UI thread and
// its loop is never entered recursively: during a modal loop the UI
// thread answers the app's outstanding wait and then serves the app's
// calls from inside the window procedure until the app waits again.
type uiThread struct {
	reqs chan uiReq
	done chan uiDone

	// pump dispatches the window system's messages on the UI thread
	// until the outstanding wait (wait) should be answered or quit is
	// set. It may call yield from inside a nested modal loop.
	pump func() error

	// UI thread only.
	waiting bool   // a wait is outstanding and not yet answered
	wait    uiWait // the outstanding wait, when waiting
	quit    bool   // set by stop's call: the UI thread ends

	// clean is set by stop's call once its f has returned: the backend
	// has torn its window-system state down on this thread. Written and
	// read on the UI thread (run's defer); the app reads it only after
	// stop has returned.
	clean bool

	// App goroutine only.
	stopped bool
}

type uiReq struct {
	f    func() // a call; nil for a wait
	wait uiWait
}

// uiWait is a wait for events: up to timeout (negative: no limit, zero:
// don't wait) from when the app asked.
type uiWait struct {
	timeout  time.Duration
	deadline time.Time // when timeout > 0
}

// expired reports whether the wait's time is up at now.
func (w uiWait) expired(now time.Time) bool {
	return w.timeout == 0 || w.timeout > 0 && !now.Before(w.deadline)
}

// left is the time the wait has left at now; negative means no limit.
func (w uiWait) left(now time.Time) time.Duration {
	if w.timeout < 0 {
		return -1
	}
	return max(w.deadline.Sub(now), 0)
}

type uiDone struct {
	err      error
	panicked bool
	panicVal any
}

// newUIThread starts the UI thread. pump is set before the first wait.
func newUIThread() *uiThread {
	t := &uiThread{reqs: make(chan uiReq), done: make(chan uiDone)}
	go t.run()
	return t
}

// run is the UI thread's top level.
//
// When stop's call has torn the backend down (clean), the thread is
// unlocked and goes back to the scheduler, so the goroutine never ends
// locked. A goroutine that exits locked makes the runtime terminate its
// OS thread, and that is the only place in radui where that happens; on
// windows/386 under the x86 emulation of Windows 11 on ARM the test
// binary of this package died with 0xc0000409 (fail-fast) and no output
// (issue #85), which this avoids. If the teardown panicked, the thread
// stays locked and ends with the goroutine, together with whatever
// window state it still holds; where a thread may not end at all (package
// threadexit, #47), it is kept idle instead.
func (t *uiThread) run() {
	runtime.LockOSThread()
	defer func() {
		if t.clean {
			runtime.UnlockOSThread()
		}
	}()
	for !t.quit {
		r := <-t.reqs
		if r.f != nil {
			t.serve(r.f)
			continue
		}
		t.waiting, t.wait = true, r.wait
		err := t.pump()
		// A yield inside pump may have answered the first wait and taken
		// another; answer whichever is outstanding now.
		if t.waiting {
			t.waiting = false
			t.done <- uiDone{err: err}
		}
	}
	if !t.clean {
		threadexit.Park()
	}
}

// serve runs one of the app's calls and answers it, passing a panic on
// to the app's goroutine so that it is not lost on the UI thread.
func (t *uiThread) serve(f func()) {
	var d uiDone
	func() {
		defer func() {
			if v := recover(); v != nil {
				d.panicked, d.panicVal = true, v
			}
		}()
		f()
	}()
	t.done <- d
}

// yield is called on the UI thread from inside a modal loop, or from an
// OLE drop target callback that needs the app's answer at once
// (dnd_windows.go). When a wait
// is outstanding it answers it, so the app's Poll returns and the app
// draws, then runs the app's calls (Framebuffer, Present and so on)
// until the app waits again or stops, and returns true; the caller then
// returns to the modal loop, which goes on dispatching messages for the
// new wait. Without an outstanding wait (the UI thread is inside one of
// the app's calls) it does nothing and returns false.
func (t *uiThread) yield() bool {
	if !t.waiting || t.quit {
		return false
	}
	t.waiting = false
	t.done <- uiDone{}
	for {
		r := <-t.reqs
		if r.f == nil {
			t.waiting, t.wait = true, r.wait
			return true
		}
		t.serve(r.f)
		if t.quit {
			return true
		}
	}
}

// call runs f on the UI thread and returns when it is done. After stop
// it does nothing.
func (t *uiThread) call(f func()) {
	if t.stopped {
		return
	}
	t.reqs <- uiReq{f: f}
	if d := <-t.done; d.panicked {
		panic(d.panicVal)
	}
}

// waitEvents has the UI thread dispatch messages for up to timeout
// (negative: until the pump has something for the app).
func (t *uiThread) waitEvents(timeout time.Duration) error {
	if t.stopped {
		return nil
	}
	w := uiWait{timeout: timeout}
	if timeout > 0 {
		w.deadline = time.Now().Add(timeout)
	}
	t.reqs <- uiReq{wait: w}
	return (<-t.done).err
}

// stop runs f on the UI thread as its last call and ends the thread.
func (t *uiThread) stop(f func()) {
	defer func() { t.stopped = true }() // the thread is gone even if f panicked
	t.call(func() {
		t.quit = true
		f()
		t.clean = true
	})
}
