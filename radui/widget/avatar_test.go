package widget

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestAvatarInitials(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Ada Lovelace", "AL"},
		{"ada", "A"},
		{"  grace   brewster murray hopper ", "GH"},
		{"Jean-Luc Picard", "JP"},
		{"(Ada) Lovelace", "AL"},
		{"@ada", "A"},
		{"émile zola", "ÉZ"},
		{"e\u0301mile", "E\u0301"},
		{"👩\u200d💻 dev", "D"}, // emoji are not letters
		{"", ""},
		{"-- !!", ""},
		{"42 Club", "4C"},
		{"a" + strings.Repeat("\u0301", 100), "A"},
	} {
		if got := Initials(c.in); got != c.want {
			t.Errorf("Initials(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func FuzzAvatarInitials(f *testing.F) {
	for _, s := range []string{"Ada Lovelace", "e\u0301mile", "", "\xff\xfe x", "a" + strings.Repeat("\u0301", 500)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got := Initials(name)
		// Two initials of at most maxInitialBytes each, and ToUpper can
		// grow a rune to at most 3 bytes per input byte.
		if len(got) > 2*3*maxInitialBytes {
			t.Errorf("Initials(%q) = %d bytes", name, len(got))
		}
	})
}

func TestAvatarColorStable(t *testing.T) {
	if avatarColor("Ada Lovelace") != avatarColor("Ada Lovelace") {
		t.Error("colour differs for one name")
	}
	seen := map[gfx.Color]bool{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		seen[avatarColor(n)] = true
	}
	if len(seen) < 3 {
		t.Errorf("only %d colours for 12 names", len(seen))
	}
}

// avatarSolid returns a w by h image of one colour.
func avatarSolid(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

func TestAvatarPaint(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		a := NewAvatar("Ada Lovelace")
		a.Size = 40
		a.Status = AvatarOnline
		r, h := segmentedRoot(t, a, rtl)
		th := r.theme
		if s := MeasureChild(a, Constraints{MaxW: Inf, MaxH: Inf}); s != (Size{40, 40}) {
			t.Errorf("measure %+v", s)
		}
		fb := frameOf(r, h)
		if !rtl {
			snapshot(t, r, "avatar")
		}
		o := a.WindowRect()
		c := a.circle()
		cx, cy := o.X+c.X+c.W/2, o.Y+c.Y+c.H/2
		bg := avatarColor("Ada Lovelace")
		// Left of the centre, between the letters' ink and the edge.
		if got := pixelAt(fb, o.X+c.X+4, cy); colorDist(got, bg) > 8 {
			t.Errorf("rtl %v: circle %v, want %v", rtl, got, bg)
		}
		// The corner of the square, outside the circle, is the window.
		if got := pixelAt(fb, o.X+c.X+1, o.Y+c.Y+1); colorDist(got, th.Window) > 8 {
			t.Errorf("rtl %v: corner %v, want window", rtl, got)
		}
		// The status dot sits at the bottom end corner.
		d := a.dotRect()
		dx, dy := o.X+d.X+d.W/2, o.Y+d.Y+d.H/2
		if got := pixelAt(fb, dx, dy); colorDist(got, th.Success) > 8 {
			t.Errorf("rtl %v: dot %v, want success %v", rtl, got, th.Success)
		}
		if (dx > cx) == rtl || dy <= cy {
			t.Errorf("rtl %v: dot at %v,%v, centre %v,%v", rtl, dx, dy, cx, cy)
		}

		// An image replaces the initials, cropped to the circle and
		// scaled down once.
		red := color.RGBA{220, 30, 30, 255}
		a.SetImage(avatarSolid(400, 200, red))
		if !a.HasImage() {
			t.Fatal("HasImage false")
		}
		fb = frameOf(r, h)
		if got := pixelAt(fb, o.X+c.X+4, cy); colorDist(got, gfx.RGB(220, 30, 30)) > 8 {
			t.Errorf("rtl %v: image pixel %v", rtl, got)
		}
		if got := pixelAt(fb, o.X+c.X+1, o.Y+c.Y+1); colorDist(got, th.Window) > 8 {
			t.Errorf("rtl %v: image corner %v, want window", rtl, got)
		}
		if a.scaled == nil || a.scaled.H != 40 || a.scaled.W != 80 {
			t.Errorf("rtl %v: scaled %v", rtl, a.scaled)
		}
		a.SetImage(nil)
		if a.HasImage() || a.scaled != nil {
			t.Error("SetImage(nil) kept the image")
		}
		a.SetImage(image.NewRGBA(image.Rectangle{}))
		if a.HasImage() {
			t.Error("an empty image counts as an image")
		}
		frameOf(r, h) // paints without one
	}
}

func TestAvatarShrinks(t *testing.T) {
	a := NewAvatar("Zed")
	a.Size = 64
	r, h := newTestRoot(t, 100, 100, Column(WithSize(a, 0, 30)))
	frameOf(r, h)
	if c := a.circle(); c.W != 30 || c.H != 30 || c.Y != 0 || c.X != (a.rect.W-30)/2 {
		t.Errorf("circle %+v in %+v", c, a.rect)
	}
	var zero Avatar
	r2, h2 := newTestRoot(t, 100, 100, Column(Row(&zero).WithAlign(AlignStart)))
	frameOf(r2, h2)
	if zero.circle().W != DefaultAvatarSize {
		t.Errorf("zero avatar %+v", zero.circle())
	}
}

func TestAvatarAccess(t *testing.T) {
	a := NewAvatar("Ada Lovelace")
	a.Status = AvatarAway
	b := NewAvatar("Bob")
	b.SetLabel("Bob's profile picture")
	r, _ := newTestRoot(t, 200, 60, Row(a, b))
	tree := r.AccessTree("w")
	n := find(tree, a11y.RoleImage, "Ada Lovelace")
	if n == nil || n.Description != "Away" {
		t.Errorf("avatar node:\n%s", dump(tree))
	}
	if find(tree, a11y.RoleImage, "Bob's profile picture") == nil {
		t.Errorf("label not used:\n%s", dump(tree))
	}
	r.SetStrings(Strings{StatusAway: "Abwesend"})
	tree = r.AccessTree("w")
	if n := find(tree, a11y.RoleImage, "Ada Lovelace"); n == nil || n.Description != "Abwesend" {
		t.Errorf("translated status:\n%s", dump(tree))
	}
	if r.Focus() == nil {
		press(r, window.KeyTab, 0)
	}
	if r.Focus() != nil {
		t.Errorf("an avatar took the focus: %T", r.Focus())
	}
}
