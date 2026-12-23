package widget

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// bannerPixel returns the colour at pixel (x, y) of a surface (stored BGRA).
func bannerPixel(fb *gfx.Surface, x, y int) gfx.Color {
	i := y*fb.Stride + x*4
	return gfx.Color{B: fb.Pix[i], G: fb.Pix[i+1], R: fb.Pix[i+2], A: fb.Pix[i+3]}
}

func colorNear(a, b gfx.Color, tol int) bool {
	return absInt(int(a.R)-int(b.R)) <= tol && absInt(int(a.G)-int(b.G)) <= tol &&
		absInt(int(a.B)-int(b.B)) <= tol
}

// bannerButton returns the banner's button with text label ("" for the
// close button).
func bannerButton(b *Banner, label string) *Button {
	if label == "" {
		return b.closeBtn
	}
	for _, a := range b.actions {
		if a.Text() == label {
			return a
		}
	}
	return nil
}

func TestBannerLayoutAndClose(t *testing.T) {
	content := box(10, 100)
	content.Grow = 1
	b := NewBanner(BannerWarning, "This file changed on disk.")
	var reloads, closes int
	b.AddAction("Reload", func() { reloads++ })
	b.OnClose = func() { closes++ }
	r, _ := newTestRoot(t, 400, 300, Column(b, content).WithGap(0))

	br := b.WindowRect()
	th := r.Theme()
	if br.X != 0 || br.Y != 0 || br.W != 400 {
		t.Fatalf("banner at %+v, want the full width at the top", br)
	}
	if br.H < th.ControlHeight+12 || br.H > th.ControlHeight+20 {
		t.Errorf("one-line banner height %v, want about the control height %v plus padding", br.H, th.ControlHeight)
	}
	if cr := content.WindowRect(); cr.Y != br.H {
		t.Errorf("content starts at %v, want under the banner at %v", cr.Y, br.H)
	}
	// Row order, left to right: icon, text, Reload, close.
	ir, mr := b.icon.WindowRect(), b.msg.WindowRect()
	ar, xr := bannerButton(b, "Reload").WindowRect(), b.closeBtn.WindowRect()
	if !(ir.X < mr.X && mr.X+mr.W <= ar.X && ar.X+ar.W <= xr.X) {
		t.Errorf("row out of order: icon %+v text %+v action %+v close %+v", ir, mr, ar, xr)
	}
	if end := xr.X + xr.W; end != 400-6 {
		t.Errorf("close button ends at %v, want 394 (the padding)", end)
	}

	// An action runs its callback and leaves the banner up.
	click(r, ar.X+ar.W/2, ar.Y+ar.H/2)
	if reloads != 1 || b.Hidden() || closes != 0 {
		t.Fatalf("action: reloads %d hidden %v closes %d", reloads, b.Hidden(), closes)
	}
	// The close button hides it; the content moves up.
	click(r, xr.X+xr.W/2, xr.Y+xr.H/2)
	r.Layout()
	if !b.Hidden() || closes != 1 {
		t.Fatalf("close: hidden %v closes %d", b.Hidden(), closes)
	}
	if cr := content.WindowRect(); cr.Y != 0 {
		t.Errorf("content at %v after close, want 0", cr.Y)
	}
	b.Close() // already closed: OnClose is not called again
	if closes != 1 {
		t.Errorf("OnClose ran %d times", closes)
	}
	b.SetHidden(false)
	r.Layout()
	if content.WindowRect().Y != br.H {
		t.Errorf("shown again: content not pushed down")
	}
}

func TestBannerWrapsLongText(t *testing.T) {
	b := NewBanner(BannerInfo, "short")
	r, _ := newTestRoot(t, 300, 400, Column(b))
	one := b.WindowRect().H
	b.SetText(strings.Repeat("A long message that has to wrap. ", 6))
	r.Layout()
	if h := b.WindowRect().H; h <= one+10 {
		t.Errorf("wrapped banner %v tall, one line %v", h, one)
	}
	if xr := b.closeBtn.WindowRect(); xr.X+xr.W > 300 {
		t.Errorf("close button pushed out: %+v", xr)
	}
}

