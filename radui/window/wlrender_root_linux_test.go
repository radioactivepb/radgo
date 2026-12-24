//go:build linux

package window_test

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func renderRoot(t *testing.T) (*window.RenderTest, *widget.Root, *widget.Button, func()) {
	x := window.NewRenderTest(t, window.Options{Width: 200, Height: 100})
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	r := widget.NewRoot(x.Window(), th)
	b := widget.NewButton("one", nil)
	r.SetContent(b)
	// step is a turn of the app's loop, until nothing more comes.
	step := func() {
		for range 6 {
			for _, e := range x.Events() {
				r.Handle(e)
			}
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		}
	}
	step()
	return x, r, b, step
}

// The card is lost while the last frame of a change is sent off. The app
// must draw it again, by the CPU, without another change.
func TestRenderRootRepaintsLostFrame(t *testing.T) {
	x, _, b, step := renderRoot(t)
	n := len(x.Kinds())
	if n == 0 || x.Kinds()[n-1] != "gpu" {
		t.Fatalf("attaches %v", x.Kinds())
	}
	x.FailEnd(errors.New("the card is lost"))
	b.SetText("two")
	step()
	if k := x.Kinds(); len(k) != n+1 || k[n] != "shm" {
		t.Errorf("the change is never shown: attaches %v, before it %v", k, k[:n])
	}
}

// The same when the loss shows in FramePending, after the last frame was
// committed: the design has the window repaint everything on the CPU.
func TestRenderRootRepaintsAfterLoss(t *testing.T) {
	x, _, b, step := renderRoot(t)
	b.SetText("two")
	step()
	n := len(x.Kinds())
	x.FailReady(errors.New("the card is lost"))
	step() // nothing changed; FramePending meets the error
	if k := x.Kinds(); len(k) != n+1 || k[n] != "shm" {
		t.Errorf("nothing drawn after the loss: attaches %v, before it %v", k, k[:n])
	}
}

func TestRenderRootHideShow(t *testing.T) {
	x, _, _, step := renderRoot(t)
	n := len(x.Kinds())
	x.Window().Hide()
	step()
	x.Window().Show()
	step()
	if k := x.Kinds(); k[len(k)-1] == "null" {
		t.Errorf("no frame after Show: attaches %v, before %v", k, k[:n])
	}
}

// Without a Renderer at all: Hide and Show by an app with nothing focused.
func TestRenderRootHideShowCPU(t *testing.T) {
	x := window.NewRenderTest(t, window.Options{Width: 200, Height: 100})
	x.Opening(true)
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	r := widget.NewRoot(x.Window(), th)
	r.SetContent(widget.NewButton("one", nil))
	step := func() {
		for range 6 {
			for _, e := range x.Events() {
				if err := r.Step(e); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.Step(nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	step()
	x.Window().Hide()
	step()
	x.Window().Show()
	step()
	if k := x.Kinds(); k[len(k)-1] == "null" {
		t.Errorf("no frame after Show: %v", k)
	}
}
