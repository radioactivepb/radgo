//go:build linux

package window

import (
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Who draws a window's frame on Wayland (#278).
//
// With xdg-decoration the compositor is asked for its title bar or for none,
// and says what it does with a configure; without it, as under GNOME, the
// frame is always ours or the app's. A window without decorations asks for
// client-side ones and draws none.

// wlFrame is what a window's frame waits for and shows.
type wlFrame struct {
	mode uint32 // asked for last, with xdg-decoration
	// bare means that no frame is drawn. It follows Window.undecorated,
	// once the compositor has answered: a frame of ours would show for a
	// moment otherwise where the compositor's is to come back.
	bare bool
	// asked counts the changed modes whose answers are still to come, and
	// answered means that one came, and its xdg_surface.configure comes
	// next.
	asked    int
	answered bool
	// other means that the title bar came or went while the window was
	// maximized, fullscreen or tiled: the size that the compositor gives it
	// afterwards is that of the old frame around the content.
	other bool
	// settle holds the size of a floating window's content after SetMode
	// (holdSize). turn is a new number whenever that starts anew.
	settle frameSettle
	turn   uint32
	late   time.Time // until then a size may still be late
}

// lateSize is how long after the last answer a size may still come that the
// compositor worked out before: sway gives windows 200 ms to draw their new
// sizes, and works out the next ones only then.
const lateSize = 300 * time.Millisecond

type frameSettle uint8

const (
	frameSettled frameSettle = iota
	frameAnswers             // waits until the compositor has nothing more to say
	frameDraws               // waits for a frame to answer a configure with
)

// ownFrame reports whether this package draws the resize border, and the
// title bar if the app doesn't.
func (ww *wlWindow) ownFrame() bool { return ww.csd && !ww.frame.bare }

// decoMode is the mode to ask xdg-decoration for.
func (ww *wlWindow) decoMode() uint32 {
	if ww.w.undecorated || ww.w.customOption && !ww.w.preferSystem {
		return wayland.DecorationClientSide
	}
	return wayland.DecorationServerSide
}

// startFrame is for a toplevel that is new, before its first configure.
func (ww *wlWindow) startFrame() {
	ww.frame = wlFrame{bare: ww.w.undecorated, turn: ww.frame.turn + 1}
	if ww.b.decoMgr == nil {
		ww.w.setSystemTitleBar(false)
	}
}

// decoConfigured takes the compositor's answer.
func (ww *wlWindow) decoConfigured(mode uint32) {
	f := &ww.frame
	f.answered = f.asked > 0
	if f.asked > 1 && mode != f.mode {
		f.asked-- // for a mode that has been changed again since
		return
	}
	ww.csd = mode != wayland.DecorationServerSide
	f.bare, f.asked = ww.w.undecorated, 0
	was := ww.w.customTitle
	ww.w.setSystemTitleBar(!ww.csd)
	if ww.w.customTitle != was {
		ww.titleAreasChanged() // the areas started or stopped applying
	}
	ww.b.sendTextInput(ww) // the title bar's height is in it
}

// applyFrame is called at a configure, before its size is taken. The
// compositor keeps the size of the whole window when its title bar comes or
// goes. A floating window keeps that of its content instead, as after
// SetSize.
func (ww *wlWindow) applyFrame() {
	if ww.frame.answered {
		ww.frame.answered = false
		if ww.fixedSize() {
			ww.frame.other = true
		} else {
			ww.sizeSet, ww.cfgW, ww.cfgH = true, ww.pendW, ww.pendH
		}
	}
}

// frameLeftOther reports whether the pending configure lets the window float
// again after its frame has changed. The content then gets the size it had.
func (ww *wlWindow) frameLeftOther() bool {
	if ww.fixedSize() || !ww.frame.other {
		return false
	}
	ww.frame.other = false
	if !fixedState(ww.w.state) || ww.place.floatW == 0 {
		return false
	}
	ww.sizeSet, ww.cfgW, ww.cfgH = true, ww.pendW, ww.pendH
	return true
}

// holdSize reports whether the size in the pending configure is to be ignored
// because the window's title bar has just come or gone.
//
// The compositor works the size out from a frame and a content that need not
// belong together. sway, for one, answers a mode that is taken back at once
// only with a size, which has the frame of neither, and may send another one
// after its answer. Taken for the content's, these sizes add up. So a floating
// window keeps its size until two round trips after its last frame have
// brought no configure (one for what the compositor does as it reads the
// frame, one for what it puts off until it has read everything), and for
// lateSize after that. The user's resizing counts at once.
func (ww *wlWindow) holdSize() bool {
	f := &ww.frame
	if f.settle == frameSettled && !time.Now().Before(f.late) {
		return false
	}
	// A window that opened maximized has no size of its own to go back to.
	unknown := fixedState(ww.w.state) && ww.place.floatW == 0
	if ww.resizing || ww.fixedSize() || unknown {
		f.settled()
		f.late = time.Time{}
		return false
	}
	f.settle = frameDraws
	f.turn++
	ww.sizeSet, ww.cfgW, ww.cfgH = true, ww.pendW, ww.pendH
	return true
}

func (f *wlFrame) settled() {
	f.settle = frameSettled
	f.asked = min(f.asked, 1) // the modes before the last get no answer any more
	f.late = time.Now().Add(lateSize)
}

// awaitSettled ends holdSize's time after two quiet round trips.
func (ww *wlWindow) awaitSettled() {
	f := &ww.frame
	f.settle = frameAnswers
	f.turn++
	turn, trips := f.turn, 0
	var trip func()
	trip = func() {
		cb, err := ww.b.conn.Sync()
		if err != nil {
			f.settle = frameSettled // Dispatch reports it
			return
		}
		cb.OnDone = func(uint32) {
			if turn != f.turn {
				return
			}
			if trips++; trips < 2 {
				trip()
				return
			}
			f.settled()
		}
	}
	trip()
}

func (ww *wlWindow) decorationsChanged() {
	if ww.top == nil {
		// Hidden: Show makes a new toplevel, and hears then what the
		// compositor does.
		ww.frame.bare = ww.w.undecorated
		ww.w.setSystemTitleBar(!ww.csd)
		return
	}
	if ww.deco != nil {
		if mode := ww.decoMode(); mode != ww.frame.mode {
			ww.frame.mode = mode
			ww.frame.asked++
			ww.deco.SetMode(mode) // decoConfigured does the rest
			ww.awaitSettled()
			return
		}
		if ww.frame.asked > 0 {
			return
		}
	}
	t := ww.titleH()
	ww.frame.bare = ww.w.undecorated
	ww.w.setSystemTitleBar(!ww.csd)
	w := ww.w
	if ww.fixedSize() {
		// The whole window keeps its size.
		ww.frame.other = true
		if d := t - ww.titleH(); d != 0 {
			w.height = max(1, w.height+d)
			fw, fh := w.FramebufferSize()
			ww.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
		}
	} else {
		ww.sizeSet = true // the compositor may repeat the size it had
	}
	ww.sendMinSize()
	ww.sendMaxSize()
	ww.sendGeometry(w.width, w.height)
	w.wantFrame() // applies it all
	ww.b.sendTextInput(ww)
	if ww.b.ptrFocus == ww {
		ww.pointerMoved() // what is under the pointer has changed
	}
}

var _ decorationsBackend = (*wlWindow)(nil)
