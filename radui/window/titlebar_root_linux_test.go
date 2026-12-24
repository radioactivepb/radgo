//go:build linux

package window_test

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// A new title in RadUI's own title bar is shown by one frame of an idle
// Root, and no more, by either renderer; none is drawn while the window is
// hidden, and a Renderer that fails for it doesn't make frames without end.
func TestRootTitleBarFrame288(t *testing.T) {
	for _, cpu := range []bool{false, true} {
		x := window.NewTitleBarTest(t, window.Options{Width: 200, Height: 100})
		x.Opening(cpu)
		th, err := testtheme.New(widget.Light)
		if err != nil {
			t.Fatal(err)
		}
		r := widget.NewRoot(x.Window(), th)
		r.SetContent(widget.NewLabel("still"))
		step := func(what string, want int) {
			t.Helper()
			n := len(x.Kinds())
			for range 8 {
				for _, e := range x.Events() {
					r.Handle(e)
				}
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
			}
			if d := r.Deadline(); d == 0 {
				t.Errorf("cpu %v, %s: the Root still has work", cpu, what)
			}
			if k := x.Kinds(); want >= 0 && len(k) != n+want {
				t.Errorf("cpu %v, %s: attaches %v, want %d", cpu, what, k[n:], want)
			}
		}
		step("start", -1)
		step("idle", 0)
		x.Window().SetTitle("new")
		step("a new title", 1)
		x.Window().Hide()
		x.Window().SetTitle("hidden")
		step("hidden", 0)
		x.Window().Show()
		step("shown", 1)
		if !cpu {
			x.FailEnd(errors.New("the card is lost"))
			x.Window().SetTitle("lost")
			step("a lost frame", 1)
		}
	}
}
