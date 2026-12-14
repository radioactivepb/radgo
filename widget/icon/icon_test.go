package icon_test

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/widget"
	"git.radon.win/radon/radui-go/widget/icon"
)

// TestIconsDraw checks that every icon draws inside its square and
// covers a sensible share of it, at the sizes apps use.
func TestIconsDraw(t *testing.T) {
	names := icon.Names()
	if len(names) < 40 {
		t.Fatalf("only %d icons", len(names))
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Errorf("duplicate name %q", n)
		}
		seen[n] = true
		ic, ok := icon.Lookup(n)
		if !ok {
			t.Fatalf("Lookup(%q) failed", n)
		}
		for _, size := range []int{16, 24, 48} {
			pad := 4
			s := gfx.NewSurface(size+2*pad, size+2*pad)
			p := &widget.Painter{Canvas: s, Scale: 1}
			ic(p, gfx.Rect{X: float64(pad), Y: float64(pad), W: float64(size), H: float64(size)}, gfx.RGB(0, 0, 0))
			inside, outside := 0, 0
			for y := 0; y < s.H; y++ {
				for x := 0; x < s.W; x++ {
					if s.Pix[y*s.Stride+x*4+3] < 128 {
						continue
					}
					if x >= pad-1 && y >= pad-1 && x <= pad+size && y <= pad+size {
						inside++
					} else {
						outside++
					}
				}
			}
			if outside > 0 {
				t.Errorf("%s at %d: %d pixels outside the square", n, size, outside)
			}
			if frac := float64(inside) / float64(size*size); frac < 0.03 || frac > 0.6 {
				t.Errorf("%s at %d: covers %.2f of the square", n, size, frac)
			}
		}
	}
	if _, ok := icon.Lookup("nope"); ok {
		t.Error("Lookup of an unknown name succeeded")
	}
}

// TestIconSheet writes every icon at three sizes to $RADUI_SNAP/icons.png.
func TestIconSheet(t *testing.T) {
	dir := os.Getenv("RADUI_SNAP")
	if dir == "" {
		t.Skip("RADUI_SNAP not set")
	}
	names := icon.Names()
	const cell = 64
	cols := 8
	rows := (len(names) + cols - 1) / cols
	s := gfx.NewSurface(cols*cell*2, rows*cell)
	s.Clear(gfx.RGB(255, 255, 255))
	p := &widget.Painter{Canvas: s, Scale: 1}
	for i, n := range names {
		ic, _ := icon.Lookup(n)
		x, y := float64(i%cols*cell*2), float64(i/cols*cell)
		ic(p, gfx.Rect{X: x + 4, Y: y + 4, W: 16, H: 16}, gfx.RGB(0, 0, 0))
		ic(p, gfx.Rect{X: x + 24, Y: y + 4, W: 24, H: 24}, gfx.RGB(0, 0, 0))
		ic(p, gfx.Rect{X: x + 56, Y: y + 4, W: 48, H: 48}, gfx.RGB(30, 90, 200))
	}
	f, err := os.Create(filepath.Join(dir, "icons.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, s); err != nil {
		t.Fatal(err)
	}
}

// The directional icons are listed, and left to right (a Painter made
// by hand) draw their left-to-right picture: Back is ChevronLeft and
// Undo the arrow turning back left, as before #27.
func TestDirectionalIcons(t *testing.T) {
	draw := func(ic widget.Icon) *gfx.Surface {
		s := gfx.NewSurface(24, 24)
		ic(&widget.Painter{Canvas: s, Scale: 1}, gfx.Rect{W: 24, H: 24}, gfx.RGB(0, 0, 0))
		return s
	}
	same := func(a, b *gfx.Surface) bool { return string(a.Pix) == string(b.Pix) }
	for _, c := range []struct {
		name     string
		ic, want widget.Icon
	}{
		{"back", icon.Back, icon.ChevronLeft},
		{"forward", icon.Forward, icon.ChevronRight},
	} {
		if !same(draw(c.ic), draw(c.want)) {
			t.Errorf("%s does not draw its left-to-right picture", c.name)
		}
		if ic, ok := icon.Lookup(c.name); !ok || !same(draw(ic), draw(c.want)) {
			t.Errorf("Lookup(%q) = %v", c.name, ok)
		}
	}
	if same(draw(icon.Undo), draw(icon.Redo)) {
		t.Error("Undo and Redo draw the same")
	}
}
