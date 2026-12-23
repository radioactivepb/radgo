package dxf

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// sheet is a paper space layout to write.
type sheet struct {
	name, block string          // the tab and the block (*Paper_Space, *Paper_Space0, ...)
	br, layout  string          // handles of the block record and the LAYOUT
	viewport    string          // handle of the viewport that shows the model
	l           *drawing.Layout // nil for the empty Layout1
}

// viewportLayer holds the frames of the viewports. AutoCAD never plots
// the layer of this name.
const viewportLayer = "Defpoints"

func checkLayouts(d *drawing.Drawing) error {
	for i, l := range d.Layouts {
		if bad(l.Width, l.Height, l.Min.X, l.Min.Y, l.Max.X, l.Max.Y) {
			return fmt.Errorf("%w: layout %d has a non-finite number", ErrInvalid, i)
		}
		w, h := math.Abs(l.Max.X-l.Min.X), math.Abs(l.Max.Y-l.Min.Y)
		if !(l.Width > 0 && l.Height > 0 && w > 0 && h > 0) || bad(w, h, w*l.Height/l.Width) {
			return fmt.Errorf("%w: layout %d has no paper or window size", ErrInvalid, i)
		}
	}
	return nil
}

// prepareSheets names the sheets. A name that is empty, taken or "Model"
// gets a number.
func (w *writer) prepareSheets() {
	used := map[string]bool{"MODEL": true}
	for i := range w.d.Layouts {
		l := &w.d.Layouts[i]
		base := w.name(l.Name)
		if base == "" {
			base = "Layout" + strconv.Itoa(i+1)
		}
		n := base
		for k := 2; used[strings.ToUpper(n)]; k++ {
			n = base + " (" + strconv.Itoa(k) + ")"
		}
		used[strings.ToUpper(n)] = true
		w.sheets = append(w.sheets, sheet{name: n, l: l})
	}
	if len(w.sheets) == 0 {
		w.sheets = []sheet{{name: "Layout1"}}
	} else {
		w.addLayer(viewportLayer, drawing.Color{R: 255, G: 255, B: 255})
		// Block record, layout, block, its end and two viewports each.
		w.extra += 6 * uint64(len(w.sheets))
	}
	for i := range w.sheets {
		w.sheets[i].block = "*Paper_Space"
		if i > 0 {
			w.sheets[i].block += strconv.Itoa(i - 1)
		}
	}
}

// viewports writes the two viewports of a sheet: number 1, which AutoCAD
// keeps for the sheet itself, and the one that shows the model.
func (w *writer) viewports(s *sheet) {
	if s.l == nil {
		return
	}
	l := s.l
	ctr := drawing.Point{X: l.Width / 2, Y: l.Height / 2}
	w.viewport(s, 1, ctr, l.Width*1.1, l.Height*1.1, ctr, l.Height*1.1)
	view := drawing.Point{X: l.Min.X/2 + l.Max.X/2, Y: l.Min.Y/2 + l.Max.Y/2}
	h := math.Max(math.Abs(l.Max.Y-l.Min.Y), math.Abs(l.Max.X-l.Min.X)*l.Height/l.Width)
	s.viewport = w.viewport(s, 2, ctr, l.Width, l.Height, view, h)
}

// Viewport status flags (group 90): UCS icon shown and at the origin,
// fast zoom, always set, and the scale locked.
const (
	viewportFlags  = 32 | 64 | 128 | 32768
	viewportLocked = 16384
)

func (w *writer) viewport(s *sheet, id int, ctr drawing.Point, wd, ht float64, view drawing.Point, viewH float64) string {
	h := w.next()
	w.pair(0, "VIEWPORT")
	w.pair(5, h)
	w.pair(330, s.br)
	w.pair(100, "AcDbEntity")
	w.pair(67, 1)
	w.pair(8, w.layer(viewportLayer))
	w.pair(100, "AcDbViewport")
	w.point(10, ctr)
	w.pair(40, wd)
	w.pair(41, ht)
	w.pair(68, id)
	w.pair(69, id)
	w.pair(12, view.X)
	w.pair(22, view.Y)
	for _, c := range []int{13, 14, 15} { // snap base, snap and grid spacing
		v := 10.0
		if c == 13 {
			v = 0
		}
		w.pair(c, v)
		w.pair(c+10, v)
	}
	w.pair(16, 0.0) // seen from above
	w.pair(26, 0.0)
	w.pair(36, 1.0)
	w.point(17, drawing.Point{})
	w.pair(42, 50.0) // lens length
	w.pair(43, 0.0)
	w.pair(44, 0.0)
	w.pair(45, viewH)
	w.pair(50, 0.0)
	w.pair(51, 0.0)
	w.pair(72, 1000)
	flags := viewportFlags
	if id > 1 {
		flags |= viewportLocked
	}
	w.pair(90, flags)
	w.pair(1, "") // plot style sheet
	w.pair(281, 0)
	w.pair(71, 1)
	w.pair(74, 0)
	w.point(110, drawing.Point{})
	w.point(111, drawing.Point{X: 1})
	w.point(112, drawing.Point{Y: 1})
	w.pair(79, 0)
	w.pair(146, 0.0)
	return h
}

