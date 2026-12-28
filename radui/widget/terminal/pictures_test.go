package terminal

import (
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"io"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/pdfcanvas"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// kitty is a command of kitty's graphics protocol that sends m, with the
// control data ctl.
func kitty(m *image.NRGBA, ctl string) string {
	return fmt.Sprintf("\x1b_Gq=2,f=32,s=%d,v=%d,%s;%s\x1b\\", m.Rect.Dx(), m.Rect.Dy(), ctl,
		base64.StdEncoding.EncodeToString(m.Pix))
}

// filled is a picture of one colour.
func filled(w, h int, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return m
}

// gradient is a picture no two rows or columns of which are the same.
func gradient(w, h int, blue, alpha uint8) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), blue, alpha})
		}
	}
	return m
}

// placeholders is the text that shows the virtual placement of image id on
// cols by rows cells.
func placeholders(id, cols, rows int) string {
	marks := []rune{0x305, 0x30D, 0x30E, 0x310, 0x312, 0x33D, 0x33E, 0x33F}
	var b strings.Builder
	fmt.Fprintf(&b, "\x1b[38;5;%dm", id)
	for y := range rows {
		for x := range cols {
			b.WriteRune(0x10EEEE)
			b.WriteRune(marks[y])
			b.WriteRune(marks[x])
		}
		if y < rows-1 {
			fmt.Fprintf(&b, "\n\x1b[%dD", cols)
		}
	}
	b.WriteString("\x1b[39m")
	return b.String()
}

// TestPicturesRelative shows pictures placed relative to others, whole and
// partly beside the grid, and has them go along with the placeholders of the
// one they belong to.
func TestPicturesRelative(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	cw, ch := c.cellPx[0], c.cellPx[1]
	m := gradient(3*cw, 2*ch, 90, 255)
	check := func(name string, col, row int) {
		t.Helper()
		h.Frame()
		s := h.Image()
		for y := range 2 * ch {
			for x := max(-col*cw, 0); x < 3*cw; x++ {
				if got, want := g.at(s, col, row, x, y), m.NRGBAAt(x, y); got != want {
					t.Fatalf("%s: pixel %d,%d is %v, want %v", name, x, y, got, want)
				}
			}
		}
	}
	red := filled(cw, ch, color.NRGBA{255, 0, 0, 255})
	send(t, h.Frame, c, "\x1b[2;3H"+kitty(red, "a=T,i=1,c=5,r=3,C=1")+kitty(m, "a=T,i=2,P=1,H=1,V=1"))
	check("inside", 3, 2)
	send(t, h.Frame, c, "\x1b[1;1H\x1b[2L")
	check("moved down", 3, 4)
	send(t, h.Frame, c, "\x1b[2J\x1b[6;1H"+kitty(red, "a=T,U=1,i=7,c=3,r=2")+kitty(m, "a=T,i=2,P=7,H=-1,V=-3")+placeholders(7, 3, 2))
	check("relative to placeholders", -1, 2)
	send(t, h.Frame, c, "\x1b[2J\x1b[4;6H"+placeholders(7, 3, 2))
	check("placeholders elsewhere", 4, 0)
}

// randomPicture is a program's command that shows, moves, changes or takes
// away a picture.
func randomPicture(rng *rand.Rand, cols, rows int) string {
	n := rng.IntN
	id := 1 + n(5)
	m := gradient(1+n(90), 1+n(70), uint8(n(256)), []uint8{255, 255, 120}[n(3)])
	z := []int{0, 0, 1, -1, -2, -1 << 30, -1<<30 - 1}[n(7)]
	at := fmt.Sprintf("\x1b[%d;%dH", 1+n(rows), 1+n(cols))
	switch n(14) {
	case 12, 13:
		return fmt.Sprintf("\x1b_Gq=2,a=p,i=%d,p=%d,z=%d,P=%d,H=%d,V=%d\x1b\\", id, 1+n(3), z, 1+n(5), n(9)-4, n(7)-3)
	case 0:
		return fmt.Sprintf("\x1b_Gq=2,a=d,d=%c,i=%d\x1b\\", "aAiI"[n(4)], id)
	case 1:
		return fmt.Sprintf("%s\x1b_Gq=2,a=p,i=%d,p=%d,z=%d,X=%d,Y=%d\x1b\\", at, id, n(3), z, n(6), n(12))
	case 2:
		return fmt.Sprintf("%s\x1b_Gq=2,a=p,i=%d,x=%d,y=%d,w=%d,h=%d,c=%d\x1b\\", at, id, n(20), n(20), 1+n(60), 1+n(40), 1+n(12))
	case 3, 4:
		w, h := 1+n(8), 1+n(5)
		return kitty(m, fmt.Sprintf("a=T,U=1,i=%d,c=%d,r=%d", id, w, h)) + at + placeholders(id, w, h)
	case 5:
		return at + "\x1bPq#1;2;90;20;10#1!40~-!30N-\x1b\\"
	case 6:
		return kitty(gradient(20, 10, 200, 255), fmt.Sprintf("a=f,i=%d,r=1", id)) // changes the frame shown
	case 7:
		return at + kitty(m, fmt.Sprintf("a=T,i=%d,c=%d,r=%d,z=%d", id, 1+n(12), 1+n(6), z))
	}
	return at + kitty(m, fmt.Sprintf("a=T,i=%d,z=%d,C=%d", id, z, n(2)))
}

