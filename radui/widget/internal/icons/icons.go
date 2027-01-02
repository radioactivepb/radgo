// Package icons draws the line icons behind package widget/icon. They
// are designed on a 24-unit grid with 2-unit round strokes and are
// drawn straight onto a gfx.Canvas, so package widget can use them
// without importing widget/icon.
package icons

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Func draws an icon into r, in colour col.
type Func func(c gfx.Canvas, r gfx.Rect, col gfx.Color)

// pen maps 24-unit grid coordinates into the icon's square.
type pen struct {
	c      gfx.Canvas
	p      gfx.Path
	s      float64 // device units per grid unit
	ox, oy float64
	col    gfx.Color
}

func newPen(c gfx.Canvas, r gfx.Rect, col gfx.Color) *pen {
	side := min(r.W, r.H)
	return &pen{c: c, s: side / 24, ox: r.X + (r.W-side)/2, oy: r.Y + (r.H-side)/2, col: col}
}

func (k *pen) x(v float64) float64 { return k.ox + v*k.s }
func (k *pen) y(v float64) float64 { return k.oy + v*k.s }

// poly adds an open polyline through the points (x0, y0, x1, y1, ...).
func (k *pen) poly(pts ...float64) *pen {
	k.p.MoveTo(k.x(pts[0]), k.y(pts[1]))
	for i := 2; i+1 < len(pts); i += 2 {
		k.p.LineTo(k.x(pts[i]), k.y(pts[i+1]))
	}
	return k
}

// shape adds a closed polygon.
func (k *pen) shape(pts ...float64) *pen {
	k.poly(pts...)
	k.p.Close()
	return k
}

func (k *pen) circle(cx, cy, r float64) *pen {
	k.p.Circle(k.x(cx), k.y(cy), r*k.s)
	return k
}

// arc adds an arc in degrees, clockwise from the positive x axis,
// joined to the open subpath if there is one.
func (k *pen) arc(cx, cy, r, from, to float64) *pen {
	k.p.Arc(k.x(cx), k.y(cy), r*k.s, from*math.Pi/180, to*math.Pi/180)
	return k
}

func (k *pen) lineTo(x, y float64) *pen { k.p.LineTo(k.x(x), k.y(y)); return k }
func (k *pen) moveTo(x, y float64) *pen { k.p.MoveTo(k.x(x), k.y(y)); return k }
func (k *pen) close() *pen              { k.p.Close(); return k }

func (k *pen) rrect(x, y, w, h, rad float64) *pen {
	k.p.RoundRect(gfx.Rect{X: k.x(x), Y: k.y(y), W: w * k.s, H: h * k.s}, rad*k.s)
	return k
}

// stroke draws the path with the standard 2-unit round stroke, never
// thinner than one device unit, and starts a new path.
func (k *pen) stroke() {
	w := max(1, 2*k.s)
	k.c.Stroke(&k.p, gfx.StrokeStyle{Width: w, Join: gfx.RoundJoin, Cap: gfx.RoundCap}, k.col)
	k.p.Reset()
}

// fill fills the path and starts a new one.
func (k *pen) fill() {
	k.c.Fill(&k.p, k.col)
	k.p.Reset()
}

// dot fills a small disc, for the points of "i" and "!".
func (k *pen) dot(cx, cy float64) {
	k.circle(cx, cy, 1.25).fill()
}

func Search(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(10.5, 10.5, 6.5).stroke()
	k.poly(15.5, 15.5, 20.5, 20.5).stroke()
}

func Close(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(6, 6, 18, 18).poly(18, 6, 6, 18).stroke()
}

func Add(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(12, 5, 12, 19).poly(5, 12, 19, 12).stroke()
}

func Remove(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(5, 12, 19, 12).stroke()
}

func Check(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(4.5, 12.5, 9.5, 17.5, 19.5, 6.5).stroke()
}

func ChevronLeft(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(15, 5, 8, 12, 15, 19).stroke()
}

func ChevronRight(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(9, 5, 16, 12, 9, 19).stroke()
}

func ChevronUp(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(5, 15, 12, 8, 19, 15).stroke()
}

func ChevronDown(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(5, 9, 12, 16, 19, 9).stroke()
}

func Menu(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(4, 6, 20, 6).poly(4, 12, 20, 12).poly(4, 18, 20, 18).stroke()
}

