package render

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Alignments that cad/drawing has no names for.
const (
	alignAligned drawing.HAlign = 3
	alignMiddle  drawing.HAlign = 4
)

// descent is how far letters reach below the baseline, for capitals 1 high.
const descent = 0.3

// maxLetters is how much text of one drawing is set, in bytes, so that the
// time doesn't grow with entities times their length. The rest is grey bars.
// The first shortText bytes of each text are free, as an entity has a cost
// anyway: a map with a million lot numbers is drawn like any other.
// A variable for the tests.
var maxLetters = 1 << 23

const shortText = 32

// place says where a line of text is, in drawing units: a point (x, y) of the
// layout, whose capitals are 1 high, is at start + x·along + y·up.
type place struct{ start, along, up drawing.Point }

// placeText works out where e is drawn, from its alignment and the width of
// its text. It returns false for a text that can't be.
func placeText(e *drawing.Text, width float64) (place, bool) {
	h, wide, turn := e.Height, e.WidthScale, e.Rotation*math.Pi/180
	if !(wide > 0) {
		wide = 1
	}
	d := e.Align.Sub(e.Insert)
	if e.HAlign == alignAligned && d.Len() > 0 {
		h = 1 // it follows from the points
	}
	if !(h > 0) || !(width > 0) || bad(h, wide, turn) || badPoint(e.Insert) || badPoint(e.Align) || !(math.Abs(e.Oblique) <= 360) {
		return place{}, false
	}
	start := e.Insert
	along, up := 0.0, 0.0 // from the start to Align, with capitals 1 high
	between := false      // it fills the space between the two points
	ha, va := e.HAlign, e.VAlign
	if ha < 0 || ha > drawing.AlignFit {
		ha = drawing.AlignLeft
	}
	switch ha {
	case alignAligned, drawing.AlignFit:
		if long := d.Len(); long > 0 {
			between = true
			turn = math.Atan2(d.Y, d.X)
			if e.HAlign == drawing.AlignFit {
				wide = long / (width * h)
			} else {
				h = long / (width * wide)
			}
		}
	default:
		if ha == drawing.AlignLeft && (va <= drawing.VAlignBaseline || va > drawing.VAlignTop) {
			break
		}
		start = e.Align
		switch e.HAlign {
		case drawing.AlignCenter, alignMiddle:
			along = width / 2
		case drawing.AlignRight:
			along = width
		}
		switch {
		case e.HAlign == alignMiddle || e.VAlign == drawing.VAlignMiddle:
			up = 0.5
		case e.VAlign == drawing.VAlignTop:
			up = 1
		case e.VAlign == drawing.VAlignBottom:
			up = -descent
		}
	}
	sin, cos := math.Sincos(turn)
	// A slant of 90 degrees has no picture; CAD programs stop at 85.
	lean := math.Tan(min(max(math.Remainder(e.Oblique, 180), -85), 85) * math.Pi / 180)
	x := drawing.Point{X: cos, Y: sin}.Scale(h)
	y := drawing.Point{X: -sin, Y: cos}.Scale(h)
	if e.Backwards {
		x = x.Scale(-1)
		if between {
			start = e.Align
		}
	}
	if e.UpsideDown {
		y = y.Scale(-1)
	}
	p := place{along: x.Scale(wide), up: y.Add(x.Scale(lean))}
	p.start = start.Sub(p.along.Scale(along)).Sub(y.Scale(up))
	return p, !badPoint(p.start) && !badPoint(p.along) && !badPoint(p.up)
}

// spend counts s against maxLetters and reports whether there is room for it.
// A drawing with more different characters than the caches of Fonts hold has
// many of its letters loaded each time, which takes a hundred times as long.
func (p *plotter) spend(s string) bool {
	full := p.letters >= maxLetters
	if full && len(s) > shortText {
		return false // don't go through it
	}
	others, n := 0, 0
	for i, r := range s {
		if n++; n > maxRunes {
			s = s[:i] // the rest isn't set
			break
		}
		if r >= 0x80 {
			others++
			if p.runes == nil {
				p.runes = map[rune]bool{}
			}
			p.runes[r] = true
		}
	}
	cost := max(len(s)-shortText, 0)
	if len(p.runes) > maxGlyphs {
		cost += others * rareCost
	}
	p.letters += cost
	return !full || cost == 0
}