// pictureRig is a grid of the given size in cells, with 1 device pixel to
// the logical one.
func pictureRig(t testing.TB, scheme widget.Scheme) (*gridW, *widgettest.Harness) {
	g := newGridW(&Options{Pictures: PicturesShown})
	h := harness(t, g, 420, 260, scheme)
	return g, h
}

// send writes out to the screen and waits until all of it has arrived: a
// picture that takes more than 2 ms to decode, as any can on a busy
// machine, holds up what follows it until another goroutine is done.
func send(t testing.TB, frame func(), c *core, out string) {
	t.Helper()
	c.write([]byte(out))
	for end := time.Now().Add(time.Minute); c.scr.Waiting(); frame() {
		if time.Now().After(end) {
			t.Fatal("a picture does not arrive")
		}
		time.Sleep(time.Millisecond)
	}
}

// at returns the colour shown at a pixel of a cell.
func (g *gridW) at(s *image.RGBA, col, row, x, y int) color.NRGBA {
	x += int(pad) + col*g.c.cellPx[0]
	y += int(pad) + row*g.c.cellPx[1]
	return color.NRGBA(s.RGBAAt(x, y))
}

// TestPicturesShown shows pictures of all three protocols, and as
// placeholders, and compares their pixels with what the programs sent.
func TestPicturesShown(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	cw, ch := c.cellPx[0], c.cellPx[1]
	m := gradient(3*cw, 2*ch, 90, 255)
	send(t, h.Frame, c, "\x1b[2;3H"+kitty(m, "a=T,i=1"))
	send(t, h.Frame, c, "\x1b[5;1H\x1bP9;1q#1;2;100;0;0#1!20~\x1b\\")
	send(t, h.Frame, c, "\x1b[6;1H"+kitty(m, "a=T,U=1,i=7,c=3,r=2")+placeholders(7, 3, 2))
	h.Frame()
	s := h.Image()
	for y := range 2 * ch {
		for x := range 3 * cw {
			want := m.NRGBAAt(x, y)
			if got := g.at(s, 2, 1, x, y); got != want {
				t.Fatalf("kitty: pixel %d,%d is %v, want %v", x, y, got, want)
			}
			if got := g.at(s, 0, 5, x, y); got != want {
				t.Fatalf("placeholders: pixel %d,%d is %v, want %v", x, y, got, want)
			}
		}
	}
	if got := g.at(s, 0, 4, 10, 3); got != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("sixel: %v", got)
	}
	bg := g.at(s, 20, 8, 0, 0)
	if got := g.at(s, 5, 1, 0, 0); got != bg {
		t.Errorf("beside the picture: %v, want %v", got, bg)
	}
}

// TestPicturesHidden checks that pictures are drawn unless the option says
// otherwise, and that programs are told so then.
func TestPicturesHidden(t *testing.T) {
	for _, m := range []PictureMode{PicturesDefault, PicturesHidden, PicturesShown} {
		g := newGridW(&Options{Pictures: m})
		h := harness(t, g, 420, 260, widget.Dark)
		send(t, h.Frame, g.c, "\x1b[2;3H"+kitty(gradient(40, 40, 90, 255), "a=T,i=1"))
		h.Frame()
		s := h.Image()
		if got, bg := g.at(s, 3, 1, 0, 5), g.at(s, 20, 8, 0, 0); (m != PicturesHidden) != (got != bg) {
			t.Errorf("mode %d: shows %v, the background is %v", m, got, bg)
		}
		var reply strings.Builder
		g = &gridW{}
		g.c = newCore(g, &g.Base, &Options{Pictures: m}, &vt.Options{OnReply: func(b []byte) { reply.Write(b) }})
		g.c.write([]byte("\x1b_Ga=q,i=1,f=24,s=1,v=1;AAAA\x1b\\"))
		if got := reply.String(); m.shows() != (got == "\x1b_Gi=1;OK\x1b\\") || !m.shows() && got != "" {
			t.Errorf("mode %d: a program that asks for pictures gets %q", m, got)
		}
	}
}

