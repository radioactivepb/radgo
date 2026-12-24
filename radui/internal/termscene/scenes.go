package termscene

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx"
)

const listing = "drwxr-xr-x  7 rad users  4096 Dec 24 03:17 src/   func (r *Renderer) Draw(f Frame) error { return nil } // 0123456789 @#$%&*()[]{}<>|~^ " +
	"The quick brown fox jumps over the lazy dog, ÀÉÎÕÜ ßñçøå «±×÷» while (i != j && k <= n) i += 1; "

// drawText is a window full of small text, one glyph a cell in changing
// colours: thousands of tiny masks, few of them different. Some cells have
// a background, rules above, under or through them, or are cut by a clip.
func drawText(p *pen) {
	p.replace(0, 0, p.w, p.h, background)
	chars := []rune(listing)
	cols, rows := p.w/p.cw+1, p.h/p.ch+1 // the last ones are cut by the edge
	for row := range rows {
		y := row * p.ch
		// Backgrounds first, in runs, as a terminal draws them.
		for col := row * 5 % 23; col < cols && row%3 == 1; col += 23 {
			p.rect(col*p.cw, y, 9*p.cw, p.ch, ansi[(row+col)%8])
		}
		for col := 0; col < cols; col += 7 {
			var word strings.Builder
			for i := range 7 {
				word.WriteRune(chars[(row*37+col+i)%len(chars)])
			}
			fg := foreground
			if (row+col)%3 != 0 {
				fg = ansi[1+(row*3+col)%15]
			}
			p.cells(col*p.cw, y, word.String(), fg)
			if row%4 == 2 && col%3 == 0 {
				p.underline(col*p.cw, y, 6, col/3%kinds, ansi[9+col%6])
			}
			if row%8 == 5 && col%2 == 0 {
				p.rect(col*p.cw, y+p.ch/2, 5*p.cw, p.thick(), fg) // struck through
			}
		}
	}
	// The cursor, and the character in it in the background's colour.
	x, y := 12*p.cw, 6*p.ch
	p.rect(x, y, p.cw, p.ch, foreground)
	p.cells(x, y, "R", background)
	// A selection: a translucent wash over what is there.
	p.rect(20*p.cw, 9*p.ch, 40*p.cw, 3*p.ch, gfx.RGBA(0x81, 0xa2, 0xbe, 0x60))
	// Glyphs cut inside a cell, as at the edge of a pane.
	p.c.Save()
	p.c.ClipRect(gfx.Rect{X: float64(p.px(500)), Y: float64(p.px(303)), W: float64(p.px(203)), H: float64(p.px(77))})
	p.replace(0, 0, p.w, p.h, ansi[8])
	for row := range rows {
		p.cells(row%4, row*p.ch, strings.Repeat("clip gj ", cols/8+1), ansi[11])
	}
	p.c.Restore()
}

// emoji draws character r as wide as two cells or, with size, in a box
// size pixels wide.
func (p *pen) emoji(r rune, x, y, size int) {
	f := p.colr
	if !f.Has(r) {
		f = p.cbdt
	}
	id := f.Sfnt().GlyphIndex(r)
	b, ok := f.ColorGlyphBounds(id, 100)
	if !ok || b.W <= 0 || b.H <= 0 {
		panic("termscene: no emoji " + string(r))
	}
	em := 100 * float64(size) / math.Max(b.W, b.H)
	k := em / 100
	if !f.DrawColorGlyph(p.c, id, em, float64(x)-b.X*k, float64(y)-b.Y*k, foreground) {
		panic("termscene: cannot draw emoji " + string(r))
	}
}