// paperNames are the names AutoCAD gives standard sizes, in mm.
var paperNames = []struct {
	w, h float64
	name string
}{
	{297, 210, "ISO_A4"}, {420, 297, "ISO_A3"}, {594, 420, "ISO_A2"}, {841, 594, "ISO_A1"}, {1189, 841, "ISO_A0"},
	{11 * 25.4, 8.5 * 25.4, "ANSI_A"}, {17 * 25.4, 11 * 25.4, "ANSI_B"}, {22 * 25.4, 17 * 25.4, "ANSI_C"},
	{34 * 25.4, 22 * 25.4, "ANSI_D"}, {44 * 25.4, 34 * 25.4, "ANSI_E"},
}

// paperName returns AutoCAD's name for a paper of w by h mm, or "".
func paperName(w, h float64) string {
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.5 }
	for _, p := range paperNames {
		pw, ph := p.w, p.h
		if h > w {
			pw, ph = ph, pw
		}
		if !near(w, pw) || !near(h, ph) {
			continue
		}
		if strings.HasPrefix(p.name, "ISO") {
			return fmt.Sprintf("%s_(%.2f_x_%.2f_MM)", p.name, pw, ph)
		}
		return fmt.Sprintf("%s_(%.2f_x_%.2f_Inches)", p.name, pw/25.4, ph/25.4)
	}
	return ""
}

// layoutObject writes the LAYOUT of a tab; s is nil for the model.
func (w *writer) layoutObject(h, name, br string, flag, tab int, s *sheet) {
	var l *drawing.Layout
	if s != nil {
		l = s.l
	}
	w.pair(0, "LAYOUT")
	w.pair(5, h)
	w.pair(330, w.layoutDict)
	w.pair(100, "AcDbPlotSettings")
	w.pair(1, "")
	pw, ph := 0.0, 0.0 // paper size in mm
	units, num, den := 1, 1.0, 1.0
	if l == nil {
		w.pair(4, "")
	} else {
		// Plots at 1:1: a drawing unit on the sheet is a unit on paper.
		mm := 1.0
		switch w.d.Units {
		case drawing.Inches:
			mm, units = 25.4, 0
		case drawing.Points:
			mm, units, den = 25.4/72, 0, 72
		}
		pw, ph = l.Width*mm, l.Height*mm
		w.pair(2, "none_device")
		w.pair(4, paperName(pw, ph))
	}
	w.pair(6, "")
	for _, c := range []int{40, 41, 42, 43} { // margins
		w.pair(c, 0.0)
	}
	w.pair(44, pw)
	w.pair(45, ph)
	for _, c := range []int{46, 47, 48, 49, 140, 141} {
		w.pair(c, 0.0)
	}
	w.pair(142, num)
	w.pair(143, den)
	w.pair(70, flag)
	w.pair(72, units)
	w.pair(73, 0)
	w.pair(74, 5)
	w.pair(7, "")
	w.pair(75, 16)
	w.pair(76, 0)
	w.pair(77, 2)
	w.pair(78, 300)
	w.pair(147, num/den)
	w.pair(148, 0.0)
	w.pair(149, 0.0)
	w.pair(100, "AcDbLayout")
	w.pair(1, w.text(name))
	w.pair(70, 1)
	w.pair(71, tab)
	w.pair(10, 0.0)
	w.pair(20, 0.0)
	lo, hi := w.lo, w.hi
	if l == nil {
		w.pair(11, 420.0)
		w.pair(21, 297.0)
	} else {
		w.pair(11, l.Width)
		w.pair(21, l.Height)
		lo, hi = drawing.Point{}, drawing.Point{X: l.Width, Y: l.Height}
	}
	w.point(12, drawing.Point{})
	w.point(14, lo)
	w.point(15, hi)
	w.pair(146, 0.0)
	w.point(13, drawing.Point{})
	w.pair(16, 1.0)
	w.pair(26, 0.0)
	w.pair(36, 0.0)
	w.pair(17, 0.0)
	w.pair(27, 1.0)
	w.pair(37, 0.0)
	w.pair(76, 1)
	w.pair(330, br)
	if l != nil {
		w.pair(331, s.viewport)
	}
}

// rdLayout is a LAYOUT read, its paper in drawing units.
type rdLayout struct {
	name, br     string
	tab          int
	w, h         float64
	left, bottom float64 // margins: the sheet's origin is inside them
}