func More(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	for _, x := range []float64{5, 12, 19} {
		k.circle(x, 12, 1.75)
	}
	k.fill()
}

func MoreVertical(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	for _, y := range []float64{5, 12, 19} {
		k.circle(12, y, 1.75)
	}
	k.fill()
}

func Delete(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(3.5, 6, 20.5, 6).poly(9, 6, 9, 3.5, 15, 3.5, 15, 6)
	k.poly(5.5, 6, 6.5, 20.5, 17.5, 20.5, 18.5, 6)
	k.poly(10, 10.5, 10, 16.5).poly(14, 10.5, 14, 16.5).stroke()
}

func Edit(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(16, 3.5, 20.5, 8, 8.5, 20, 3.5, 20.5, 4, 15.5)
	k.poly(13.5, 6, 18, 10.5).stroke()
}

func Folder(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).shape(3, 5, 9.5, 5, 11.5, 7.5, 21, 7.5, 21, 19, 3, 19).stroke()
}

func File(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(5.5, 2.5, 14, 2.5, 19, 7.5, 19, 21.5, 5.5, 21.5)
	k.poly(13.5, 2.5, 13.5, 8, 19, 8).stroke()
}

func FileText(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(5.5, 2.5, 14, 2.5, 19, 7.5, 19, 21.5, 5.5, 21.5)
	k.poly(13.5, 2.5, 13.5, 8, 19, 8)
	k.poly(9, 12.5, 15.5, 12.5).poly(9, 16.5, 15.5, 16.5).stroke()
}

func NewFile(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(5.5, 2.5, 14, 2.5, 19, 7.5, 19, 21.5, 5.5, 21.5)
	k.poly(13.5, 2.5, 13.5, 8, 19, 8)
	k.poly(12.25, 11, 12.25, 18).poly(8.75, 14.5, 15.75, 14.5).stroke()
}

func Settings(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	const teeth = 8
	for i := 0; i < teeth*4; i++ {
		// Each tooth: up the flank, across the top, down, across the root.
		a := (float64(i)/float64(teeth*4) - 1.0/(teeth*8)) * 2 * math.Pi
		rad := 7.0
		if i%4 == 1 || i%4 == 2 {
			rad = 9.5
		}
		x, y := 12+rad*math.Cos(a), 12+rad*math.Sin(a)
		if i == 0 {
			k.moveTo(x, y)
		} else {
			k.lineTo(x, y)
		}
	}
	k.close()
	k.circle(12, 12, 3).stroke()
}

func Star(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	for i := 0; i < 10; i++ {
		a := -math.Pi/2 + float64(i)*math.Pi/5
		rad := 9.5
		if i%2 == 1 {
			rad = 4.2
		}
		x, y := 12+rad*math.Cos(a), 13+rad*math.Sin(a)
		if i == 0 {
			k.moveTo(x, y)
		} else {
			k.lineTo(x, y)
		}
	}
	k.close().stroke()
}

func Undo(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(8.5, 14, 4, 9.5, 8.5, 5)
	k.poly(4, 9.5, 14.5, 9.5).arc(14.5, 14.5, 5, -90, 90).lineTo(10, 19.5).stroke()
}

func Redo(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(15.5, 14, 20, 9.5, 15.5, 5)
	k.poly(20, 9.5, 9.5, 9.5).arc(9.5, 14.5, 5, 270, 90).lineTo(14, 19.5).stroke()
}

func Bold(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.moveTo(7, 4.5).lineTo(13, 4.5).arc(13, 8.25, 3.75, -90, 90).lineTo(7, 12).close()
	k.moveTo(7, 12).lineTo(14, 12).arc(14, 15.75, 3.75, -90, 90).lineTo(7, 19.5).close().stroke()
}

func Italic(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(10, 4.5, 18, 4.5).poly(6, 19.5, 14, 19.5).poly(14.5, 4.5, 9.5, 19.5).stroke()
}

func Heading(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(6.5, 4.5, 6.5, 19.5).poly(17.5, 4.5, 17.5, 19.5).poly(6.5, 12, 17.5, 12).stroke()
}

func List(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(9, 6, 20, 6).poly(9, 12, 20, 12).poly(9, 18, 20, 18).stroke()
	k.circle(4.5, 6, 1.4).circle(4.5, 12, 1.4).circle(4.5, 18, 1.4).fill()
}