// drawEmoji is emoji from vector and from bitmap glyphs, in the cells
// between text, on coloured cells, larger, and cut by a clip.
func drawEmoji(p *pen) {
	p.replace(0, 0, p.w, p.h, background)
	all := []rune("🌓🐝🐶🥳😀")
	wide := 2 * p.cw
	top := (p.ch - wide) / 2
	for row := range 6 {
		y := row * p.ch
		for i := range p.w/(6*p.cw) + 1 {
			x := i * 6 * p.cw
			if (row+i)%4 == 0 {
				p.rect(x, y, wide, p.ch, ansi[1+(row+i)%7])
			}
			p.emoji(all[(row+i)%len(all)], x, y+top, wide)
			p.cells(x+wide, y, "abc", ansi[9+i%6])
		}
	}
	x, y := p.px(8), 6*p.ch+p.px(8)
	for i, r := range all {
		p.emoji(r, x, y, p.px(float64(24+16*i)))
		x += p.px(float64(32 + 16*i))
	}
	p.c.Save()
	p.c.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(p.px(37)), H: float64(p.px(21))})
	p.emoji(all[2], x-p.px(9), y-p.px(11), p.px(60))
	p.c.Restore()
	p.c.Save()
	p.c.SetAlpha(0.4)
	p.emoji(all[3], x+p.px(4), y+p.px(40), p.px(48))
	p.c.Restore()
}

// drawBoxes is frames, blocks, shades, bars, Braille and Powerline
// separators: a gap or a double-covered pixel where cells meet shows.
func drawBoxes(p *pen) {
	p.replace(0, 0, p.w, p.h, background)
	for i, line := range []string{
		"┌──┬──┐ ┏━━┓ ╭──╮ ╱╲╱╲",
		"│  │  │ ┃  ┃ │  │ ╲╱╲╱",
		"├──┼──┤ ┃╋╋┃ │  │ ╱╲╱╲",
		"└──┴──┘ ┗━━┛ ╰──╯ ┿┿┿┿",
		"▁▂▃▄▅▆▇█ █▉▊▋▌▍▎▏ ░▒▓█",
		"⠁⠃⠇⡇⣇⣧⣷⣿ ⣿⢿⡿⠿⠟⠛⠋⠉ ⣀⣤⣶⣿",
	} {
		p.boxes(p.cw, i*p.ch, line, foreground)
		p.boxes(25*p.cw, i*p.ch, line, ansi[9+i])
		// The same in a colour that is not opaque.
		p.boxes(49*p.cw, i*p.ch, line, ansi[9+i].WithAlpha(0x90))
	}
	// A prompt: each separator has the colour of the part before it.
	y := 7 * p.ch
	x := p.cw
	for i, s := range []string{" rad ", " ~/src/radgo ", " main ", " 12:34 "} {
		n := len(s) * p.cw
		p.rect(x, y, n+p.cw, p.ch, ansi[1+i])
		if i > 0 {
			p.boxes(x, y, "\ue0b0", ansi[i])
		}
		p.cells(x+p.cw, y, s, ansi[15])
		x += n
	}
	p.rect(x, y, p.cw, p.ch, background)
	p.boxes(x, y, "\ue0b0", ansi[4])
	p.boxes(x+3*p.cw, y, "\ue0b2", ansi[5])
	// A graph from bars and a large frame filled with shades.
	for i := range p.w/p.cw - 2 {
		level := 8 + 7.9*math.Sin(float64(i)/5)
		full := int(level) / 8
		for j := range full {
			p.boxes((i+1)*p.cw, (10-j)*p.ch, "█", ansi[10])
		}
		if part := int(level) % 8; part > 0 {
			p.boxes((i+1)*p.cw, (10-full)*p.ch, string(rune('▀'+part)), ansi[10])
		}
	}
	n := p.w/p.cw - 4
	p.boxes(p.cw, 12*p.ch, "┌"+strings.Repeat("─", n)+"┐", ansi[12])
	for row := range 4 {
		p.boxes(p.cw, (13+row)*p.ch, "│"+strings.Repeat(string("░▒▓█"[row*3:row*3+3]), n)+"│", ansi[12])
	}
	p.boxes(p.cw, 17*p.ch, "└"+strings.Repeat("─", n)+"┘", ansi[12])
}