// rdViewport is the viewport of a sheet that shows the model: the centre
// on the sheet, the size, and the centre and scale of the view.
type rdViewport struct {
	at, view drawing.Point
	w, h     float64
	scale    float64 // drawing units per sheet unit
}

// viewportOff is the status flag of a viewport that is switched off.
const viewportOff = 0x20000

func handleKey(s string) string { return strings.TrimLeft(strings.ToUpper(strings.TrimSpace(s)), "0") }

// viewport reads a VIEWPORT and keeps it when it is the largest of its
// sheet that shows the model from above.
func (p *parser) viewport(rec []pair) error {
	if err := p.take(1); err != nil {
		return err
	}
	owner, braces := "", 0
	for _, g := range rec {
		if g.code == 102 { // {ACAD_REACTORS ... }: their 330 is not the owner
			if strings.HasPrefix(strings.TrimSpace(g.val), "{") {
				braces++
			} else {
				braces--
			}
		}
		if g.code == 330 && braces == 0 {
			owner = handleKey(g.val)
			break
		}
	}
	f, err := p.fields(rec, 10, 20, 40, 41, 12, 22, 16, 26, 36, 45, 51, 68, 69, 90)
	if err != nil {
		return err
	}
	if owner == "" || f[69] == 1 || f[68] == 0 || int64(f[90])&viewportOff != 0 ||
		!(f[40] > 0 && f[41] > 0 && f[45] > 0) || f[51] != 0 || f[16] != 0 || f[26] != 0 || !(f[36] > 0) {
		return nil
	}
	v := rdViewport{at: drawing.Point{X: f[10], Y: f[20]}, view: drawing.Point{X: f[12], Y: f[22]}, w: f[40], h: f[41], scale: f[45] / f[41]}
	if o, ok := p.viewports[owner]; ok && o.w*o.h >= v.w*v.h {
		return nil
	}
	if p.viewports == nil {
		p.viewports = map[string]rdViewport{}
	}
	p.viewports[owner] = v
	return nil
}

// layout reads a LAYOUT object. The plot settings come first and share
// group codes with the layout's own fields.
func (p *parser) layout(rec []pair) error {
	if err := p.take(1); err != nil {
		return err
	}
	at := len(rec)
	for i, g := range rec {
		if g.code == 100 && strings.TrimSpace(g.val) == "AcDbLayout" {
			at = i
			break
		}
	}
	plot, err := p.fields(rec[:at], 40, 41, 44, 45, 72, 73, 142, 143)
	if err != nil {
		return err
	}
	own, err := p.fields(rec[at:], 71)
	if err != nil {
		return err
	}
	l := rdLayout{tab: int(own[71])}
	for _, g := range rec[at:] {
		switch g.code {
		case 1:
			l.name = p.text(g.val)
		case 330:
			l.br = handleKey(g.val)
		}
	}
	unit := 1.0 // mm to drawing units
	if plot[72] == 0 {
		unit = 1 / 25.4
	}
	if plot[142] > 0 && plot[143] > 0 {
		unit *= plot[143] / plot[142]
	}
	size := func(mm float64) float64 { return math.Round(mm*unit*1e9) / 1e9 }
	l.w, l.h, l.left, l.bottom = size(plot[44]), size(plot[45]), size(plot[40]), size(plot[41])
	if r := plot[73]; r == 1 || r == 3 { // the paper is turned
		l.w, l.h = l.h, l.w
	}
	if l.br != "" && l.w > 0 && l.h > 0 && l.tab > 0 {
		p.layouts = append(p.layouts, l)
	}
	return nil
}

// finishLayouts joins the layouts with their viewports, in tab order.
func (p *parser) finishLayouts() {
	sort.SliceStable(p.layouts, func(i, j int) bool { return p.layouts[i].tab < p.layouts[j].tab })
	for _, l := range p.layouts {
		v, ok := p.viewports[l.br]
		if !ok {
			continue
		}
		// The paper's lower left corner on the sheet, then in the model.
		r := drawing.Layout{Name: l.name, Width: l.w, Height: l.h}
		r.Min = drawing.Point{X: v.view.X + (-l.left-v.at.X)*v.scale, Y: v.view.Y + (-l.bottom-v.at.Y)*v.scale}
		r.Max = drawing.Point{X: r.Min.X + l.w*v.scale, Y: r.Min.Y + l.h*v.scale}
		if bad(r.Width, r.Height, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y) || !(r.Max.X > r.Min.X && r.Max.Y > r.Min.Y) {
			continue
		}
		p.d.Layouts = append(p.d.Layouts, r)
	}
}

func bad(f ...float64) bool {
	for _, x := range f {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return true
		}
	}
	return false
}
