//go:build darwin

package a11y_test

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/window"
)

// weakRef refers to an Objective-C object without keeping it alive.
type weakRef struct{ slot *uintptr }

func newWeakRef(id darwin.ID) weakRef {
	r := weakRef{new(uintptr)}
	ffi.Call(darwin.Func("objc_initWeak"), uintptr(unsafe.Pointer(r.slot)), uintptr(id))
	return r
}

func (r weakRef) alive() bool {
	id := darwin.ID(ffi.Call(darwin.Func("objc_loadWeakRetained"), uintptr(unsafe.Pointer(r.slot))))
	runtime.KeepAlive(r.slot)
	id.Release()
	return id != 0
}

func (r weakRef) close() {
	ffi.Call(darwin.Func("objc_destroyWeak"), uintptr(unsafe.Pointer(r.slot)))
	runtime.KeepAlive(r.slot)
}

// textQuestions are what VoiceOver asks a text element. A goroutine answers
// them, on a thread of its own.
var textQuestions = []struct {
	name string
	ask  func(view, field darwin.ID)
}{
	{"nothing", func(_, _ darwin.ID) {}},
	{"focus", func(view, _ darwin.ID) { view.Send("window").Send("accessibilityFocusedUIElement") }},
	{"string", func(_, field darwin.ID) {
		field.Send("accessibilityStringForRange:", darwin.Range{Loc: 1, Len: 1})
	}},
	{"attributed string", func(_, field darwin.ID) {
		field.Send("accessibilityAttributedStringForRange:", darwin.Range{Loc: 0, Len: 3})
	}},
	{"line", func(_, field darwin.ID) {
		field.Send("accessibilityLineForIndex:", 1)
	}},
	{"frame of a letter", func(_, field darwin.ID) {
		field.SendRect("accessibilityFrameForRange:", darwin.Range{Loc: 1, Len: 1})
	}},
	{"what can be set", func(_, field darwin.ID) {
		for _, sel := range []string{"setAccessibilityFocused:", "accessibilityFrame"} {
			field.Send("isAccessibilitySelectorAllowed:", darwin.Sel(sel))
		}
	}},
	{"actions", func(_, field darwin.ID) {
		if field.SendBool("respondsToSelector:", darwin.Sel("accessibilityActionNames")) {
			field.Send("accessibilityActionNames")
		}
	}},
}

// TestAskedWindowsFreedE2E checks that a closed window goes also when
// VoiceOver has asked about the text in it.
func TestAskedWindowsFreedE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	for _, q := range textQuestions {
		t.Run(q.name, func(t *testing.T) {
			onMain(func() {
				app := window.NewApp()
				if app.Err() != nil {
					t.Error(app.Err())
					return
				}
				defer app.Close()
				var w *window.Window
				ad, err := a11y.Open(context.Background(), &a11y.Options{Native: func(uint32) uintptr { return w.Native() }})
				if err != nil {
					t.Error(err)
					return
				}
				defer ad.Close()
				if w, err = app.NewWindow(window.Options{Title: "asked", Width: 300, Height: 200}); err != nil {
					t.Error(err)
					return
				}
				pump(app, 100*time.Millisecond)
				ln := a11y.TextLine{End: 3, Bounds: gfx.Rect{X: 12, Y: 14, W: 24, H: 16}, X: []float64{12, 20, 28, 36}}
				ad.Update(1, &a11y.Tree{Root: 1, Focus: 2, Nodes: map[uint64]*a11y.Node{
					1: {ID: 1, Role: a11y.RoleWindow, Name: "asked", Children: []uint64{2}},
					2: {ID: 2, Role: a11y.RoleTextField, Name: "Name", States: a11y.Focusable | a11y.Editable,
						Bounds: gfx.Rect{X: 10, Y: 10, W: 200, H: 24},
						Text:   &a11y.Text{Value: "abc", Caret: 3, SelStart: 3, SelEnd: 3, Lines: []a11y.TextLine{ln}}},
				}})

				view := darwin.ID(w.Native())
				pool := darwin.PoolPush()
				win, seen := newWeakRef(view.Send("window")), newWeakRef(view)
				field := view.Send("accessibilityChildren").Send("objectAtIndex:", 0)
				for range 10 { // more than one of the program's threads may answer
					q.ask(view, field)
				}
				darwin.PoolPop(pool)
				defer win.close()
				defer seen.close()

				w.Close()
				ad.Remove(1)
				for end := time.Now().Add(5 * time.Second); (win.alive() || seen.alive()) && time.Now().Before(end); {
					pump(app, 50*time.Millisecond)
				}
				if win.alive() || seen.alive() {
					t.Errorf("after the window was closed its NSWindow is there: %v, its NSView: %v", win.alive(), seen.alive())
				}
			})
		})
	}
}