// TestPictureLayers checks what is above what: by z, cells' backgrounds and
// text, and the cursor above all.
func TestPictureLayers(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	c.showCursor = true
	g.Focus()
	red, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}
	blue := color.NRGBA{0, 0, 238, 255}
	mid := func(m color.NRGBA, z int) string {
		return kitty(filled(c.cellPx[0], c.cellPx[1], m), fmt.Sprintf("a=T,C=1,z=%d", z))
	}
	for i, tc := range []struct {
		out  string
		want color.NRGBA
	}{
		{mid(red, 0) + mid(green, 0), green},
		{mid(red, 2) + mid(green, 1), red},
		{"\x1b[48;2;0;0;238m \x1b[m\b" + mid(red, -1), red},
		{"\x1b[48;2;0;0;238m \x1b[m\b" + mid(red, -1<<30), red},
		{"\x1b[48;2;0;0;238m \x1b[m\b" + mid(red, -1<<30-1), blue},
		{" \b" + mid(red, -1<<30-1), red},
		{"\x1b[38;2;0;0;238m█\x1b[m\b" + mid(red, -1), blue},
		{"\x1b[38;2;0;0;238m█\x1b[m\b" + mid(red, 0), red},
	} {
		send(t, h.Frame, c, "\x1b[2J\x1b[3;4H"+tc.out+"\x1b[1;1H")
		h.Frame()
		if got := g.at(h.Image(), 3, 2, c.cellPx[0]/2, c.cellPx[1]/2); got != tc.want {
			t.Errorf("%d: %v, want %v", i, got, tc.want)
		}
	}
	send(t, h.Frame, c, "\x1b[2J\x1b[3;4H"+mid(red, 5))
	h.Frame()
	if got := g.at(h.Image(), 3, 2, c.cellPx[0]/2, c.cellPx[1]/2); got == red {
		t.Error("the picture hides the cursor")
	}
}

// TestPictureScroll scrolls a picture off at the top and back, by parts of
// a row too.
func TestPictureScroll(t *testing.T) {
	v := NewView(&Options{Pictures: PicturesShown})
	host := &bufHost{w: 300, h: 200, scale: 1, bufs: make([]*gfx.Surface, 2), keep: true}
	r := newDirtyRig(t, v, v.c, host, widget.Dark)
	c := v.c
	send(t, r.frame, c, strings.Repeat("line\r\n", 40)+kitty(gradient(120, 5*c.cellPx[1], 9, 255), "a=T")+strings.Repeat("\r\nafter", c.rows))
	r.frame()
	r.check("output")
	if n := len(c.pics.views); n != 0 {
		t.Fatalf("%d pictures in view, want none", n)
	}
	seen := false
	for i := range 60 {
		c.bar.SetOffset(c.bar.Offset() - 7)
		r.frame()
		r.check(fmt.Sprint("scroll ", i))
		seen = seen || len(c.pics.views) == 1
	}
	if !seen {
		t.Error("the picture never came into view")
	}
}

// TestPictureLater checks that a large picture is prepared by another
// goroutine, that the frame before stays until then, and that a canvas
// painted once has it at once.
func TestPictureLater(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	red, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}
	show := func(m color.NRGBA) {
		c.write([]byte("\x1b[1;1H" + kitty(filled(1400, 1000, m), "a=T,C=1,i=1,p=1,c=10,r=5")))
	}
	wait := func(m color.NRGBA) {
		t.Helper()
		for i := 0; ; i++ {
			h.Frame()
			got := g.at(h.Image(), 5, 2, 0, 0)
			if got == m {
				return
			}
			if got == red && m == green && i < 5000 || got != green && m == red && i < 5000 {
				time.Sleep(time.Millisecond)
				continue
			}
			t.Fatalf("shows %v while waiting for %v", got, m)
		}
	}
	show(red)
	for c.scr.Waiting() { // another goroutine reads the command
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	if c.pics.jobs != 1 {
		t.Fatalf("%d jobs, want 1", c.pics.jobs)
	}
	wait(red)
	show(green)
	wait(green)
	show(red)
	for c.scr.Waiting() {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	w := pdf.NewWriter(io.Discard, nil)
	h.Root().Paint(pdfcanvas.NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil))
	if v := c.pics.views; len(v) != 1 || v[0].pic.s.Pix[2] != 255 {
		t.Error("a page is painted without the picture of now")
	}
	for ; c.pics.jobs > 0; h.Frame() {
		time.Sleep(time.Millisecond)
	}
}

