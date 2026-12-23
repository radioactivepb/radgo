//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaOwnedE2E opens a modal owned window and checks what AppKit
// sees: a child window of the owner, above it, without a miniaturize
// button, centered over the owner; taken off the owner while hidden and
// closed with it.
func TestCocoaOwnedE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		owner, err := a.NewWindow(Options{Title: "owner", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		d, err := a.NewWindow(Options{Title: "dialog", Width: 200, Height: 100, Owner: owner, Modal: true})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 200*time.Millisecond)
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		ow, dw := owner.be.(*cocoaWindow).win, d.be.(*cocoaWindow).win
		isChild := func() bool {
			kids := ow.Send("childWindows")
			for i := range kids.SendUint("count") {
				if kids.Send("objectAtIndex:", i) == dw {
					return true
				}
			}
			return false
		}
		if !isChild() || dw.Send("parentWindow") != ow {
			t.Error("dialog is not a child window of its owner")
		}
		if dw.SendUint("styleMask")&4 != 0 {
			t.Error("dialog has a miniaturize button")
		}
		zoomOn := func(win darwin.ID) bool {
			return win.Send("standardWindowButton:", int64(2)).SendBool("isEnabled")
		}
		if zoomOn(dw) || zoomOn(ow) {
			t.Errorf("zoom buttons enabled: dialog %v, owner %v; want both off while modal", zoomOn(dw), zoomOn(ow))
		}
		of, df := ow.SendRect("frame"), dw.SendRect("frame")
		cx, cy := of.Origin.X+of.Size.W/2, of.Origin.Y+of.Size.H/2
		if dx, dy := df.Origin.X+df.Size.W/2, df.Origin.Y+df.Size.H/2; abs64(dx-cx) > 1 || abs64(dy-cy) > 1 {
			t.Errorf("dialog centered at %v,%v, want over the owner at %v,%v", dx, dy, cx, cy)
		}
		d.Hide()
		if isChild() {
			t.Error("hidden dialog is still a child window")
		}
		if !zoomOn(ow) {
			t.Error("owner's zoom button still off with the dialog hidden")
		}
		d.Show()
		if !isChild() {
			t.Error("dialog shown again is not a child window")
		}
		owner.Close()
		if !d.Closed() {
			t.Error("dialog open after its owner closed")
		}
	})
}

// TestCocoaToolWindowE2E: a tool window is not a child window of its
// owner, floats (NSFloatingWindowLevel), hides on deactivate, and opens
// at its start position.
func TestCocoaToolWindowE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		owner, err := a.NewWindow(Options{Title: "owner", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		tw, err := a.NewWindow(Options{Title: "tool", Width: 200, Height: 100, Owner: owner, Modal: true, ToolWindow: true,
			Positioned: true, ScreenX: 120, ScreenY: 140})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 200*time.Millisecond)
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		ow, tww := owner.be.(*cocoaWindow).win, tw.be.(*cocoaWindow).win
		if tww.Send("parentWindow") != 0 {
			t.Error("tool window is a child window")
		}
		if kids := ow.Send("childWindows"); kids != 0 && kids.SendUint("count") != 0 {
			t.Error("owner has child windows")
		}
		if lvl := tww.SendUint("level"); lvl != 3 {
			t.Errorf("tool window level %d, want 3 (floating)", lvl)
		}
		if !tww.SendBool("hidesOnDeactivate") {
			t.Error("tool window does not hide on deactivate")
		}
		if x, y, ok := tw.ScreenPosition(); !ok || x != 120 || y != 140 {
			t.Errorf("tool window at %d,%d (%v), want 120,140", x, y, ok)
		}
		if tw.Modal() || !tw.ToolWindow() {
			t.Error("tool window is modal, or not a tool window")
		}
		owner.Hide()
		if tw.Visible() {
			t.Error("tool window visible after its owner's Hide")
		}
		owner.Show()
		if !tw.Visible() || tww.Send("parentWindow") != 0 {
			t.Error("tool window not shown with its owner, or a child window now")
		}
		owner.Close()
		if !tw.Closed() {
			t.Error("tool window open after its owner closed")
		}
	})
}