// sweep adds an arc around (cx, cy) of radius rad from angle a0 to a1
// in degrees (y down, so increasing angles turn clockwise), as line
// segments, so it may turn either way.
func (k *pen) sweep(cx, cy, rad, a0, a1 float64, start bool) *pen {
	const n = 24
	for i := 0; i <= n; i++ {
		a := (a0 + (a1-a0)*float64(i)/n) * math.Pi / 180
		x, y := cx+rad*math.Cos(a), cy+rad*math.Sin(a)
		if i == 0 && start {
			k.moveTo(x, y)
		} else {
			k.lineTo(x, y)
		}
	}
	return k
}

func Strikethrough(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.sweep(12, 8.25, 3.75, -20, -270, true).sweep(12, 15.75, 3.75, -90, 160, false)
	k.poly(4, 12, 20, 12).stroke()
}

func NumberedList(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(11, 6, 20, 6).poly(11, 12, 20, 12).poly(11, 18, 20, 18)
	k.poly(3.5, 4.5, 5.5, 3.5, 5.5, 8.5)
	k.poly(3.5, 10.3, 4.4, 9.5, 6, 9.5, 6.8, 10.3, 6.8, 11.2, 3.5, 14.5, 7, 14.5)
	k.poly(3.5, 15.5, 6.8, 15.5, 5, 17.8, 6.8, 18.6, 6.8, 19.7, 6, 20.5, 3.5, 20.5)
	k.stroke()
}

func Checklist(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(2.5, 3.5, 6, 6, 1.2).rrect(2.5, 14.5, 6, 6, 1.2)
	k.poly(4, 6.6, 5.2, 7.9, 7.2, 5.2)
	k.poly(12, 6.5, 21, 6.5).poly(12, 17.5, 21, 17.5).stroke()
}

func Quote(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(7.5, 10, 2.6).circle(15.5, 10, 2.6).fill()
	k.poly(10, 10.5, 9.4, 14, 6.5, 17.5).poly(18, 10.5, 17.4, 14, 14.5, 17.5).stroke()
}

func Code(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(8, 6, 2.5, 12, 8, 18).poly(16, 6, 21.5, 12, 16, 18).stroke()
}

func Link(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	// Two overlapping pills on the rising diagonal.
	cx, cy := k.x(12), k.y(12)
	m := gfx.Translate(-cx, -cy).Then(gfx.Rotate(-math.Pi / 4)).Then(gfx.Translate(cx, cy))
	k.rrect(1.5, 8.75, 12, 6.5, 3.25).rrect(10.5, 8.75, 12, 6.5, 3.25)
	k.p.Transform(m)
	k.stroke()
}

func Image(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(3, 3, 18, 18, 2.5).stroke()
	k.circle(8.75, 8.75, 1.75).stroke()
	k.poly(20.5, 15, 15.5, 10, 4, 21).stroke()
}

func Info(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(12, 12, 9.5).poly(12, 11, 12, 16.5).stroke()
	k.dot(12, 7.75)
}

func Warning(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(12, 3.5, 21.5, 20, 2.5, 20).poly(12, 9.5, 12, 13.5).stroke()
	k.dot(12, 16.75)
}

func Error(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(12, 12, 9.5).poly(15, 9, 9, 15).poly(9, 9, 15, 15).stroke()
}

func Eye(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.moveTo(2, 12)
	k.p.QuadTo(k.x(12), k.y(1), k.x(22), k.y(12))
	k.p.QuadTo(k.x(12), k.y(23), k.x(2), k.y(12))
	k.close().circle(12, 12, 3).stroke()
}

func Copy(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(8.5, 8.5, 12.5, 12.5, 2).stroke()
	k.poly(15.5, 8.5, 15.5, 3, 3, 3, 3, 15.5, 8.5, 15.5).stroke()
}

func Download(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(12, 3.5, 12, 15).poly(7, 10, 12, 15, 17, 10).poly(4.5, 20.5, 19.5, 20.5).stroke()
}

func Upload(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).poly(12, 15, 12, 3.5).poly(7, 8.5, 12, 3.5, 17, 8.5).poly(4.5, 20.5, 19.5, 20.5).stroke()
}