// spendStyle is spend for the font of ts, which has to be found once.
func (p *plotter) spendStyle(ts *drawing.TextStyle) bool {
	if p.found[ts] {
		return true
	}
	if p.letters >= maxLetters {
		return false
	}
	p.found[ts] = true
	p.letters += styleCost
	return true
}

func (p *plotter) text(e *drawing.Text) {
	if p.check() {
		return
	}
	k, ok := p.st.look(&e.Style)
	if !ok {
		return
	}
	rough, head := !p.spend(e.Value), e.Value
	over := rough
	if rough {
		head = head[:min(len(head), 256)] // it can be long
	}
	if strings.TrimSpace(head) == "" {
		return
	}
	ts := p.st.textStyle(e.TextStyle)
	if !rough && !p.spendStyle(ts) {
		rough, over = true, true
	}
	var letters []letter
	var width float64
	if rough {
		width = 0.8 * float64(min(len(e.Value), maxRunes)) // about
	} else {
		letters, width = p.o.Fonts.layout(e.Value, ts, &p.faces, p.check)
		if p.err != nil {
			return
		}
	}
	pl, ok := placeText(e, width)
	if !ok {
		return
	}
	start, along, up := p.at(pl.start), p.vec(pl.along), p.vec(pl.up)
	at := func(x, y float64) drawing.Point { return start.Add(along.Scale(x)).Add(up.Scale(y)) }
	// around returns a box around the text from x0 to x1.
	around := func(x0, x1, low, high float64) rect {
		r := rect{at(x0, low), at(x0, low)}
		r.add(at(x0, high))
		r.add(at(x1, low))
		r.add(at(x1, high))
		return r
	}
	if p.measure != nil {
		p.note(around(0, width, -descent, 1))
		return
	}
	line := brush{color: k.color, width: p.minWidth}
	if !p.o.Hairlines {
		line.width = max(line.width, float64(k.weight)/100*p.mm)
	}
	// CAD programs draw thick lettering as the weight says, but a letter is
	// not to become a blob.
	line.width = max(p.minWidth, min(line.width, up.Len()/4))
	line.round = line.width*p.dev > 1.5
	p.bounds(line.width)
	if !around(-0.5, width+0.5, -1, 2).meets(p.reach) {
		return
	}
	if high := math.Abs(along.Cross(up)) / along.Len(); rough || !(high*p.dev >= 1.5) {
		// Too small to read, or too much of it: a grey bar.
		if along.Len()*width*p.dev < 0.5 {
			return
		}
		if over && high*p.dev >= 1.5 {
			p.barred++ // it would have been letters
		}
		b := brush{fill: true, color: k.color.WithAlpha(110)}
		p.pen.set(b)
		q := [4]drawing.Point{at(0, 0), at(width, 0), at(width, 1), at(0, 1)}
		p.loop(func(f func(*seg) bool) {
			for i := range q {
				f(&seg{a: q[i], d: q[(i+1)%4]})
			}
		})
		return
	}
	fill := brush{fill: true, color: k.color}
	var t seg // one for all pieces, as there can be a great many
	for _, l := range letters {
		if p.stop() {
			return
		}
		wide := l.g.advance * l.scale
		if len(l.g.lines) == 0 || !around(l.x-1, l.x+wide+1, l.y-2, l.y+3).meets(p.reach) {
			continue
		}
		put := func(q drawing.Point) drawing.Point { return at(l.x+q.X*l.scale, l.y+q.Y*l.scale) }
		if l.g.stroke {
			p.pen.set(line)
		} else {
			p.pen.set(fill)
		}
		for _, part := range l.g.lines {
			gen := func(f func(*seg) bool) {
				prev := put(part[0].a)
				first := prev
				for i := range part {
					s := &part[i]
					end := put(s.d)
					if s.d == part[0].a {
						end = first
					}
					if t = (seg{prev, put(s.b), put(s.c), end, s.curve}); !f(&t) {
						return
					}
					prev = end
				}
			}
			if l.g.stroke {
				p.pen.loop = part[0].a == part[len(part)-1].d
				gen(func(s *seg) bool { p.solid(s); return true })
				p.pen.lift()
			} else {
				p.loop(gen)
			}
		}
	}
}