func TestBannerKeyboard(t *testing.T) {
	field := NewTextField("")
	b := NewBanner(BannerError, "Sync failed")
	var retried, closes int
	b.AddAction("Retry", func() { retried++ })
	b.OnClose = func() { closes++ }
	r, _ := newTestRoot(t, 400, 200, Column(b, field))

	// Tab order: Retry, close, then the field.
	press(r, window.KeyTab, 0)
	if r.Focus() != Widget(bannerButton(b, "Retry")) {
		t.Fatalf("first Tab focused %T", r.Focus())
	}
	press(r, window.KeySpace, 0)
	if retried != 1 {
		t.Fatalf("Space on Retry: %d", retried)
	}
	press(r, window.KeyTab, 0)
	if r.Focus() != Widget(b.closeBtn) {
		t.Fatalf("second Tab focused %T", r.Focus())
	}
	press(r, window.KeyTab, 0)
	if r.Focus() != Widget(field) {
		t.Fatalf("third Tab focused %T", r.Focus())
	}
	// Escape in the field is not the banner's.
	press(r, window.KeyEscape, 0)
	if b.Hidden() {
		t.Fatalf("Escape outside the banner closed it")
	}
	// Shift+Escape on one of its buttons is not Escape.
	r.SetFocus(bannerButton(b, "Retry"))
	press(r, window.KeyEscape, window.ModShift)
	if b.Hidden() || closes != 0 {
		t.Fatalf("Shift+Escape closed the banner: hidden %v closes %d", b.Hidden(), closes)
	}
	// Escape on one of its buttons closes it.
	press(r, window.KeyEscape, 0)
	if !b.Hidden() || closes != 1 {
		t.Fatalf("Escape on Retry: hidden %v closes %d", b.Hidden(), closes)
	}
	if f := r.Focus(); f != nil && isUnder(f, b) {
		t.Errorf("focus left on the hidden banner: %T", f)
	}

	// A banner that is not closable has no close button and ignores
	// Escape.
	b.SetHidden(false)
	b.SetClosable(false)
	r.Layout()
	if b.Closable() || !b.closeBtn.Hidden() {
		t.Fatalf("SetClosable(false) kept the close button")
	}
	r.SetFocus(bannerButton(b, "Retry"))
	press(r, window.KeyEscape, 0)
	if b.Hidden() {
		t.Fatalf("Escape closed a banner that is not closable")
	}
	press(r, window.KeyTab, 0)
	if r.Focus() != Widget(field) {
		t.Errorf("Tab after Retry focused %T, want the field (no close button)", r.Focus())
	}
}

func isUnder(w, top Widget) bool {
	for ; w != nil; w = w.WidgetBase().Parent() {
		if w == top {
			return true
		}
	}
	return false
}

func TestBannerAccess(t *testing.T) {
	b := NewBanner(BannerWarning, "Update ready")
	b.AddAction("Restart", nil)
	r, _ := newTestRoot(t, 400, 200, Column(b, box(10, 10)))
	tree := r.AccessTree("t")
	n := find(tree, a11y.RoleAlert, "Update ready")
	if n == nil {
		t.Fatalf("no alert node:\n%s", dump(tree))
	}
	if n.Description != "Warning" {
		t.Errorf("description %q, want Warning", n.Description)
	}
	var buttons []string
	var walk func(id uint64)
	walk = func(id uint64) {
		c := tree.Nodes[id]
		if c.Role == a11y.RoleButton {
			buttons = append(buttons, c.Name)
		}
		for _, k := range c.Children {
			walk(k)
		}
	}
	walk(n.ID)
	if strings.Join(buttons, ",") != "Restart,Close" {
		t.Errorf("buttons in the alert: %q", buttons)
	}
	b.SetKind(BannerError)
	b.SetText("Update failed")
	tree = r.AccessTree("t")
	if n := find(tree, a11y.RoleAlert, "Update failed"); n == nil || n.Description != "Error" {
		t.Errorf("after SetKind/SetText: %+v", n)
	}
	// A closed banner is gone from the tree, so showing it again is a
	// new alert that screen readers announce.
	b.Close()
	tree = r.AccessTree("t")
	if find(tree, a11y.RoleAlert, "") != nil {
		t.Errorf("closed banner still in the tree:\n%s", dump(tree))
	}
}