// photo is an opaque picture without flat parts.
func photo(w, h int) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	for y := range h {
		for x := range w {
			r, g, b := x*255/w, y*255/h, (x*x+y*y)/40%256
			i := y*s.Stride + x*4
			s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3] = uint8(b), uint8(g), uint8(r), 255
		}
	}
	return s
}

// sprite is a small picture with hard, soft and empty parts.
func sprite() *gfx.Surface {
	s := gfx.NewSurface(32, 32)
	s.Fill(gfx.NewPath().Circle(16, 16, 15), gfx.Radial(gfx.Pt(16, 16), 15,
		gfx.Stop{Offset: 0, Color: gfx.RGB(0xff, 0xf0, 0x80)}, gfx.Stop{Offset: 1, Color: gfx.RGBA(0xff, 0x40, 0x20, 0x40)}))
	for i := range 4 {
		s.FillRect(gfx.Rect{X: float64(4 + 7*i), Y: 14, W: 3, H: 3}, gfx.RGB(0x20, 0x40, 0xa0))
	}
	return s
}

// drawImages is inline images as kitty's graphics and sixels give them:
// at their own size, scaled up and down, see-through, under and over text,
// a part of one, and cut by the edge of a pane.
func drawImages(p *pen) {
	p.replace(0, 0, p.w, p.h, background)
	image := func(src *gfx.Surface, x, y, w, h int) {
		p.c.DrawImage(src, gfx.Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)})
	}
	ph, sp := p.photo, p.sprite
	for row := range p.h / p.ch {
		p.cells(0, row*p.ch, strings.Repeat("image row ", p.w/p.cw/10+1), ansi[8+row%2*7].WithAlpha(0x80))
	}
	image(ph, p.cw, p.ch, ph.W, ph.H)                                                 // pixel for pixel
	image(ph, p.px(200), p.ch, p.px(220), p.px(137))                                  // larger
	image(ph, p.px(440), p.ch, p.px(61), p.px(38))                                    // smaller
	p.c.DrawImage(ph, gfx.Rect{X: 440.5 * p.scale, Y: 70.25 * p.scale, W: 90, H: 56}) // between pixels
	// Text over an image.
	p.cells(p.px(210), 3*p.ch, "over the image", ansi[15])
	// See-through ones, at their own size and overlapping.
	for i := range 12 {
		image(sp, p.px(20)+i*20, p.px(190)+i%3*9, sp.W, sp.H)
	}
	// Pixel art, sampled without smoothing, and a part of an image.
	x, y, zoom := p.px(300), p.px(180), 3*p.scale
	p.rect(x, y, int(32*zoom), int(32*zoom), gfx.Pattern{
		Image: sp, Nearest: true,
		Transform: gfx.Scale(zoom, zoom).Then(gfx.Translate(float64(x), float64(y))),
	})
	x = p.px(420)
	p.c.Save()
	p.c.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(p.px(70)), H: float64(p.px(50))})
	image(ph, x-p.px(40), y-p.px(30), 2*ph.W, 2*ph.H)
	p.c.Restore()
	// A picture as the window's background, tiled and faint, behind text.
	y = p.px(300)
	p.c.Save()
	p.c.SetAlpha(0.25)
	p.rect(0, y, p.w, p.h-y, gfx.Pattern{Image: ph, RepeatX: true, RepeatY: true})
	p.c.Restore()
	p.cells(p.cw, y+p.ch, "text on a tiled background picture", foreground)
	// Past the right and bottom edges.
	image(ph, p.w-p.px(70), p.h-p.px(60), ph.W, ph.H)
}

