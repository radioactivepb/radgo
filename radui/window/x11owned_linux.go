//go:build linux

package window

import (
	"slices"

	"git.radon.win/radon/radgo/radui/internal/x11"
)

// Owned and modal windows on X11 (owned.go has the shared part).
//
// Before the window is first mapped it gets WM_TRANSIENT_FOR naming the
// owner (ICCCM 4.1.2.6), _NET_WM_WINDOW_TYPE_DIALOG, and, when modal,
// _NET_WM_STATE_MODAL in _NET_WM_STATE (EWMH). It is created centered
// over the owner's content; most window managers center transients
// themselves anyway. Hide keeps _NET_WM_STATE, so Show maps the window
// with the modal state again.
//
// A tool window (Options.ToolWindow) is typed _NET_WM_WINDOW_TYPE_UTILITY
// instead, with _NET_WM_STATE_SKIP_TASKBAR and _SKIP_PAGER and never
// the modal state, and is not centered over its owner: the window
// manager places it, or Options.Positioned does (x11_linux.go, with
// USPosition in WM_NORMAL_HINTS so the window manager keeps it there).

// x11OwnedAtoms are the atoms of owned windows, interned on first use.
type x11OwnedAtoms struct {
	ok                                  bool
	windowType, typeDialog, stateModal  uint32
	typeUtility, skipTaskbar, skipPager uint32
}

func (b *x11Backend) ownedAtoms() x11OwnedAtoms {
	if b.oatoms.ok {
		return b.oatoms
	}
	as, err := b.c.InternAtoms("_NET_WM_WINDOW_TYPE", "_NET_WM_WINDOW_TYPE_DIALOG", "_NET_WM_STATE_MODAL",
		"_NET_WM_WINDOW_TYPE_UTILITY", "_NET_WM_STATE_SKIP_TASKBAR", "_NET_WM_STATE_SKIP_PAGER")
	if err == nil {
		b.oatoms = x11OwnedAtoms{true, as[0], as[1], as[2], as[3], as[4], as[5]}
	}
	return b.oatoms
}

// ownedOrigin returns where, in root coordinates (device pixels), a
// window of pxW by pxH centers over owner's content; ok is false when
// the owner is not an X11 window or its position can't be read.
func (b *x11Backend) ownedOrigin(owner *Window, pxW, pxH int) (x, y int, ok bool) {
	ow, isX := owner.be.(*x11Window)
	if !isX || ow.withdrawn {
		return 0, 0, false
	}
	rx, ry, err := b.c.TranslateCoordinates(ow.id, b.scr.Root, 0, 0)
	if err != nil {
		return 0, 0, false
	}
	x = int(rx) + (ow.pxW-pxW)/2
	y = int(ry) + (ow.pxH-pxH)/2
	return clampCoord(x), clampCoord(y), true
}

// setOwned sets the owner and dialog (or utility) properties of a new
// owned window, before it is mapped.
func (ww *x11Window) setOwned(owner *Window, modal, tool bool) {
	b := ww.b
	ow, ok := owner.be.(*x11Window)
	if !ok {
		return
	}
	c := b.c
	c.ChangeProperty32(ww.id, x11.AtomWMTransientFor, x11.AtomWindow, ow.id)
	at := b.ownedAtoms()
	if !at.ok {
		return
	}
	if tool {
		c.ChangeProperty32(ww.id, at.windowType, x11.AtomAtom, at.typeUtility)
		c.ChangeProperty32(ww.id, b.atoms.netWMState, x11.AtomAtom, at.skipTaskbar, at.skipPager)
		return
	}
	c.ChangeProperty32(ww.id, at.windowType, x11.AtomAtom, at.typeDialog)
	if modal {
		c.ChangeProperty32(ww.id, b.atoms.netWMState, x11.AtomAtom, at.stateModal)
	}
}

// keepModal makes sure a modal window's state, about to be set again
// before Show maps it, still holds _NET_WM_STATE_MODAL, and a tool
// window's still holds the skip-taskbar and skip-pager states.
func (ww *x11Window) keepModal(st []uint32) []uint32 {
	if !ww.w.modal && !ww.w.tool {
		return st
	}
	at := ww.b.ownedAtoms()
	if !at.ok {
		return st
	}
	keep := []uint32{at.stateModal}
	if ww.w.tool {
		keep = []uint32{at.skipTaskbar, at.skipPager}
	}
	for _, a := range keep {
		if !slices.Contains(st, a) {
			st = append(st, a)
		}
	}
	return st
}
