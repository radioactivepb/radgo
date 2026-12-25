package terminal

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// clearPicture is a command that sends a transparent picture.
func clearPicture(id, w, h int) string {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	z.Write(make([]byte, 4*w*h))
	z.Close()
	return fmt.Sprintf("\x1b_Gq=2,a=t,f=32,o=z,s=%d,v=%d,i=%d;%s\x1b\\", w, h, id, base64.StdEncoding.EncodeToString(b.Bytes()))
}

// settle draws frames until all pictures are decoded and their copies made.
func settle(t *testing.T, c *core, h *widgettest.Harness) {
	t.Helper()
	for end := time.Now().Add(time.Minute); c.scr.Waiting() || c.pics.jobs > 0; time.Sleep(time.Millisecond) {
		h.Frame()
		copiesHeld(t, c)
		if time.Now().After(end) {
			t.Fatal("the pictures are not ready")
		}
	}
	h.Frame()
}

// copiesHeld counts the bytes of all copies that can be reached, and checks
// them against the limit and the widget's own count.
func copiesHeld(t testing.TB, c *core) (held int64) {
	t.Helper()
	seen := map[*gfx.Surface]bool{nil: true}
	add := func(p *picture) {
		if p != nil && !p.started && !seen[p.s] {
			seen[p.s] = true
			held += int64(len(p.s.Pix))
		}
	}
	for _, p := range c.pics.cached {
		add(p)
	}
	for _, s := range c.pics.places {
		add(s.pic)
	}
	for _, v := range c.pics.views {
		add(v.pic)
	}
	if held > maxPictureBytes {
		t.Errorf("%d MiB of copies, want at most %d", held>>20, maxPictureBytes>>20)
	}
	if held > c.pics.held {
		t.Errorf("%d bytes of copies, counted as %d", held, c.pics.held)
	}
	return held
}

// TestPictureCopiesBounded shows one picture in many sizes and many parts of
// it, at once and one after the other, on the grid and as placeholders.
func TestPictureCopiesBounded(t *testing.T) {
	const n = 100
	last := func(c *core) string { return fmt.Sprintf("\x1b[%d;%dH", c.rows, c.cols) }
	for name, out := range map[string]func(c *core) (first string, then []string){
		"sizes": func(c *core) (string, []string) {
			var then []string
			for i := range n {
				then = append(then, fmt.Sprintf("%s\x1b_Gq=2,a=p,i=1,C=1,c=1000,r=%d\x1b\\", last(c), 1000-i))
			}
			return clearPicture(1, 1024, 1024), then
		},
		"parts": func(c *core) (string, []string) {
			var then []string
			for i := range n {
				then = append(then, fmt.Sprintf("%s\x1b_Gq=2,a=p,i=1,C=1,c=1000,r=1000,h=%d\x1b\\", last(c), 1024-i))
			}
			return clearPicture(1, 1024, 1024), then
		},
		"small": func(c *core) (string, []string) {
			var then []string
			for i := range 3 * n {
				then = append(then, fmt.Sprintf("%s\x1b_Gq=2,a=p,i=1,C=1,c=%d,r=%d\x1b\\", last(c), 25-i/100, 100-i%100))
			}
			return clearPicture(1, 256, 256), then
		},
		"placeholders": func(c *core) (string, []string) {
			var b strings.Builder
			b.WriteString(clearPicture(1, 1024, 1024))
			for i := range n {
				fmt.Fprintf(&b, "\x1b_Gq=2,a=p,U=1,i=1,p=%d,c=297,r=297,h=%d\x1b\\", i+1, 1024-i)
			}
			var then []string
			for i := range n {
				then = append(then, fmt.Sprintf("\x1b[38;5;1m\x1b[58:5:%dm\U0010EEEE\u0305\u0305", i+1))
			}
			return b.String(), then
		},
	} {
		for _, once := range []bool{true, false} {
			t.Run(fmt.Sprint(name, " at once ", once), func(t *testing.T) {
				g, h := pictureRig(t, widget.Dark)
				c := g.c
				first, then := out(c)
				c.write([]byte(first))
				settle(t, c, h)
				if once {
					then = []string{strings.Join(then, "")}
				}
				for _, s := range then {
					c.write([]byte(s))
					copiesHeld(t, c)
				}
				settle(t, c, h)
				if held := copiesHeld(t, c); held == 0 {
					t.Error("no picture is drawn")
				}
				// A canvas painted once makes all copies now.
				c.syncPictures(true)
				for i := range c.rows {
					c.picturesKey(c.firstShown() + int64(i))
				}
				copiesHeld(t, c)
				c.dropPictures()
				if c.pics.held != 0 {
					t.Errorf("%d bytes are counted without copies", c.pics.held)
				}
			})
		}
	}
}