// TestBannerPixels checks the painted banner: the tint and coloured
// edge of each kind in both schemes, and the right-to-left mirror.
func TestBannerPixels(t *testing.T) {
	for _, s := range []Scheme{Light, Dark} {
		for _, k := range []BannerKind{BannerInfo, BannerWarning, BannerError} {
			b := NewBanner(k, "Message")
			b.AddAction("Act", nil)
			host := newTestHost(360, 80)
			r := NewRoot(host, testTheme(t, s))
			r.SetContent(Column(b, Grow(box(10, 10), 1)).WithGap(0))
			th := r.Theme()
			c := b.color(th)
			wantBg := Mix(th.Window, c, bannerTint)
			fb := frameOf(r, host)
			br := b.WindowRect()
			mid := int(br.H / 2)
			name := [...]string{"light", "dark"}[s] + "/" + k.String()
			if got := bannerPixel(fb, 1, mid); !colorNear(got, c, 2) {
				t.Errorf("%s: edge %v, want %v", name, got, c)
			}
			// Between the edge and the icon there is only background.
			if got := bannerPixel(fb, bannerEdge+3, mid); !colorNear(got, wantBg, 2) {
				t.Errorf("%s: background %v, want %v", name, got, wantBg)
			}
			if colorNear(wantBg, th.Window, 6) {
				t.Errorf("%s: tint %v hardly differs from the window %v", name, wantBg, th.Window)
			}
			// The icon is drawn in the kind's colour.
			if !hasColor(fb, b.icon.WindowRect(), c, 40) {
				t.Errorf("%s: icon has no pixel near %v", name, c)
			}
			// Under the banner is the window again.
			if got := bannerPixel(fb, 200, int(br.H)+5); !colorNear(got, th.Window, 2) {
				t.Errorf("%s: below the banner %v, want the window %v", name, got, th.Window)
			}
			snapshot(t, r, "banner-"+strings.ReplaceAll(name, "/", "-"))

			// Right to left: everything on the other side, the edge on
			// the right, the icon not flipped.
			ltr := map[string]gfx.Rect{"icon": b.icon.WindowRect(), "close": b.closeBtn.WindowRect(),
				"act": bannerButton(b, "Act").WindowRect()}
			r.SetDirection(DirRTL)
			fb = frameOf(r, host)
			rtl := map[string]gfx.Rect{"icon": b.icon.WindowRect(), "close": b.closeBtn.WindowRect(),
				"act": bannerButton(b, "Act").WindowRect()}
			for part, lr := range ltr {
				if want := mirrorX(lr, 360); rtl[part] != want {
					t.Errorf("%s rtl %s at %+v, want %+v", name, part, rtl[part], want)
				}
			}
			if got := bannerPixel(fb, 358, mid); !colorNear(got, c, 2) {
				t.Errorf("%s rtl: edge %v, want %v", name, got, c)
			}
			if got := bannerPixel(fb, 1, mid); !colorNear(got, wantBg, 2) {
				t.Errorf("%s rtl: left end %v, want the background %v", name, got, wantBg)
			}
			ir := b.icon.WindowRect()
			if lo, hi := inkX(fb, ir, wantBg); lo < 0 || hi < 0 {
				t.Errorf("%s rtl: no icon drawn in %+v", name, ir)
			}
			snapshot(t, r, "banner-rtl-"+strings.ReplaceAll(name, "/", "-"))
		}
	}
}

// Flex.Background, if set, replaces the tint; the edge keeps the
// kind's colour.
func TestBannerBackground(t *testing.T) {
	b := NewBanner(BannerWarning, "Message")
	b.Background = gfx.RGB(0x20, 0x60, 0xa0)
	host := newTestHost(360, 80)
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(Column(b, Grow(box(10, 10), 1)).WithGap(0))
	c := b.color(r.Theme())
	fb := frameOf(r, host)
	mid := int(b.WindowRect().H / 2)
	if got := bannerPixel(fb, bannerEdge+3, mid); !colorNear(got, b.Background, 2) {
		t.Errorf("background %v, want Flex.Background %v", got, b.Background)
	}
	if got := bannerPixel(fb, 1, mid); !colorNear(got, c, 2) {
		t.Errorf("edge %v, want the kind's %v", got, c)
	}
}

// hasColor reports whether r holds a pixel within tol of c.
func hasColor(fb *gfx.Surface, r gfx.Rect, c gfx.Color, tol int) bool {
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if colorNear(bannerPixel(fb, x, y), c, tol) {
				return true
			}
		}
	}
	return false
}

// The icon of a right-to-left banner is the same picture, not flipped.
func TestBannerIconNotMirrored(t *testing.T) {
	b := NewBanner(BannerInfo, "x")
	host := newTestHost(200, 60)
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(Column(b))
	fb := frameOf(r, host)
	ir := b.icon.WindowRect()
	a := crop(fb, ir)
	r.SetDirection(DirRTL)
	fb = frameOf(r, host)
	got := crop(fb, b.icon.WindowRect())
	if n, first := pixelDiff(a, got, 8); n > 0 {
		t.Errorf("rtl icon differs in %d pixels, first at %s", n, first)
	}
}

func crop(fb *gfx.Surface, r gfx.Rect) *gfx.Surface {
	out := gfx.NewSurface(int(r.W), int(r.H))
	for y := 0; y < out.H; y++ {
		copy(out.Pix[y*out.Stride:y*out.Stride+out.W*4], fb.Pix[(int(r.Y)+y)*fb.Stride+int(r.X)*4:])
	}
	return out
}

func pixelDiff(a, b *gfx.Surface, tol int) (n int, first string) {
	for y := 0; y < a.H; y++ {
		for x := 0; x < a.W; x++ {
			if !colorNear(bannerPixel(a, x, y), bannerPixel(b, x, y), tol) {
				if n == 0 {
					first = fmt.Sprintf("(%d,%d)", x, y)
				}
				n++
			}
		}
	}
	return
}
