//go:build windows

package window

import (
	"slices"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Sign-out, restart and shut down. Windows sends every top-level window
// WM_QUERYENDSESSION and then WM_ENDSESSION. Message-only windows get
// neither, so an app with no window needs a hidden top-level one to hear
// of it (openSession). endsession.go decides the answers.

const (
	wmQueryEndSession  = 0x0011
	wmEndSession       = 0x0016
	endSessionCritical = 0x40000000
)

var (
	user32session  = win32.NewDLL("user32.dll")
	procBlockSet   = user32session.Proc("ShutdownBlockReasonCreate")
	procBlockClear = user32session.Proc("ShutdownBlockReasonDestroy")
)

// endReason is what Windows shows next to the app's name while the app
// holds up the end of the session.
const endReason = "Saving, or waiting for an answer about unsaved work."

// sessionWindow is the hidden top-level window.
type sessionWindow struct{ b *winBackend }

func (s sessionWindow) handle(h win32.HWND, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case wmQueryEndSession, wmEndSession:
		return s.b.endSessionMessage(msg, wp, lp), true
	case win32.WM_CLOSE:
		return 0, true // only the backend destroys it
	}
	return 0, false
}

// openSession makes the hidden window, before the app's first window or at
// its first wait: an app that does neither has no message loop for a
// top-level window. Made after a window that isn't in front, it kept Windows
// from making that one topmost (SetKeepAbove; seen on Windows Server 2025).
// Without it only the app's own windows hear of the end of the session.
func (b *winBackend) openSession() {
	h, err := createWindow(sessionWindow{b}, func(tok uintptr) (win32.HWND, error) {
		return win32.CreateWindowEx(win32.WS_EX_TOOLWINDOW, className, "", win32.WS_POPUP, 0, 0, 0, 0, 0, 0, b.inst, tok)
	})
	if err == nil {
		b.sessionWin = h
	}
}

func (b *winBackend) closeSession() {
	if b.sessionWin != 0 {
		win32.DestroyWindow(b.sessionWin)
		b.sessionWin = 0
	}
}

// endSessionMessage handles the two messages for any window of b.
func (b *winBackend) endSessionMessage(msg uint32, wp, lp uintptr) uintptr {
	var r uintptr
	if msg == wmEndSession {
		b.end.end(winEndHost{b}, wp != 0)
	} else if b.end.query(winEndHost{b}, lp&endSessionCritical != 0) {
		r = 1
	}
	// close left the hidden window, which holds the reason, for the
	// message being handled.
	if b.closed && !b.end.busy {
		b.closeSession()
	}
	return r
}

// winEndHost is endSession's host, on the UI thread.
type winEndHost struct{ b *winBackend }

func (h winEndHost) closed() bool { return h.b.closed }

func (h winEndHost) showsWindow() bool {
	return slices.ContainsFunc(h.b.windows, func(ww *winWindow) bool { return ww.popup == nil && ww.w.Visible() })
}

// deliver answers the app's wait from inside the window procedure, as a
// modal loop does (uiThread.yield), and serves the app until it waits
// again.
func (h winEndHost) deliver() bool {
	b := h.b
	if !b.ui.waiting || b.ui.quit {
		return false
	}
	var wins []*Window
	for _, ww := range b.windows {
		if ww.popup == nil {
			wins = append(wins, ww.w)
		}
	}
	b.app.pushQuit(wins)
	return b.ui.yield()
}

func (h winEndHost) block() {
	if h.b.sessionWin != 0 {
		procBlockSet.Call(uintptr(h.b.sessionWin), uintptr(unsafe.Pointer(win32.UTF16Ptr(endReason))))
	}
}

func (h winEndHost) unblock() {
	if h.b.sessionWin != 0 {
		procBlockClear.Call(uintptr(h.b.sessionWin))
	}
}

// linger is a modal loop of our own, so that the app goes on getting
// events while Windows waits for the answer.
func (h winEndHost) linger(grace time.Duration) {
	b := h.b
	b.modal++
	defer func() { b.modal-- }()
	deadline := time.Now().Add(grace)
	var m win32.Msg
	for !b.ui.quit && b.ui.waiting {
		for !b.ui.quit && win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
			if m.Message != win32.WM_QUIT {
				win32.TranslateMessage(&m)
				win32.DispatchMessage(&m)
			}
		}
		left := time.Until(deadline)
		if b.ui.quit || left <= 0 {
			break
		}
		next, ok := b.ready()
		if ok {
			b.ui.yield()
			continue
		}
		if next < 0 || next > left {
			next = left
		}
		if _, err := win32.MsgWaitForMultipleObjectsEx(nil, uint32(next.Milliseconds()+1), win32.QS_ALLINPUT, win32.MWMO_INPUTAVAILABLE); err != nil {
			return
		}
	}
	if b.ui.quit {
		// The app is closed and runs what follows its loop. Returning
		// would let Windows end the process.
		time.Sleep(grace)
	}
}