// TestPictureOldCopiesGo fills the limit with copies, shows others instead,
// and checks that they are drawn: those out of view make room.
func TestPictureOldCopiesGo(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	red, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}
	show := func(m color.NRGBA) {
		c.write([]byte("\x1b_Gq=2,a=d,d=A\x1b\\" + kitty(filled(1024, 1024, color.NRGBA{A: 100}), "a=t,i=1")))
		settle(t, c, h)
		for i := range 40 {
			c.write(fmt.Appendf(nil, "\x1b[%d;%dH\x1b_Gq=2,a=p,i=1,C=1,c=1000,r=1000,h=%d\x1b\\", c.rows, c.cols, 1024-i))
		}
		c.write([]byte("\x1b[1;1H" + kitty(filled(8, 8, m), "a=T,C=1,i=2")))
		settle(t, c, h)
		if held := copiesHeld(t, c); held < maxPictureBytes*3/4 {
			t.Errorf("only %d MiB of copies are used", held>>20)
		}
		if got := g.at(h.Image(), 0, 0, 0, 0); got != m {
			t.Errorf("the topmost picture is %v, want %v", got, m)
		}
	}
	show(red)
	show(green)
}

// TestPictureWork checks that a copy takes work in proportion to the pixels
// of the picture and of the copy, whatever their shapes, and that making it
// takes the steps that are counted.
func TestPictureWork(t *testing.T) {
	sides := []int{1, 2, 17, 1000, 10000, 1 << 20}
	for _, sw := range sides[:5] {
		for _, sh := range sides[:5] {
			for _, w := range sides {
				for _, h := range sides {
					from, to := image.Pt(sw, sh), image.Pt(w, h)
					got, most := pictureWork(from, to), 3*(int64(sw)*int64(sh)+int64(w)*int64(h))+maxPictureNow
					if got <= 0 || got > most {
						t.Errorf("%v to %v: %d pixels, want 1 to %d", from, to, got, most)
					}
				}
			}
		}
	}
	// What gfx.Resize would read to do this at once.
	steps, n := resizeSteps(image.Pt(10000, 1), image.Pt(1, 17000))
	if n != 2 || steps[0] != image.Pt(1, 1) || steps[1] != image.Pt(1, 17000) {
		t.Errorf("steps %v", steps[:n])
	}
}

// TestPictureSteps checks that a picture made narrower and taller in two
// steps looks as it does in one.
func TestPictureSteps(t *testing.T) {
	m := gradient(300, 40, 90, 200)
	pix := image.NewRGBA(m.Rect)
	for y := range 40 {
		for x := range 300 {
			c := m.NRGBAAt(x, y)
			c.B = uint8(x * y)
			pix.Set(x, y, c)
		}
	}
	for _, z := range []image.Point{{70, 90}, {1, 4000}, {299, 3600}, {150, 8000}} {
		p := &picture{key: pictureKey{src: pix.Rect, w: z.X, h: z.Y}}
		p.make(pix)
		want := gfx.Resize(surfaceOf(pix, pix.Rect), z.X, z.Y, gfx.ResampleArea)
		if p.s.W != want.W || p.s.H != want.H {
			t.Fatalf("%v: the copy is %d by %d", z, p.s.W, p.s.H)
		}
		for i, v := range want.Pix {
			if d := int(v) - int(p.s.Pix[i]); d < -1 || d > 1 {
				t.Fatalf("%v: byte %d is %d, want %d", z, i, p.s.Pix[i], v)
			}
		}
	}
}

// TestPictureWaitBounded checks that a canvas painted once does not wait for
// any number of copies.
func TestPictureWaitBounded(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	c.write([]byte(clearPicture(1, 2000, 2000)))
	settle(t, c, h)
	var b strings.Builder
	for i := range 300 {
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b_Gq=2,a=p,i=1,C=1,c=1,r=1,h=%d\x1b\\", 1+i/c.cols, 1+i%c.cols, 2000-i)
	}
	c.write([]byte(b.String()))
	c.syncPictures(true)
	if n := len(c.pics.views); c.pics.work > maxPictureWait || n < 50 || n == 300 {
		t.Errorf("%d pixels worked on for %d pictures", c.pics.work, n)
	}
	settle(t, c, h)
}