func Refresh(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	const from, to = -40.0, 250.0
	k.arc(12, 12, 8, from, to).stroke()
	// Arrowhead at the arc's end, pointing along its clockwise tangent.
	a := to * math.Pi / 180
	ex, ey := 12+8*math.Cos(a), 12+8*math.Sin(a)
	tx, ty := -math.Sin(a), math.Cos(a)
	wing := func(sign float64) (float64, float64) {
		cs, sn := math.Cos(sign*math.Pi/4), math.Sin(sign*math.Pi/4)
		wx, wy := tx*cs-ty*sn, tx*sn+ty*cs
		return ex - 4.5*wx, ey - 4.5*wy
	}
	x1, y1 := wing(1)
	x2, y2 := wing(-1)
	k.poly(x1, y1, ex, ey, x2, y2).stroke()
}

func Sun(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(12, 12, 4)
	for i := 0; i < 8; i++ {
		a := float64(i) * math.Pi / 4
		cs, sn := math.Cos(a), math.Sin(a)
		k.poly(12+7.5*cs, 12+7.5*sn, 12+9.5*cs, 12+9.5*sn)
	}
	k.stroke()
}

func Moon(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	// A crescent: the outer circle minus a circle offset up and right.
	const cx, cy, cr = 12.0, 12.0, 9.0
	const dx, dy, dr = 17.0, 7.0, 7.0
	d := math.Hypot(dx-cx, dy-cy)
	a := (cr*cr - dr*dr + d*d) / (2 * d)
	h := math.Sqrt(cr*cr - a*a)
	ux, uy := (dx-cx)/d, (dy-cy)/d
	mx, my := cx+a*ux, cy+a*uy
	p1x, p1y := mx-h*uy, my+h*ux
	p2x, p2y := mx+h*uy, my-h*ux
	deg := func(x, y, ox, oy float64) float64 { return math.Atan2(y-oy, x-ox) * 180 / math.Pi }
	o1, o2 := deg(p1x, p1y, cx, cy), deg(p2x, p2y, cx, cy)
	for o2 < o1 {
		o2 += 360
	}
	i1, i2 := deg(p2x, p2y, dx, dy), deg(p1x, p1y, dx, dy)
	for i2 > i1 {
		i2 -= 360
	}
	k.arc(cx, cy, cr, o1, o2).arc(dx, dy, dr, i1, i2).close().stroke()
}

func Tag(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(3, 3, 12, 3, 21, 12, 12, 21, 3, 12).stroke()
	k.circle(7.75, 7.75, 1.5).fill()
}

func Clock(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).circle(12, 12, 9.5).poly(12, 6.5, 12, 12, 16, 14).stroke()
}

func Sidebar(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).rrect(3, 4, 18, 16, 2.5).poly(9.5, 4, 9.5, 20).stroke()
}

func Calendar(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(3.5, 5, 17, 16, 2.5).poly(3.5, 10, 20.5, 10).poly(8.5, 2.5, 8.5, 7).poly(15.5, 2.5, 15.5, 7).stroke()
}

// The media icons: filled triangles and bars, as media players draw
// them, so they read at small sizes. None is mirrored right to left.

func Play(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(7, 4.5, 19.5, 12, 7, 19.5).stroke()
	k.shape(7, 4.5, 19.5, 12, 7, 19.5).fill()
}

func Pause(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).rrect(6, 4.5, 4, 15, 1).rrect(14, 4.5, 4, 15, 1).fill()
}

func Stop(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).rrect(5.5, 5.5, 13, 13, 1.5).fill()
}

func SkipPrevious(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(18, 5.5, 8.5, 12, 18, 18.5).stroke()
	k.shape(18, 5.5, 8.5, 12, 18, 18.5).fill()
	k.poly(6, 5.5, 6, 18.5).stroke()
}

func SkipNext(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(6, 5.5, 15.5, 12, 6, 18.5).stroke()
	k.shape(6, 5.5, 15.5, 12, 6, 18.5).fill()
	k.poly(18, 5.5, 18, 18.5).stroke()
}

// speaker draws the speaker shared by the volume icons.
func speaker(k *pen) {
	k.shape(3.5, 9, 7, 9, 11.5, 5, 11.5, 19, 7, 15, 3.5, 15).stroke()
	k.shape(3.5, 9, 7, 9, 11.5, 5, 11.5, 19, 7, 15, 3.5, 15).fill()
}

