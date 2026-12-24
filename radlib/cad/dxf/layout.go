package dxf

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
)

// sheet is a paper space layout to write.
type sheet struct {
	name, block string          // the tab and the block (*Paper_Space, *Paper_Space0, ...)
	br, layout  string          // handles of the block record and the LAYOUT
	viewport    string          // handle of the viewport that shows the model
	l           *drawing.Layout // nil for the empty Layout1
}

// prepareSheets names the sheets. A name that is empty, taken or "Model"
// gets a number.
func (w *writer) prepareSheets() {
	store := func(s string, max int) string { return trimName(w.enc(s, max, max)) }
	for i, n := range isheet.Names(w.d.Layouts, store, new(parser).name) {
		w.sheets = append(w.sheets, sheet{name: n, l: &w.d.Layouts[i]})
	}
	if len(w.sheets) == 0 {
		w.sheets = []sheet{{name: "Layout1"}}
	} else {
		w.useLayer(isheet.ViewportLayer)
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
	own, model := isheet.Viewports(s.l)
	w.viewport(s, 1, "0", own) // AUDIT wants it on layer 0
	s.viewport = w.viewport(s, 2, w.layer(isheet.ViewportLayer), model)
}

func (w *writer) viewport(s *sheet, id int, layer string, v isheet.Viewport) string {
	h := w.next()
	w.pair(0, "VIEWPORT")
	w.pair(5, h)
	w.pair(330, s.br)
	w.pair(100, "AcDbEntity")
	w.pair(67, 1)
	w.pair(8, layer)
	w.pair(100, "AcDbViewport")
	w.point(10, v.Center)
	w.pair(40, v.Width)
	w.pair(41, v.Height)
	w.pair(68, id)
	w.pair(69, id)
	w.pair(12, v.View.X)
	w.pair(22, v.View.Y)
	for _, c := range []int{13, 14, 15} { // snap base, snap and grid spacing
		x := 10.0
		if c == 13 {
			x = 0
		}
		w.pair(c, x)
		w.pair(c+10, x)
	}
	w.pair(16, 0.0) // seen from above
	w.pair(26, 0.0)
	w.pair(36, 1.0)
	w.point(17, drawing.Point{})
	w.pair(42, 50.0) // lens length
	w.pair(43, 0.0)
	w.pair(44, 0.0)
	w.pair(45, v.ViewHeight)
	w.pair(50, 0.0)
	w.pair(51, 0.0)
	w.pair(72, 1000)
	w.pair(90, v.Flags)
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

// layoutObject writes the LAYOUT of a tab; s is nil for the model.
func (w *writer) layoutObject(h, name, br string, flag, tab int, s *sheet) {
	var l *drawing.Layout
	if s != nil {
		l = s.l
	}
	w.pair(0, "LAYOUT")
	w.entryOf(h, w.layoutDict)
	w.pair(100, "AcDbPlotSettings")
	w.pair(1, "")
	paper := isheet.Paper{Units: 1, Num: 1, Den: 1}
	if l == nil {
		w.pair(4, "")
	} else {
		paper = isheet.PaperOf(l, w.d.Units)
		w.pair(2, isheet.Device)
		w.pair(4, paper.Name)
	}
	w.pair(6, "")
	for _, c := range []int{40, 41, 42, 43} { // margins
		w.pair(c, 0.0)
	}
	w.pair(44, paper.Width)
	w.pair(45, paper.Height)
	for _, c := range []int{46, 47, 48, 49, 140, 141} {
		w.pair(c, 0.0)
	}
	w.pair(142, paper.Num)
	w.pair(143, paper.Den)
	w.pair(70, flag)
	w.pair(72, paper.Units)
	w.pair(73, 0)
	w.pair(74, 5)
	w.pair(7, "")
	w.pair(75, 16)
	w.pair(76, 0)
	w.pair(77, 2)
	w.pair(78, 300)
	w.pair(147, paper.Num/paper.Den)
	w.pair(148, 0.0)
	w.pair(149, 0.0)
	w.pair(100, "AcDbLayout")
	w.pair(1, name) // in its stored form
	if tab == 0 {   // 1 is $PSLTSCALE for this tab, which the header sets to 0
		w.pair(70, 1)
	} else {
		w.pair(70, 0)
	}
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

// rdLayout is a LAYOUT read, with its block record and tab number.
type rdLayout struct {
	isheet.Read
	br  string
	tab int
}

// rdViewports are the viewports of a sheet that show the model: the first
// when it is not number 1, and the largest of the others. numbered is set
// when the sheet has a number 1.
type rdViewports struct {
	first, best isheet.Viewport
	numbered    bool
}

func handleKey(s string) string { return strings.TrimLeft(strings.ToUpper(strings.TrimSpace(s)), "0") }

// maxSheets limits the layouts, and the sheets with viewports, kept.
const maxSheets = 1 << 16

// viewport reads a VIEWPORT and keeps it when it is the largest of its
// sheet that shows the model from above. The sheet's own is number 1, or
// the first where none is: AutoCAD may number only the viewports of the
// active sheet. One with a bad number is left out, so that a
// damaged sheet does not stop Read.
func (p *parser) viewport(rec []pair) error {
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
	f, err := p.fields(rec, 10, 20, 40, 41, 12, 22, 16, 26, 36, 17, 27, 45, 51, 69, 90)
	v := isheet.Viewport{Center: drawing.Point{X: f[10], Y: f[20]}, View: drawing.Point{X: f[12] + f[17], Y: f[22] + f[27]},
		Width: f[40], Height: f[41], ViewHeight: f[45], Flags: int(int32(f[90]))}
	if owner == "" {
		return nil
	}
	if err != nil || !v.Shows([3]float64{f[16], f[26], f[36]}, f[51]) {
		v = isheet.Viewport{}
	}
	o := p.viewports[owner]
	if o == nil {
		if len(p.viewports) >= maxSheets {
			return fmt.Errorf("%w: viewports of more than %d sheets", ErrTooLarge, maxSheets)
		}
		if p.viewports == nil {
			p.viewports = map[string]*rdViewports{}
		}
		o = &rdViewports{}
		p.viewports[owner] = o
		if f[69] != 1 {
			o.first = v
			return nil
		}
	}
	if f[69] == 1 {
		o.numbered = true
	} else if v.Width*v.Height > o.best.Width*o.best.Height {
		o.best = v
	}
	return nil
}

// layout reads a LAYOUT object. The plot settings come first and share
// group codes with the layout's own fields.
func (p *parser) layout(rec []pair) error {
	if len(p.layouts) >= maxSheets {
		return fmt.Errorf("%w: more than %d layouts", ErrTooLarge, maxSheets)
	}
	at := len(rec)
	for i, g := range rec {
		if g.code == 100 && strings.TrimSpace(g.val) == "AcDbLayout" {
			at = i
			break
		}
	}
	plot, err := p.fields(rec[:at], 44, 45, 72, 73, 142, 143)
	if err != nil {
		return nil // a damaged sheet does not stop Read
	}
	own, err := p.fields(rec[at:], 71, 10, 20)
	if err != nil {
		return nil // a damaged sheet does not stop Read
	}
	l := rdLayout{tab: int(own[71])}
	l.Paper = isheet.Paper{Width: plot[44], Height: plot[45], Units: int(plot[72]), Num: plot[142], Den: plot[143]}
	l.Rotation, l.Corner = int(plot[73]), drawing.Point{X: own[10], Y: own[20]}
	for _, g := range rec[at:] {
		switch g.code {
		case 1:
			l.Name = p.name(g.val)
		case 330:
			l.br = handleKey(g.val)
		}
	}
	if l.br != "" && l.tab > 0 && l.Usable() {
		p.layouts = append(p.layouts, l)
	}
	return nil
}

// finishLayouts joins the layouts with their viewports, in tab order.
func (p *parser) finishLayouts() {
	sort.SliceStable(p.layouts, func(i, j int) bool { return p.layouts[i].tab < p.layouts[j].tab })
	for _, l := range p.layouts {
		vs := p.viewports[l.br]
		if vs == nil {
			continue
		}
		v := vs.best
		if vs.numbered && vs.first.Width*vs.first.Height > v.Width*v.Height {
			v = vs.first
		}
		if v.Width == 0 {
			continue
		}
		if r, ok := l.Layout(v); ok {
			p.d.Layouts = append(p.d.Layouts, r)
		}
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
