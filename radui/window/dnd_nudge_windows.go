//go:build windows

package window

import (
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// dragNudge gets the loop of DoDragDrop going when the mouse stands still
// (#592).
//
// The loop takes nothing but mouse and key messages from the queue until it
// has seen the first one. A user who begins a drag and then holds still gives
// it none, and the app, which goes on only when the loop dispatches dragTimer
// or a message of ours, would stand still too. So a mouse move to where the
// pointer is already is posted to the source window until the timer ticks. It
// comes from a goroutine, because the UI thread is inside DoDragDrop, and is
// kept from the app.
type dragNudge struct {
	hwnd   win32.HWND
	wp, lp uintptr
	ticked atomic.Bool // dragTimer was dispatched: the loop goes on by itself
	quit   chan struct{}
	done   chan struct{}
}

// The first move is posted after dragNudgeFirst: by then the loop runs as a
// rule, and otherwise a later one does it. The time between two of them doubles
// up to dragNudgeMost, so that they don't fill the queue when DoDragDrop hangs.
const (
	dragNudgeFirst = 10 * time.Millisecond
	dragNudgeMost  = time.Second
)

// start begins to post moves to h with keys, the MK flags of the drag's buttons
// and of Ctrl and Shift, which choose between a copy and a move. The UI thread
// calls it right before DoDragDrop.
func (n *dragNudge) start(h win32.HWND, keys uint32) {
	p, err := win32.GetCursorPos()
	if err != nil {
		return // no desktop, and so no drag
	}
	p = win32.ScreenToClient(h, p)
	n.hwnd, n.wp = h, uintptr(keys)
	n.lp = uintptr(uint32(uint16(p.X)) | uint32(uint16(p.Y))<<16)
	n.quit, n.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(n.done)
		for wait := dragNudgeFirst; ; wait = min(2*wait, dragNudgeMost) {
			select {
			case <-n.quit:
				return
			case <-time.After(wait):
			}
			if n.ticked.Load() || win32.PostMessage(n.hwnd, win32.WM_MOUSEMOVE, n.wp, n.lp) != nil {
				return
			}
		}
	}()
}

// is reports whether a message is one of these moves, or a real one that says
// the same.
func (n *dragNudge) is(msg uint32, wp, lp uintptr) bool {
	return n.quit != nil && msg == win32.WM_MOUSEMOVE && wp == n.wp && lp == n.lp
}

// stop ends the posting and takes back the moves that the loop has left in the
// queue. They come before any real one, since posted messages do.
func (n *dragNudge) stop() {
	if n.quit == nil {
		return
	}
	close(n.quit)
	<-n.done
	var m win32.Msg
	for win32.PeekMessage(&m, n.hwnd, win32.WM_MOUSEMOVE, win32.WM_MOUSEMOVE, win32.PM_NOREMOVE) && n.is(m.Message, m.WParam, m.LParam) {
		if !win32.PeekMessage(&m, n.hwnd, win32.WM_MOUSEMOVE, win32.WM_MOUSEMOVE, win32.PM_REMOVE) {
			return
		}
	}
}
