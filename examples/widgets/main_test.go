package main

import (
	"image/png"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/testfont/testtheme"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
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
	th, err := testtheme.New(widget.Light)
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
		for i := 0; i < tabs.Len(); i++ {
			tabs.Select(i)
			if err := root.Frame(); err != nil {
				t.Fatal(err)
			}
			if dir := os.Getenv("RADUI_SNAP"); dir != "" {
				f, _ := os.Create(dir + "/gallery-" + []string{"light", "dark"}[scheme] + "-" + strings.ToLower(tabs.Title(i)) + ".png")
				png.Encode(f, h.fb)
				f.Close()
			}
		}
	}
}

// TestGalleryTokens renders the gallery restyled by design tokens.
func TestGalleryTokens(t *testing.T) {
	th, err := testtheme.New(widget.Light)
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
	tk := widget.Tokens{Accent: gfx.RGB(0, 150, 136), Neutral: gfx.RGB(150, 110, 70), Radius: 10, Density: -0.5, TypeRatio: 1.25}
	if got := tokensGo(tk); got != "widget.Tokens{Accent: gfx.RGB(0, 150, 136), Neutral: gfx.RGB(150, 110, 70), TypeRatio: 1.25, Radius: 10, Density: -0.5}" {
		t.Errorf("tokensGo: %s", got)
	}
	for _, scheme := range []widget.Scheme{widget.Light, widget.Dark} {
		root.SetTheme(th.WithScheme(scheme).WithTokens(tk))
		for _, i := range []int{0, tabs.Len() - 1} {
			tabs.Select(i)
			if err := root.Frame(); err != nil {
				t.Fatal(err)
			}
			if dir := os.Getenv("RADUI_SNAP"); dir != "" {
				f, _ := os.Create(dir + "/tokens-" + []string{"light", "dark"}[scheme] + "-" + strings.ToLower(tabs.Title(i)) + ".png")
				png.Encode(f, h.fb)
				f.Close()
			}
		}
	}
}