// drawImageChanges draws one Surface, changes its pixels and draws it
// again, as the frames of an animation decoded into one buffer. Each
// drawing shows the pixels of its time, also on a canvas that draws later.
func drawImageChanges(p *pen) {
	p.replace(0, 0, p.w, p.h, background)
	s := gfx.NewSurface(32, 32)
	for i := range 16 {
		s.FillRect(gfx.Rect{W: 32, H: 32}, ansi[i])
		s.FillRect(gfx.Rect{X: float64(i), Y: float64(i), W: 12, H: 12}, ansi[(i+5)%16])
		x, y := p.px(float64(4+i%8*39)), p.px(float64(8+i/8*60))
		p.c.DrawImage(s, gfx.Rect{X: float64(x), Y: float64(y), W: float64(p.px(32)), H: float64(p.px(32))})
	}
}

// drawTranslucent is a window that the desktop shows through: its pixels
// are not opaque and its corners are empty, so the alpha of the picture
// counts as much as its colours. Backgrounds replace what is under them.
func drawTranslucent(p *pen) {
	p.replace(0, 0, p.w, p.h, gfx.Transparent)
	all := gfx.Rect{W: float64(p.w), H: float64(p.h)}
	p.c.Save()
	p.c.ClipPath(gfx.NewPath().RoundRect(all, 12*p.scale))
	p.rect(0, 0, p.w, p.h, background.WithAlpha(0xcc))
	bar := 2 * p.ch
	p.replace(0, 0, p.w, bar/2, ansi[8].WithAlpha(0xe6))
	p.c.Restore()
	for row := 2; row < p.h/p.ch; row++ {
		y := row * p.ch
		p.replace(2*p.cw, y, 10*p.cw, p.ch, ansi[row%8].WithAlpha(uint8(20*row)))
		p.cells(2*p.cw, y, "background", foreground)
		p.cells(14*p.cw, y, "text on the window", ansi[9+row%6])
		p.cells(34*p.cw, y, "faint text", ansi[9+row%6].WithAlpha(0x70))
		p.underline(34*p.cw, y, 10, row%kinds, ansi[15].WithAlpha(0x80))
	}
	p.boxes(46*p.cw, 3*p.ch, "╭──╮░▒▓█", foreground)
	p.boxes(46*p.cw, 4*p.ch, "╰──╯▁▃▅▇", foreground)
	p.emoji('🐝', 46*p.cw, 6*p.ch, 3*p.ch)
	p.c.DrawImage(p.sprite, gfx.Rect{X: float64(46 * p.cw), Y: float64(10 * p.ch), W: 32, H: 32})
	// A group that fades as a whole, as a panel does when it closes.
	p.c.SaveLayer(0.5, gfx.SrcOver)
	p.panel(p.px(330), p.px(150), p.px(100), p.px(60), 8)
	p.label(p.px(342), p.px(160), "fading", foreground)
	p.c.Restore()
}

// panel draws a rounded panel: its shadow, its fill and a border one
// pixel wide.
func (p *pen) panel(x, y, w, h int, radius float64) {
	r := gfx.Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}
	path := gfx.NewPath().RoundRect(r, radius*p.scale)
	p.c.DrawShadow(path, gfx.Pt(0, math.Round(6*p.scale)), 24*p.scale, gfx.RGBA(0, 0, 0, 0xa0))
	p.c.Fill(path, gfx.RGB(0x2b, 0x2e, 0x33))
	t := float64(p.thick())
	in := gfx.Rect{X: r.X + t/2, Y: r.Y + t/2, W: r.W - t, H: r.H - t}
	p.c.Stroke(gfx.NewPath().RoundRect(in, radius*p.scale-t/2), gfx.StrokeStyle{Width: t}, gfx.RGB(0x50, 0x55, 0x5c))
}

