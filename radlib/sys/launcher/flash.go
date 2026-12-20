package launcher

import "sync"

// flusher is a backend with work that must run after the Entry's lock
// is released: on Windows, FlashWindowEx (#571).
type flusher interface {
	flush()
}

// flasher runs a window-flash call on the goroutine that asked for it,
// never under Entry.mu and never on another thread the caller waits for.
//
// FlashWindowEx may send WM_NCACTIVATE to the window synchronously (it
// does for a stop in ReactOS; Wine posts it), so it must not run on a
// helper thread the window's own thread is blocked on, nor while the
// caller holds Entry.mu: the window procedure, run inside the call when
// the caller is the window's thread, may call a setter itself. request
// records the wanted state under a short lock; flush applies it with no
// lock held. A flush that finds another flush running (another
// goroutine, or the same one re-entered from the window procedure)
// returns at once, and the running one applies the newest request
// before it returns, so requests coalesce and the last one wins.
type flasher struct {
	fn func(on bool) // the platform call

	mu   sync.Mutex
	want bool
	seq  uint64 // requests made
	done uint64 // requests applied
	busy bool   // a flush is calling fn
}

// request records that the flash should be on or off. Each request is
// applied, even one equal to the last, so that SetUrgent(false) stops a
// flash started elsewhere on the window.
func (f *flasher) request(on bool) {
	f.mu.Lock()
	f.want = on
	f.seq++
	f.mu.Unlock()
}

// flush applies the newest request, if any is pending and no other
// flush is running.
func (f *flasher) flush() {
	f.mu.Lock()
	if f.busy {
		f.mu.Unlock()
		return
	}
	f.busy = true
	for f.done != f.seq {
		on, seq := f.want, f.seq
		f.mu.Unlock()
		f.fn(on)
		f.mu.Lock()
		f.done = seq
	}
	f.busy = false
	f.mu.Unlock()
}