func Volume(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	speaker(k)
	k.arc(11.5, 12, 4, -50, 50).stroke()
	k.arc(11.5, 12, 8, -50, 50).stroke()
}

func VolumeLow(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	speaker(k)
	k.arc(11.5, 12, 4, -50, 50).stroke()
}

func VolumeMute(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	speaker(k)
	k.poly(15, 9, 21, 15).poly(21, 9, 15, 15).stroke()
}

// FullScreen is four corners that point outwards, LeaveFullScreen the same
// pointing inwards.
func FullScreen(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(4, 9, 4, 4, 9, 4).poly(15, 4, 20, 4, 20, 9)
	k.poly(20, 15, 20, 20, 15, 20).poly(9, 20, 4, 20, 4, 15).stroke()
}

func LeaveFullScreen(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(9, 4, 9, 9, 4, 9).poly(20, 9, 15, 9, 15, 4)
	k.poly(15, 20, 15, 15, 20, 15).poly(4, 15, 9, 15, 9, 20).stroke()
}

func Subtitles(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(2.5, 4.5, 19, 15, 2.5)
	k.poly(6.5, 12, 9.5, 12).poly(13, 12, 17.5, 12)
	k.poly(6.5, 15.75, 12.5, 15.75).poly(16, 15.75, 17.5, 15.75).stroke()
}

// The icons of 1.5.

func Cut(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(6, 18, 2.75).circle(18, 18, 2.75)
	k.poly(8, 16, 18, 3.5).poly(16, 16, 6, 3.5).stroke()
}

func Paste(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(8.5, 4.5, 5, 4.5, 5, 21, 19, 21, 19, 4.5, 15.5, 4.5)
	k.rrect(8.5, 2.5, 7, 4, 1).stroke()
}

func Save(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(3.5, 3.5, 16, 3.5, 20.5, 8, 20.5, 20.5, 3.5, 20.5)
	k.poly(7, 3.5, 7, 8.5, 14.5, 8.5, 14.5, 3.5)
	k.poly(7, 20.5, 7, 13.5, 17, 13.5, 17, 20.5).stroke()
}

func Print(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(7, 8.5, 7, 3, 17, 3, 17, 8.5)
	k.poly(7, 17, 3.5, 17, 3.5, 8.5, 20.5, 8.5, 20.5, 17, 17, 17)
	k.shape(7, 13.5, 17, 13.5, 17, 21, 7, 21).stroke()
	k.dot(17, 11.25)
}

func FolderOpen(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(3, 19, 3, 5, 9.5, 5, 11.5, 7.5, 19, 7.5, 19, 10.5)
	k.shape(3, 19, 6.5, 10.5, 22, 10.5, 18.5, 19).stroke()
}

func NewFolder(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(3, 5, 9.5, 5, 11.5, 7.5, 21, 7.5, 21, 19, 3, 19)
	k.poly(12, 10.5, 12, 16).poly(9.25, 13.25, 14.75, 13.25).stroke()
}

func Home(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(3, 11, 12, 3.5, 21, 11)
	k.poly(5.5, 9, 5.5, 20.5, 18.5, 20.5, 18.5, 9)
	k.poly(10, 20.5, 10, 14.5, 14, 14.5, 14, 20.5).stroke()
}

func Help(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(12, 12, 9.5).stroke()
	k.arc(12, 9.5, 3, 180, 420).lineTo(12, 12.75).lineTo(12, 14).stroke()
	k.dot(12, 17.25)
}

func Mail(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(3, 5, 18, 14, 2)
	k.poly(3.5, 6.5, 12, 13, 20.5, 6.5).stroke()
}

func Send(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(3, 4, 21.5, 12, 3, 20, 6, 12)
	k.poly(6, 12, 13, 12).stroke()
}

// SendLeft is Send in a right-to-left layout.
func SendLeft(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(21, 4, 2.5, 12, 21, 20, 18, 12)
	k.poly(18, 12, 11, 12).stroke()
}

func Reply(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(9, 5, 3.5, 10.5, 9, 16)
	k.poly(3.5, 10.5, 13, 10.5).arc(13, 18, 7.5, -90, 0).lineTo(20.5, 19.5).stroke()
}

// ReplyRight is Reply in a right-to-left layout.
func ReplyRight(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.poly(15, 5, 20.5, 10.5, 15, 16)
	k.poly(20.5, 10.5, 11, 10.5).sweep(11, 18, 7.5, 270, 180, false).lineTo(3.5, 19.5).stroke()
}

