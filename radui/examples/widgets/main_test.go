package main

import (
	"image/png"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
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

// TestGalleryRTL renders every tab of the gallery mirrored, as -dir rtl
// shows it, and writes PNGs to $RADUI_SNAP when set.
func TestGalleryRTL(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	h := &host{fb: gfx.NewSurface(820, 600)}
	root := widget.NewRoot(h, th)
	root.SetDirection(widget.DirRTL)
	root.SetContent(build(root, th))
	var tabs *widget.Tabs
	var bar *widget.MenuBar
	widget.Walk(root.Content(), func(w widget.Widget) bool {
		switch x := w.(type) {
		case *widget.Tabs:
			tabs = x
		case *widget.MenuBar:
			bar = x
		}
		return true
	})
	for i := 0; i < tabs.Len(); i++ {
		tabs.Select(i)
		if err := root.Frame(); err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("RADUI_SNAP"); dir != "" {
			f, err := os.Create(dir + "/gallery-rtl-" + strings.ToLower(tabs.Title(i)) + ".png")
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, h.fb)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	// The menu bar starts at the right.
	if r := bar.WindowRect(); r.W < 400 {
		t.Fatalf("menu bar %+v", r)
	}
	tree := root.AccessTree("gallery")
	file, help := -1.0, -1.0
	for _, n := range tree.Nodes {
		switch n.Name {
		case "File":
			file = n.Bounds.X
		case "Help":
			help = n.Bounds.X
		}
	}
	if file < help || file < 700 {
		t.Errorf("rtl menu titles: File at x %v, Help at x %v; want File at the right", file, help)
	}
}

// The Theme page's Dark switch follows the desktop, as the menu does.
func TestDarkSwitchFollows(t *testing.T) {
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 1000, Height: 760})
	root := h.Root()
	root.SetFollowSystem(true)
	root.SetContent(build(root, root.Theme()))
	h.Frame()
	h.Find(a11y.RoleTab, "Theme").Click()
	h.Frame()
	for _, scheme := range []window.ColorScheme{window.PreferDark, window.PreferLight, window.PreferDark} {
		h.Send(window.AppearanceEvent{Scheme: scheme})
		h.Frame()
		if on := h.Find(a11y.RoleToggleButton, "Dark").Checked(); on != (scheme == window.PreferDark) {
			t.Errorf("switch on %v after the desktop's scheme changed to %v", on, scheme)
		}
	}
	h.Find(a11y.RoleToggleButton, "Dark").Click()
	if root.Theme().Scheme != widget.Light || root.FollowSystem {
		t.Errorf("one click: theme %v, following %v", root.Theme().Scheme, root.FollowSystem)
	}
}

// #240: the Accent field shows the window's accent, also the desktop's,
// and the emoji button keeps its own height beside the text area.
func TestGalleryAccentAndEmojiButton(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	root := widget.NewRoot(&host{fb: gfx.NewSurface(820, 600)}, th)
	root.SetContent(build(root, th))
	var tabs *widget.Tabs
	widget.Walk(root.Content(), func(w widget.Widget) bool {
		if x, ok := w.(*widget.Tabs); ok {
			tabs = x
		}
		return true
	})
	show := func(title string) {
		for i := range tabs.Len() {
			if tabs.Title(i) == title {
				tabs.Select(i)
			}
		}
		if err := root.Frame(); err != nil {
			t.Fatal(err)
		}
	}

	show("Emoji")
	seen := false
	widget.Walk(root.Content(), func(w widget.Widget) bool {
		if b, ok := w.(*widget.Button); ok && b.Tooltip == "Emoji" {
			seen = true
			if h := b.Bounds().H; h > 60 {
				t.Errorf("the emoji button is %v tall", h)
			}
		}
		return true
	})
	if !seen {
		t.Error("no emoji button")
	}

	show("Theme")
	purple := gfx.RGB(131, 82, 203)
	shown := func() bool {
		found := false
		widget.Walk(root.Content(), func(w widget.Widget) bool {
			if b, ok := w.(*widget.ColorButton); ok && b.Color() == purple {
				found = true
			}
			return true
		})
		return found
	}
	if shown() {
		t.Fatal("the colour is there before the desktop has said it")
	}
	root.Handle(window.AppearanceEvent{HasAccent: true, Accent: purple})
	if err := root.Frame(); err != nil {
		t.Fatal(err)
	}
	if !shown() {
		t.Error("the Accent field does not show the desktop's accent")
	}
}
