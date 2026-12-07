package main

import (
	"image/png"
	"os"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/widget"
	"git.radon.win/radon/radui-go/window"
)

type host struct{ fb *gfx.Surface }

func (h *host) Size() (int, int)          { return 820, 600 }
func (h *host) Scale() float64            { return 1 }
func (h *host) Framebuffer() *gfx.Surface { return h.fb }
func (h *host) Present() error            { return nil }
func (h *host) FramePending() bool        { return false }
func (h *host) SetCursor(window.Cursor)   {}

// TestGallery builds the gallery offscreen, switches through the tabs
// and themes, and writes PNGs to $RADUI_SNAP when set.
func TestGallery(t *testing.T) {
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	h := &host{fb: gfx.NewSurface(820, 600)}
	root := widget.NewRoot(h, th)
	root.SetContent(build(root, th))
	var tabs *widget.Tabs
	widget.Walk(root.Content(), func(w widget.Widget) bool {
		if x, ok := w.(*widget.Tabs); ok {
			tabs = x
		}
		return true
	})
	for _, scheme := range []widget.Scheme{widget.Light, widget.Dark} {
		root.SetTheme(th.WithScheme(scheme))
		for i := 0; i < 3; i++ {
			tabs.Select(i)
			if err := root.Frame(); err != nil {
				t.Fatal(err)
			}
			if dir := os.Getenv("RADUI_SNAP"); dir != "" {
				f, _ := os.Create(dir + "/gallery-" + []string{"light", "dark"}[scheme] + "-" + string(rune('0'+i)) + ".png")
				png.Encode(f, h.fb)
				f.Close()
			}
		}
	}
}
