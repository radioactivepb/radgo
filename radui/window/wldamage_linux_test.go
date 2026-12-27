package window

import (
	"image"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// kwin527 returns the pixels KWin 5.27 uploads for damage from lo to hi, and
// the logical units it keeps in between: mapFromBuffer rounds outwards, then
// QMatrix4x4::mapRect(QRect) rounds start and length each on its own.
func kwin527(lo, hi, buf, size int) (from, to int) {
	scale := float32(float64(buf) / float64(size))
	inv := 1 / scale
	a := math.Floor(float64(lo) * float64(inv))
	b := min(math.Ceil(float64(lo)*float64(inv)+float64(hi-lo)*float64(inv)), float64(size))
	return kwin527Pixels(int(a), int(b), scale)
}

func kwin527Pixels(a, b int, scale float32) (from, to int) {
	round := func(v float32) int { return int(math.Floor(float64(v) + 0.5)) }
	from = round(float32(a) * scale)
	return from, from + round(float32(b-a)*scale)
}

// TestDamageSpan plays KWin 5.27's rounding: what it uploads must hold the
// damage and stay inside the buffer (#676).
func TestDamageSpan(t *testing.T) {
	broken := 0
	for _, s120 := range []int{121, 126, 132, 138, 144, 150, 160, 165, 170, 180, 190, 200, 210, 220, 225, 264, 270, 300, 330, 420} {
		for _, size := range []int{33, 300, 719, 720, 853, 961, 1080, 1281, 2048, 3413} {
			buf := scaled(size, float64(s120)/120)
			scale := float32(float64(buf) / float64(size))
			widest := 0
			for p := 0; p < buf; p++ {
				if _, to := kwin527(p, buf, buf, size); to > buf {
					broken++
				}
				// p as a start, to the end and one pixel long.
				for _, end := range []int{buf, p + 1} {
					lo, hi := damageSpan(p, end, buf, size)
					widest = max(widest, p-lo, hi-end)
					if lo < 0 || lo > p || hi < end || hi > buf {
						t.Fatalf("scale %d/120, size %d: %d to %d became %d to %d", s120, size, p, end, lo, hi)
					}
					if from, to := kwin527(lo, hi, buf, size); from > p || to < end || to > buf {
						t.Fatalf("scale %d/120, buffer %d: damage %d to %d, sent as %d to %d, uploads %d to %d",
							s120, buf, p, end, lo, hi, from, to)
					}
				}
				// p as an end, where another rectangle's rest begins.
				_, hi := damageSpan(0, p+1, buf, size)
				unit := min(int(math.Ceil(float64(hi)*float64(1/scale))), size)
				if _, to := kwin527Pixels(unit, size, scale); to > buf {
					t.Fatalf("scale %d/120, buffer %d: the rest after %d uploads to %d", s120, buf, hi, to)
				}
			}
			if widest > 8 {
				t.Errorf("scale %d/120, buffer %d: damage grew by %d pixels", s120, buf, widest)
			}
		}
	}
	if broken == 0 {
		t.Error("the plain damage never left the buffer, so this test proves nothing")
	}
	if lo, hi := damageSpan(3, 7, 100, 100); lo != 3 || hi != 7 {
		t.Errorf("at a whole scale damage became %d to %d", lo, hi)
	}
}

// TestFractionalDamageAtTheEdge presents the lower right part of a window at
// 125% and looks at the damage that is sent, with our own title bar and its
// margins, and without (#676).
func TestFractionalDamageAtTheEdge(t *testing.T) {
	for _, server := range []bool{false, true} {
		f := newRenderFixture(t, renderWlOptions{fractional: true, serverDeco: server}, Options{Width: 104, Height: 84})
		f.r.opening = true // the CPU draws
		f.setScale(1.25)
		f.cpu()
		f.cpu()
		_, _, _, _, bw, bh := f.ww.bufferLayout()
		m, title := f.ww.marginW(), f.ww.titleH()
		if server != (m == 0 && title == 0) {
			t.Fatalf("server's title bar %v, margin %d, title bar %d", server, m, title)
		}
		sw, sh := f.w.width+2*m, f.w.height+2*m+title
		_, n := f.damages(0)
		if sw%4 != 0 || sh%4 != 0 {
			t.Fatalf("a surface of %dx%d has no edge on half a pixel at 125%%", sw, sh)
		}
		for d := range 8 {
			part := gfx.Rect{X: float64(40 + d), Y: float64(30 + d), W: 200, H: 200}
			f.w.Framebuffer().Clear(gfx.RGB(9, 8, 7))
			if err := f.w.PresentDamage(part); err != nil {
				t.Fatal(err)
			}
			f.events()
			var got []image.Rectangle
			got, n = f.damages(n)
			if len(got) != 1 {
				t.Fatalf("damage %v", got)
			}
			r := got[0]
			want := deviceRects([]gfx.Rect{part}, 1.25, image.Rect(0, 0, bw, bh))[0].Min.Add(f.at())
			if r.Min.X > want.X || r.Min.Y > want.Y || want.X-r.Min.X > 2 || want.Y-r.Min.Y > 2 {
				t.Errorf("%v: damage starts at %v, want %v or 2 pixels before", part, r.Min, want)
			}
			// What KWin uploads when the damage goes to the buffer's end.
			if _, to := kwin527(r.Min.X, bw, bw, sw); to > bw {
				t.Errorf("%v: damage from x %d of %d ends at %d", part, r.Min.X, bw, to)
			}
			if _, to := kwin527(r.Min.Y, bh, bh, sh); to > bh {
				t.Errorf("%v: damage from y %d of %d ends at %d", part, r.Min.Y, bh, to)
			}
		}
	}
}

// at is where the content starts in the buffer.
func (f *renderFixture) at() image.Point {
	_, _, m, t := f.ww.layout()
	return image.Pt(m, m+t)
}