func Attachment(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	// A paper clip: three turns of one wire.
	k.moveTo(17.5, 7).lineTo(17.5, 16).sweep(12, 16, 5.5, 0, 180, false)
	k.lineTo(6.5, 6.5).sweep(10.25, 6.5, 3.75, 180, 360, false)
	k.lineTo(14, 15.5).sweep(12, 15.5, 2, 0, 180, false).lineTo(10, 7.5).stroke()
}

func Lock(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(5, 10.5, 14, 10.5, 2)
	k.moveTo(8, 10.5).lineTo(8, 7).sweep(12, 7, 4, 180, 360, false).lineTo(16, 10.5).stroke()
	k.dot(12, 15.75)
}

func Unlock(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(5, 10.5, 14, 10.5, 2)
	k.moveTo(8, 10.5).lineTo(8, 7).sweep(12, 7, 4, 180, 345, false).stroke()
	k.dot(12, 15.75)
}

func User(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(12, 8, 4.25).stroke()
	k.moveTo(4, 20.5).sweep(12, 20.5, 8, 180, 360, false).stroke()
}

// door is the open frame that LogIn's and LogOut's arrows pass: its
// back at x = back, its jambs reaching to x = edge.
func door(k *pen, edge, back float64) {
	k.poly(edge, 3.5, back, 3.5, back, 20.5, edge, 20.5)
}

func LogIn(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	door(k, 14, 20)
	k.poly(3.5, 12, 14.5, 12).poly(10.5, 8, 14.5, 12, 10.5, 16).stroke()
}

// LogInLeft is LogIn in a right-to-left layout.
func LogInLeft(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	door(k, 10, 4)
	k.poly(20.5, 12, 9.5, 12).poly(13.5, 8, 9.5, 12, 13.5, 16).stroke()
}

func LogOut(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	door(k, 10, 4)
	k.poly(9, 12, 20.5, 12).poly(16.5, 8, 20.5, 12, 16.5, 16).stroke()
}

// LogOutLeft is LogOut in a right-to-left layout.
func LogOutLeft(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	door(k, 14, 20)
	k.poly(15, 12, 3.5, 12).poly(7.5, 8, 3.5, 12, 7.5, 16).stroke()
}

func EyeOff(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	// Eye's outline, struck through.
	k.moveTo(2, 12)
	k.p.QuadTo(k.x(12), k.y(1), k.x(22), k.y(12))
	k.p.QuadTo(k.x(12), k.y(23), k.x(2), k.y(12))
	k.close().circle(12, 12, 3).poly(4.5, 3.5, 19.5, 20.5).stroke()
}

// magnifier draws the glass shared by ZoomIn and ZoomOut.
func magnifier(k *pen) {
	k.circle(10.5, 10.5, 6.5).poly(15.5, 15.5, 20.5, 20.5).poly(7.5, 10.5, 13.5, 10.5)
}

func ZoomIn(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	magnifier(k)
	k.poly(10.5, 7.5, 10.5, 13.5).stroke()
}

func ZoomOut(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	magnifier(k)
	k.stroke()
}

func Share(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(18, 5.5, 2.75).circle(6, 12, 2.75).circle(18, 18.5, 2.75)
	k.poly(8.5, 10.7, 15.5, 6.8).poly(8.5, 13.3, 15.5, 17.2).stroke()
}

func Filter(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).shape(3.5, 4, 20.5, 4, 14, 12, 14, 20.5, 10, 17.5, 10, 12).stroke()
}

func Grid(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	for _, y := range []float64{3.5, 13.5} {
		k.rrect(3.5, y, 7, 7, 1).rrect(13.5, y, 7, 7, 1)
	}
	k.stroke()
}

func Palette(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	// A painter's palette with its bite at the lower right.
	k.arc(12, 12, 9.5, 90, 380)
	k.p.QuadTo(k.x(20), k.y(16.5), k.x(15.5), k.y(15))
	k.p.QuadTo(k.x(11.5), k.y(15), k.x(13.5), k.y(18.5))
	k.p.QuadTo(k.x(15), k.y(21.5), k.x(12), k.y(21.5))
	k.close().stroke()
	k.dot(7.5, 12)
	k.dot(10, 7.5)
	k.dot(15, 7.5)
}

