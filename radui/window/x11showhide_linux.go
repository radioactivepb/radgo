//go:build linux

package window

import (
	"encoding/binary"
	"slices"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/internal/x11"
)

// Hide, Show, Activate, SetKeepAbove and RequestAttention on X11 (ICCCM 4.1.4, EWMH).

func (ww *x11Window) hide() {
	b := ww.b
	if ww.withdrawn {
		return
	}
	// The window manager deletes _NET_WM_STATE when the window is
	// withdrawn; keep it to set again before the window is mapped.
	if p, err := b.c.GetProperty(ww.id, b.atoms.netWMState, 4096); err == nil {
		ww.keptState = slices.DeleteFunc(p.Uint32s(), func(a uint32) bool { return a == b.atoms.netWMStateHidden })
	}
	ww.withdrawn = true
	b.c.UnmapWindow(ww.id)
	// ICCCM 4.1.4: withdrawing a window takes UnmapWindow and a
	// synthetic UnmapNotify on the root, so a window manager also
	// withdraws a window that it shows minimized (and so unmapped).
	var ev [32]byte
	ev[0] = x11.EvUnmapNotify
	binary.LittleEndian.PutUint32(ev[4:], b.scr.Root)
	binary.LittleEndian.PutUint32(ev[8:], ww.id)
	b.c.SendEvent(false, b.scr.Root, x11.SubstructureNotify|x11.SubstructureRedirect, ev)
	b.c.Flush()
}

func (ww *x11Window) show() {
	b := ww.b
	if !ww.withdrawn {
		return
	}
	ww.withdrawn = false
	st := slices.DeleteFunc(ww.keptState, func(a uint32) bool { return a == b.atoms.netWMStateAbove })
	if ww.above {
		st = append(st, b.atoms.netWMStateAbove)
	}
	st = ww.keepModal(st)
	ww.keptState = nil
	// A withdrawn window's _NET_WM_STATE is the client's to set (EWMH).
	if len(st) > 0 {
		b.c.ChangeProperty32(ww.id, b.atoms.netWMState, x11.AtomAtom, st...)
	} else {
		b.c.DeleteProperty(ww.id, b.atoms.netWMState)
	}
	b.c.MapWindow(ww.id)
	b.c.Flush()
}

func (ww *x11Window) activate(token string) bool {
	b := ww.b
	t, ok := startupTime(token)
	if !ok {
		t = b.userTime
	}
	// Source 1: an application; then the time of the user action this
	// answers, and our currently active window (none known: 0).
	ev := x11.ClientMessage(ww.id, b.atoms.netActiveWindow, 1, t, 0)
	b.c.SendEvent(false, b.scr.Root, x11.SubstructureNotify|x11.SubstructureRedirect, ev)
	b.c.Flush()
	return true
}

// startupTime reads the time stamp from a startup notification ID
// (DESKTOP_STARTUP_ID), which by convention ends in "_TIME<time>".
func startupTime(id string) (uint32, bool) {
	i := strings.LastIndex(id, "_TIME")
	if i < 0 {
		return 0, false
	}
	t, err := strconv.ParseUint(id[i+len("_TIME"):], 10, 32)
	if err != nil || t == 0 {
		return 0, false
	}
	return uint32(t), true
}

func (ww *x11Window) setKeepAbove(on bool) bool {
	ww.above = on
	if !ww.withdrawn { // else Show sets it
		ww.sendState(on, ww.b.atoms.netWMStateAbove, 0)
		ww.b.c.Flush()
	}
	return true
}

// requestAttention adds _NET_WM_STATE_DEMANDS_ATTENTION, which the
// window manager takes away when the window gets the focus, and sets
// the ICCCM UrgencyHint in WM_HINTS for window managers that only know
// that (i3, dwm and others), which the window clears itself on FocusIn.
// A window that already has the keyboard focus needs no attention, so
// nothing is requested (as on Windows, which skips the foreground
// window); the call still reports true.
func (ww *x11Window) requestAttention() bool {
	if ww.b.kbFocus == ww {
		return true
	}
	ww.sendState(true, ww.b.atoms.netWMStateDemandsAttention, 0)
	ww.setUrgencyHint(true)
	ww.b.c.Flush()
	return true
}

// WM_HINTS flags (ICCCM 4.1.2.4): InputHint (the input field is
// valid) and UrgencyHint.
const (
	wmHintsInput   = 1 << 0
	wmHintsUrgency = 1 << 8
)

// setUrgencyHint sets WM_HINTS to InputHint|UrgencyHint, or to
// InputHint alone, with input = 1 (the window takes keyboard input
// through the focus model, as GTK and Qt write it). Without InputHint
// a window manager with the Globally Active default would not focus
// the window. radui sets no other WM_HINTS field.
func (ww *x11Window) setUrgencyHint(on bool) {
	var h [9]uint32 // flags, input, initial_state, icon_pixmap, icon_window, icon_x, icon_y, icon_mask, window_group
	h[0], h[1] = wmHintsInput, 1
	if on {
		h[0] |= wmHintsUrgency
	}
	ww.b.c.ChangeProperty32(ww.id, x11.AtomWMHints, x11.AtomWMHints, h[:]...)
	ww.urgent = on
}

// keepState adds the state atoms (0 for none) to the state Show sets,
// or takes them out of it, for a state asked for while withdrawn.
func (ww *x11Window) keepState(on bool, atoms ...uint32) {
	for _, a := range atoms {
		if a == 0 {
			continue
		}
		ww.keptState = slices.DeleteFunc(ww.keptState, func(x uint32) bool { return x == a })
		if on {
			ww.keptState = append(ww.keptState, a)
		}
	}
}

// setShortcutCapture reports false: no menu bar takes keys first.
func (ww *x11Window) setShortcutCapture(bool) bool { return false }