// TestPictureAnimation checks that the frames of an animation follow each
// other without output, and that nothing runs once it has ended or left.
func TestPictureAnimation(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	red, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}
	send(t, h.Frame, c, kitty(filled(40, 40, red), "a=T,C=1,i=1")+
		kitty(filled(40, 40, green), "a=f,i=1,z=40")+
		"\x1b_Gq=2,a=a,i=1,r=1,z=40\x1b\\\x1b_Gq=2,a=a,i=1,s=3,v=1\x1b\\")
	seen := map[color.NRGBA]bool{}
	for i := 0; i < 200 && len(seen) < 2; i++ {
		seen[g.at(h.Image(), 1, 0, 0, 0)] = true
		time.Sleep(16 * time.Millisecond) // vt goes by the clock on the wall
		h.Advance(16 * time.Millisecond)
	}
	if !seen[red] || !seen[green] {
		t.Fatalf("shows %v, want both frames", seen)
	}
	if c.pics.stop == nil {
		t.Error("no timer for the next frame")
	}
	c.write([]byte("\x1b_Gq=2,a=d,d=A\x1b\\"))
	h.Frame()
	if c.pics.stop != nil {
		t.Error("a timer runs without an animation")
	}
}

// TestPictureAnimationPace checks that an animation that is slow to paint
// leaves time for the rest of the window.
func TestPictureAnimationPace(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	send(t, h.Frame, c, kitty(filled(40, 40, color.NRGBA{255, 0, 0, 255}), "a=T,C=1,i=1")+
		kitty(filled(40, 40, color.NRGBA{0, 255, 0, 255}), "a=f,i=1,z=20")+
		"\x1b_Gq=2,a=a,i=1,r=1,z=20\x1b\\\x1b_Gq=2,a=a,i=1,s=3,v=1\x1b\\")
	h.Frame()
	if c.pics.paint <= 0 && runtime.GOOS != "windows" { // its clock can stand still for 15 ms
		t.Fatal("the time a paint takes is not measured")
	}
	if c.pics.stop == nil {
		t.Fatal("no timer")
	}
	c.pics.stop()
	c.pics.stop, c.pics.paint = nil, time.Second
	c.syncFrames()
	gen := c.pics.gen
	h.Advance(1900 * time.Millisecond)
	if c.pics.gen != gen {
		t.Error("the next frame comes before twice the time of a paint")
	}
	h.Advance(200 * time.Millisecond)
	if c.pics.gen == gen {
		t.Error("the next frame does not come")
	}
}

// TestPicturesHalfARow checks the order of pictures with the same z, also as
// the view is scrolled by less than a row: the one sent first is below.
func TestPicturesHalfARow(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	red, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}
	last := c.rows
	send(t, h.Frame, c, kitty(filled(40, 40, red), "a=t,i=5")+kitty(filled(20, 40, green), "a=t,i=1")+
		strings.Repeat("\n", last+4)+fmt.Sprintf("\x1b[%d;1H\x1b_Gq=2,a=p,i=1,C=1\x1b\\\x1b[%d;1H\x1b_Gq=2,a=p,i=5,C=1\x1b\\", last-3, last-2))
	for _, frac := range []float64{0, 5} {
		if frac > 0 {
			c.setFollow(false)
			c.top, c.frac = vt.Pos{Line: c.scr.LastLine() - int64(c.rows) - 2}, frac // red starts at the last row
		}
		c.syncPictures(false)
		v := c.pics.views
		if len(v) != 2 || v[0].pic.key.pix.Value().Pix[0] != 255 {
			t.Errorf("scrolled by %v: %d pictures, want 2 with the red one below", frac, len(v))
		}
	}
}

// TestPictureBounds floods the screen with pictures that cover it, and
// checks that the topmost ones are painted and the copies stay bounded.
func TestPictureBounds(t *testing.T) {
	g, h := pictureRig(t, widget.Dark)
	c := g.c
	for alpha, most := range map[uint8]int{255: 1, 100: maxPictureArea + 1} {
		var top color.NRGBA
		for i := range 200 {
			top = color.NRGBA{uint8(i), 0, 0, alpha}
			send(t, h.Frame, c, "\x1b[1;1H"+kitty(filled(2, 2, top), "a=T,C=1,c=1000,r=1000"))
		}
		h.Frame()
		v := c.pics.views
		if len(v) == 0 || len(v) > most {
			t.Errorf("alpha %d: %d pictures painted, want at most %d", alpha, len(v), most)
			continue
		}
		if got := v[len(v)-1].pic.key.pix.Value().RGBAAt(0, 0); got != color.RGBAModel.Convert(top) {
			t.Errorf("alpha %d: %v is the topmost picture, want %v", alpha, got, top)
		}
	}
	copiesHeld(t, c)
	c.write([]byte("\x1b_Gq=2,a=d,d=A\x1b\\"))
	for range maxIdleSyncs + 2 {
		c.refresh()
	}
	if len(c.pics.cached)+len(c.pics.places) != 0 {
		t.Errorf("%d copies kept of pictures long gone", len(c.pics.cached))
	}
}