func Computer(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(3, 4, 18, 13, 2)
	k.poly(12, 17, 12, 20.5).poly(8, 20.5, 16, 20.5).stroke()
}

func Drive(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.shape(6, 4.5, 18, 4.5, 21, 13, 21, 19.5, 3, 19.5, 3, 13)
	k.poly(3, 13, 21, 13).stroke()
	k.dot(7, 16.25)
	k.dot(11, 16.25)
}

func Music(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.circle(6.5, 18, 3).circle(17.5, 16, 3)
	k.poly(9.5, 18, 9.5, 5.5, 20.5, 3.5, 20.5, 16).stroke()
}

func Video(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	k.rrect(2.5, 6, 13, 12, 2)
	k.shape(15.5, 10.5, 21.5, 7, 21.5, 17, 15.5, 13.5).stroke()
}

func Record(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	newPen(c, r, col).circle(12, 12, 7.5).fill()
}

func Rewind(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	for _, fill := range []bool{false, true} {
		k.shape(11.5, 6, 3.5, 12, 11.5, 18).shape(20.5, 6, 12.5, 12, 20.5, 18)
		if fill {
			k.fill()
		} else {
			k.stroke()
		}
	}
}

func FastForward(c gfx.Canvas, r gfx.Rect, col gfx.Color) {
	k := newPen(c, r, col)
	for _, fill := range []bool{false, true} {
		k.shape(3.5, 6, 11.5, 12, 3.5, 18).shape(12.5, 6, 20.5, 12, 12.5, 18)
		if fill {
			k.fill()
		} else {
			k.stroke()
		}
	}
}

// All lists every icon by name, in the order the gallery shows them.
var All = []struct {
	Name string
	Draw Func
}{
	{"add", Add}, {"remove", Remove}, {"close", Close}, {"check", Check},
	{"chevron-left", ChevronLeft}, {"chevron-right", ChevronRight},
	{"chevron-up", ChevronUp}, {"chevron-down", ChevronDown},
	{"menu", Menu}, {"more", More}, {"more-vertical", MoreVertical},
	{"search", Search}, {"settings", Settings}, {"refresh", Refresh},
	{"edit", Edit}, {"delete", Delete}, {"copy", Copy},
	{"undo", Undo}, {"redo", Redo},
	{"file", File}, {"file-text", FileText}, {"new-file", NewFile}, {"folder", Folder},
	{"download", Download}, {"upload", Upload},
	{"bold", Bold}, {"italic", Italic}, {"strikethrough", Strikethrough}, {"heading", Heading},
	{"list", List}, {"numbered-list", NumberedList}, {"checklist", Checklist}, {"quote", Quote},
	{"code", Code}, {"link", Link}, {"image", Image},
	{"info", Info}, {"warning", Warning}, {"error", Error},
	{"eye", Eye}, {"star", Star}, {"tag", Tag}, {"clock", Clock},
	{"calendar", Calendar}, {"sun", Sun}, {"moon", Moon}, {"sidebar", Sidebar},
	{"play", Play}, {"pause", Pause}, {"stop", Stop},
	{"skip-previous", SkipPrevious}, {"skip-next", SkipNext},
	{"volume", Volume}, {"volume-low", VolumeLow}, {"volume-mute", VolumeMute},
	{"full-screen", FullScreen}, {"leave-full-screen", LeaveFullScreen}, {"subtitles", Subtitles},
	{"cut", Cut}, {"paste", Paste}, {"save", Save}, {"print", Print},
	{"folder-open", FolderOpen}, {"new-folder", NewFolder},
	{"home", Home}, {"help", Help}, {"mail", Mail}, {"send", Send}, {"reply", Reply}, {"attachment", Attachment},
	{"lock", Lock}, {"unlock", Unlock}, {"user", User}, {"log-in", LogIn}, {"log-out", LogOut},
	{"eye-off", EyeOff}, {"zoom-in", ZoomIn}, {"zoom-out", ZoomOut},
	{"share", Share}, {"filter", Filter}, {"grid", Grid}, {"palette", Palette},
	{"computer", Computer}, {"drive", Drive}, {"music", Music}, {"video", Video},
	{"record", Record}, {"rewind", Rewind}, {"fast-forward", FastForward},
}