// drawPanels is what lies over a terminal: a dimmed grid of text, a tab
// bar, a menu, a command palette and a scroll bar, with soft shadows and
// round corners down to a radius of a few pixels.
func drawPanels(p *pen) {
	p.replace(0, 0, p.w, p.h, background)
	chars := []rune(listing)
	for row := 2; row < p.h/p.ch; row++ {
		for i := range p.w / p.cw {
			p.cells(i*p.cw, row*p.ch, string(chars[(row*29+i)%len(chars)]), ansi[9+row%6])
		}
	}
	p.rect(0, 0, p.w, p.h, gfx.RGBA(0, 0, 0, 0x50))
	round := func(x, y, w, h, radius float64, paint gfx.Paint) {
		r := gfx.Rect{X: x * p.scale, Y: y * p.scale, W: w * p.scale, H: h * p.scale}
		p.c.Fill(gfx.NewPath().RoundRect(r, radius*p.scale), paint)
	}
	// Tabs, with the round button that closes each.
	p.rect(0, 0, p.w, p.px(28), ansi[0])
	for i, s := range []string{"zsh", "vim notes.txt", "htop"} {
		x := float64(6 + 150*i)
		if i == 1 {
			round(x, 4, 146, 28, 6, background)
		}
		p.label(p.px(x+10), p.px(6), s, foreground)
		round(x+124, 8, 13, 13, 6.5, ansi[8])
	}
	// A menu; the row under the pointer has a fill that fades out.
	x, y := 40.0, 70.0
	p.panel(p.px(x), p.px(y), p.px(190), p.px(132), 8)
	for i, s := range []string{"Copy", "Paste", "Select all", "New tab", "Settings"} {
		top := y + 6 + float64(24*i)
		if i == 1 {
			round(x+5, top, 180, 24, 4, gfx.LinearGradient{
				Start: gfx.Pt((x+5)*p.scale, 0), End: gfx.Pt((x+185)*p.scale, 0),
				Stops: []gfx.Stop{{Offset: 0, Color: ansi[4]}, {Offset: 1, Color: ansi[4].WithAlpha(0)}},
			})
		}
		p.label(p.px(x+14), p.px(top+4), s, foreground)
	}
	// The palette, over the menu's shadow, with a field that has a glow.
	x, y = 210, 110
	p.panel(p.px(x), p.px(y), p.px(340), p.px(200), 12)
	field := gfx.NewPath().RoundRect(gfx.Rect{X: (x + 12) * p.scale, Y: (y + 12) * p.scale, W: 316 * p.scale, H: 28 * p.scale}, 5*p.scale)
	p.c.DrawShadow(field, gfx.Point{}, 6*p.scale, ansi[12])
	p.c.Fill(field, background)
	p.label(p.px(x+22), p.px(y+18), "tab", foreground)
	p.c.Save() // the list scrolls inside the panel's round corners
	p.c.ClipPath(gfx.NewPath().RoundRect(gfx.Rect{X: (x + 1) * p.scale, Y: (y + 50) * p.scale, W: 338 * p.scale, H: 149 * p.scale}, 11*p.scale))
	for i := range 8 {
		top := y + 44 + float64(24*i)
		if i%2 == 1 {
			p.rect(p.px(x), p.px(top), p.px(340), p.px(24), gfx.RGBA(255, 255, 255, 0x10))
		}
		p.label(p.px(x+20), p.px(top+4), "Command in the palette", foreground)
		round(x+280, top+4, 44, 16, 3, ansi[8])
	}
	p.c.Restore()
	// Shadows of the smallest and the largest blur here, and a scroll bar.
	for i, blur := range []float64{0, 1, 3, 8, 60} {
		sx := 40 + 36*float64(i)
		box := gfx.NewPath().RoundRect(gfx.Rect{X: sx * p.scale, Y: 340 * p.scale, W: 24 * p.scale, H: 24 * p.scale}, 5*p.scale)
		p.c.DrawShadow(box, gfx.Pt(2, 3), blur*p.scale, gfx.RGB(0, 0, 0))
		p.c.Fill(box, ansi[9+i])
	}
	round(630, 34, 6, 360, 3, gfx.RGBA(255, 255, 255, 0x20))
	round(630, 120.4, 6, 47.3, 3, ansi[12])
}
