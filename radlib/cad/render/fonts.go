package render

import (
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"
)

const (
	maxRunes  = 1 << 14 // of a text that is drawn
	maxGlyphs = 1 << 13 // kept for each font
	maxFaces  = 32      // kept open
	maxMarks  = 64      // that are shaped with their letter
	turnRunes = 256     // set before another text gets its turn
)

// Fonts finds the fonts for the text of drawings and keeps the letters it has
// loaded, so use one for all drawings. It always has the package's own stroke
// font, which is used for styles with an SHX font and where there is nothing
// better. The zero Fonts has only that font. A Fonts is safe for concurrent
// use; it must not be copied.
type Fonts struct {
	cleared int // how often open was emptied
	mu      sync.Mutex
	given   []*face
	system  bool

	ready   bool
	stroke  map[rune]*glyph
	list    []sysfont.Font
	index   *sysfont.Index
	sans    []string                    // the families to take a character from
	open    map[string]*face            // by path and index
	styles  map[drawing.TextStyle]*face // nil is the stroke font
	instead map[fallback]*face          // for characters that a font lacks
}

type fallback struct {
	r    rune
	bold bool
}

var systemFonts = &Fonts{system: true}

// SystemFonts returns the Fonts that uses the fonts installed on the
// computer, the same one on each call. The first text that needs one looks
// for them, which can take a second. A style whose own font isn't installed
// gets one like it.
func SystemFonts() *Fonts { return systemFonts }

// NewFonts returns a Fonts with these TrueType or OpenType font files only,
// for the same picture on every computer. A style gets the font that has its
// family's name, and otherwise the first. Characters that no font has are
// taken from the stroke font, or shown as a box. NewFonts keeps the slices.
// The error is that of the first file that isn't a font.
func NewFonts(files ...[]byte) (*Fonts, error) {
	f := &Fonts{}
	for _, b := range files {
		sf, err := sfnt.Parse(b)
		if err == nil && !sf.HasOutlines() {
			err = errors.New("render: a font without outlines")
		}
		if err != nil {
			return nil, err
		}
		f.given = append(f.given, newFace(sf))
	}
	return f, nil
}

// glyph is a character's shape in units of its font, y up.
type glyph struct {
	lines   [][]seg // closed outlines, or lines of the stroke font
	stroke  bool
	advance float64
}

// face is one open font.
type face struct {
	sf      *sfnt.Font
	shaper  *shape.Font // made when a text needs it
	capital float64     // the height of a capital
	glyphs  map[sfnt.GlyphID]*glyph
	out     sfnt.Outline
}

func newFace(sf *sfnt.Font) *face {
	f := &face{sf: sf, glyphs: map[sfnt.GlyphID]*glyph{}}
	em := float64(sf.UnitsPerEm())
	f.capital = float64(sf.Metrics().CapHeight)
	if g := sf.GlyphIndex('H'); g != 0 {
		if sf.LoadGlyph(g, &f.out) == nil {
			if _, _, _, top := f.out.Bounds(); top > 0 {
				f.capital = float64(top)
			}
		}
	}
	if !(f.capital > em*0.2 && f.capital < em*2) {
		f.capital = em * 0.7
	}
	return f
}

// glyph returns the shape of g.
func (f *face) glyph(g sfnt.GlyphID) *glyph {
	if x := f.glyphs[g]; x != nil {
		return x
	}
	if len(f.glyphs) >= maxGlyphs {
		clear(f.glyphs)
	}
	x := &glyph{advance: float64(f.sf.AdvanceWidth(g))}
	f.glyphs[g] = x
	if f.sf.LoadGlyph(g, &f.out) != nil {
		return x // it stays blank
	}
	pt := func(p sfnt.Point) drawing.Point { return drawing.Point{X: float64(p.X), Y: float64(p.Y)} }
	var line []seg
	var first, at drawing.Point
	end := func() {
		if len(line) > 0 {
			if at != first {
				line = append(line, seg{a: at, d: first})
			}
			x.lines = append(x.lines, line)
			line = nil
		}
	}
	for _, s := range f.out.Segments {
		a := at
		switch s.Op {
		case sfnt.MoveTo:
			end()
			at = pt(s.Args[0])
			first = at
		case sfnt.LineTo:
			at = pt(s.Args[0])
			line = append(line, seg{a: a, d: at})
		case sfnt.QuadTo:
			q := pt(s.Args[0])
			at = pt(s.Args[1])
			line = append(line, seg{a, a.Lerp(q, 2.0/3), at.Lerp(q, 2.0/3), at, true})
		case sfnt.CubicTo:
			at = pt(s.Args[2])
			line = append(line, seg{a, pt(s.Args[0]), pt(s.Args[1]), at, true})
		}
	}
	end()
	if f.out.Area() > 0 {
		// Outlines of CFF fonts go round the other way than TrueType ones,
		// and would cut holes in those that they overlap.
		x.reverse()
	}
	return x
}

// reverse turns the outlines of g round.
func (g *glyph) reverse() {
	for _, l := range g.lines {
		slices.Reverse(l)
		for i, s := range l {
			l[i] = seg{s.d, s.c, s.b, s.a, s.curve}
		}
	}
}

// letter is a glyph in its place in a line of text whose capitals are 1 high.
type letter struct {
	g     *glyph
	x, y  float64
	scale float64 // of the glyph's units
}

// styleFaces keeps the font of each style of one drawing. It is emptied when
// the Fonts closes its fonts: each would else be kept here, once for every time
// that it was opened again.
type styleFaces struct {
	cleared int // Fonts.cleared when m was begun
	m       map[*drawing.TextStyle]*face
}

func (s *styleFaces) get(ts *drawing.TextStyle, cleared int) (*face, bool) {
	if s == nil || s.cleared != cleared {
		return nil, false
	}
	x, ok := s.m[ts]
	return x, ok
}

func (s *styleFaces) set(ts *drawing.TextStyle, x *face, cleared int) {
	if s == nil {
		return
	}
	if s.m == nil || s.cleared != cleared {
		s.m, s.cleared = map[*drawing.TextStyle]*face{}, cleared
	}
	s.m[ts] = x
}

// layout sets s in one line that starts at 0, and returns how wide it is. It
// gives up when stop returns true. faces, if not nil, keeps the font of each
// style for the next call: finding it can take long, and f only remembers so
// many.
func (f *Fonts) layout(s string, ts *drawing.TextStyle, faces *styleFaces, stop func() bool) ([]letter, float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ready {
		f.ready = true
		f.stroke = strokeGlyphs()
		f.open = map[string]*face{}
		f.styles = map[drawing.TextStyle]*face{}
		f.instead = map[fallback]*face{}
	}
	n := 0
	for i := range s {
		if n++; n > maxRunes {
			s = s[:i]
			break
		}
	}
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)

	main, ok := faces.get(ts, f.cleared)
	if !ok {
		style := *ts
		style.Name = ""
		if main, ok = f.styles[style]; !ok {
			main = f.find(&style)
			if len(f.styles) > 1<<10 {
				clear(f.styles)
			}
			f.styles[style] = main
		}
		faces.set(ts, main, f.cleared)
	}
	var out []letter
	x := 0.0
	if strings.IndexFunc(s, func(r rune) bool { return r >= 0x590 }) < 0 { // the first right-to-left letter
		f.run(s, main, ts.Bold, shape.LTR, stop, &out, &x)
		return out, x
	}
	res := bidi.Resolve(s, bidi.Auto)
	if !res.IsMixed() {
		f.run(s, main, ts.Bold, shape.LTR, stop, &out, &x)
		return out, x
	}
	for _, r := range res.VisualRuns(0, len(s)) {
		dir := shape.LTR
		if r.RTL() {
			dir = shape.RTL
		}
		f.run(s[r.Start:r.End], main, ts.Bold, dir, stop, &out, &x)
	}
	return out, x
}

// run sets text of one direction, part by part as fonts have it.
func (f *Fonts) run(s string, main *face, bold bool, dir shape.Direction, stop func() bool, out *[]letter, x *float64) {
	type part struct {
		text  string
		in    *face
		plain bool
	}
	var parts []part
	start := 0
	var in *face
	plain := true
	marks, n := 0, 0
	for i, r := range s {
		if n++; n%turnRunes == 0 && f.turn(stop) {
			return
		}
		piled := false
		if joins(r) && i > start {
			if marks++; marks <= maxMarks {
				plain = false // it stays with its letter, which is to be shaped with it
				continue
			}
			piled = true
		}
		marks = 0
		g, p := f.faceFor(r, main, bold), plainRune(r)
		if i > start && (piled || g != in || p != plain && r != ' ') {
			parts = append(parts, part{s[start:i], in, plain})
			start = i
		}
		if i == start {
			in, plain = g, p
		}
	}
	if start < len(s) {
		parts = append(parts, part{s[start:], in, plain})
	}
	for i := range parts {
		if n += len(parts[i].text); n >= turnRunes {
			if n = 0; f.turn(stop) {
				return
			}
		}
		p := parts[i]
		if dir == shape.RTL {
			p = parts[len(parts)-1-i]
		}
		switch {
		case p.in == nil:
			f.strokes(p.text, dir, out, x)
		case p.plain && dir == shape.LTR:
			k := 1 / p.in.capital
			for _, r := range p.text {
				g := p.in.glyph(p.in.sf.GlyphIndex(r))
				*out = append(*out, letter{g, *x, 0, k})
				*x += g.advance * k
			}
		default:
			if p.in.shaper == nil {
				p.in.shaper = shape.NewFont(p.in.sf)
			}
			k := 1 / p.in.capital
			for _, g := range shape.ShapeString(p.in.shaper, p.text, &shape.Options{Direction: dir, BeginningOfText: true, EndOfText: true}) {
				*out = append(*out, letter{p.in.glyph(g.ID), *x + float64(g.XOffset)*k, float64(g.YOffset) * k, k})
				*x += float64(g.XAdvance) * k
			}
		}
	}
}

// turn lets the texts of other drawings have f, which a long text would keep
// from them. It returns what stop does.
func (f *Fonts) turn(stop func() bool) bool {
	f.mu.Unlock()
	defer f.mu.Lock()
	return stop()
}

// strokes sets text in the stroke font.
func (f *Fonts) strokes(s string, dir shape.Direction, out *[]letter, x *float64) {
	rs := []rune(s)
	for i := range rs {
		r := rs[i]
		if dir == shape.RTL {
			r = rs[len(rs)-1-i]
			if m, ok := bidi.Mirror(r); ok {
				r = m
			}
		}
		g := f.stroke[r]
		if g == nil {
			g = f.stroke[utf8.RuneError]
		}
		*out = append(*out, letter{g, *x, 0, 1 / strokeCap})
		*x += g.advance / strokeCap
	}
}

// joins reports whether r is drawn with the character before it.
func joins(r rune) bool {
	return r == 0x200d || r >= 0x300 && shape.ScriptOf(r) == "Zinh"
}

// plainRune reports whether r is drawn as one glyph whatever is around it,
// so that it needs no shaping: Latin, Greek and Cyrillic letters, and
// Chinese, Japanese and Korean ones.
func plainRune(r rune) bool {
	return r < 0x300 || r >= 0x370 && r < 0x530 && (r < 0x483 || r > 0x489) || r >= 0x2010 && r < 0x2028 || r >= 0x2030 && r < 0x2060 ||
		r >= 0x20a0 && r < 0x20d0 || r >= 0x2100 && r < 0x2c00 || r >= 0x2e80 && r < 0xa4d0 && r != 0x3099 && r != 0x309a && !(r >= 0x302a && r < 0x3030) ||
		r >= 0xac00 && r < 0xd7a4 || r >= 0xf900 && r < 0xfb00 || r >= 0xff00 && r < 0xfff0 || r >= 0x20000 && r < 0x40000
}

// faceFor returns the font to draw r in, where main is the one it should be:
// nil for the stroke font.
func (f *Fonts) faceFor(r rune, main *face, bold bool) *face {
	if main != nil && main.sf.GlyphIndex(r) != 0 {
		return main
	}
	if main == nil && f.stroke[r] != nil {
		return nil
	}
	k := fallback{r, bold}
	g, ok := f.instead[k]
	if ok {
		return g
	}
	for _, x := range f.given {
		if x.sf.GlyphIndex(r) != 0 {
			g = x
			break
		}
	}
	if g == nil && f.stroke[r] == nil && f.system {
		f.scan()
		if f.index == nil {
			f.index = sysfont.NewIndex(f.list, nil)
			f.sans = sysfont.SansSerif() // slow
		}
		if m, ok := f.index.Match(r, f.sans, weightOf(bold), false); ok {
			g = f.load(m, weightOf(bold))
			if g != nil && g.sf.GlyphIndex(r) == 0 {
				g = nil
			}
		}
	}
	if len(f.instead) >= 2*maxGlyphs { // a character may be wanted bold too
		clear(f.instead)
	}
	f.instead[k] = g
	return g
}

func weightOf(bold bool) int {
	if bold {
		return 700
	}
	return 400
}

func (f *Fonts) scan() {
	if f.list == nil {
		f.list = append(sysfont.Scan(), sysfont.Font{})
		f.list = f.list[:len(f.list)-1] // not nil, even with no fonts
	}
}

// load opens an installed font. It returns nil if it can't be used.
func (f *Fonts) load(m sysfont.Font, weight int) *face {
	variable := m.MaxWeight > 0
	k := m.Path + "\x00" + strconv.Itoa(m.Index)
	if variable {
		k += "\x00" + strconv.Itoa(weight)
	}
	if x, ok := f.open[k]; ok {
		return x
	}
	if len(f.open) >= maxFaces {
		// Texts at hand keep what they use.
		f.cleared++
		clear(f.open)
		clear(f.styles)
		clear(f.instead)
	}
	f.open[k] = nil
	b, err := os.ReadFile(m.Path)
	if err != nil {
		return nil
	}
	c, err := sfnt.ParseCollection(b)
	if err != nil {
		return nil
	}
	sf, err := c.Font(m.Index)
	if err != nil || !sf.HasOutlines() {
		return nil
	}
	if variable {
		sf = sf.Instance(map[string]float64{"wght": float64(min(max(weight, m.MinWeight), m.MaxWeight))})
	}
	f.open[k] = newFace(sf)
	return f.open[k]
}

// look-alikes for fonts that are often missing, by the start of the file
// name, longest first where one begins another.
var alike = []struct {
	file     string
	families []string
}{
	{"arialn", []string{"Arial Narrow", "Liberation Sans Narrow", "Helvetica Condensed"}},
	{"arial", []string{"Arial", "Liberation Sans", "Arimo", "Helvetica", "Helvetica Neue", "FreeSans"}},
	{"times", []string{"Times New Roman", "Liberation Serif", "Tinos", "Times", "FreeSerif"}},
	{"cour", []string{"Courier New", "Liberation Mono", "Cousine", "Courier", "FreeMono"}},
	{"consola", []string{"Consolas", "Inconsolata"}},
	{"calibri", []string{"Calibri", "Carlito"}},
	{"cambria", []string{"Cambria", "Caladea"}},
	{"verdana", []string{"Verdana", "DejaVu Sans"}},
	{"tahoma", []string{"Tahoma", "Verdana", "DejaVu Sans"}},
	{"swiss", []string{"Swis721 BT", "Arial", "Liberation Sans"}},
	{"isocp", []string{"ISOCPEUR", "ISOCTEUR"}},
}

// find returns the font for a style, nil for the stroke font.
func (f *Fonts) find(ts *drawing.TextStyle) *face {
	file := strings.ToLower(path.Base(strings.ReplaceAll(ts.FontFile, `\`, "/")))
	ext := path.Ext(file)
	switch ext {
	case ".ttf", ".ttc", ".otf":
	default:
		if ts.FontFile != "" {
			return nil // an SHX font, whose name may come without its end
		}
		file = "arial"
	}
	base := strings.TrimSuffix(file, ext)
	bold, italic := ts.Bold, ts.Italic
	var families []string
	if ts.Family != "" {
		families = append(families, ts.Family)
	}
	for _, a := range alike {
		rest, ok := strings.CutPrefix(base, a.file)
		if !ok {
			continue
		}
		switch strings.TrimPrefix(rest, "new") {
		case "bd", "b", "z", "bi", "nb", "nbi":
			bold = true
			italic = italic || strings.HasSuffix(rest, "i") || rest == "z"
		case "i":
			italic = true
		}
		if ts.Family == "" || strings.EqualFold(ts.Family, a.families[0]) {
			families = append(families, a.families...)
		}
		break
	}
	if ts.Family == "" {
		families = append(families, base)
	}
	if !f.system {
		if len(f.given) == 0 {
			return nil
		}
		for _, fam := range families {
			for _, x := range f.given {
				st := x.sf.Style()
				if strings.EqualFold(x.sf.Name(sfnt.NameFamily), fam) && (st.Weight >= 600) == bold && st.Italic == italic {
					return x
				}
			}
		}
		return f.given[0]
	}
	f.scan()
	// The file that the style names, unless that is the regular face of a
	// bold or italic style, whose own face is another file.
	var regular *face
	if ts.FontFile != "" {
		for _, m := range f.list {
			if strings.EqualFold(path.Base(strings.ReplaceAll(m.Path, `\`, "/")), file) && m.Index == 0 {
				x := f.load(m, weightOf(bold))
				if x == nil {
					continue
				}
				if italic && !m.Style.Italic || bold && max(m.Style.Weight, m.MaxWeight) < 600 {
					regular = x
					continue
				}
				return x
			}
		}
	}
	for i, more := range [][]string{nil, sysfont.SansSerif(), {"DejaVu Sans"}} {
		if i == 1 && regular != nil {
			return regular
		}
		for _, fam := range append(families[:len(families):len(families)], more...) {
			if m, ok := sysfont.Match(f.list, []string{fam}, weightOf(bold), italic); ok {
				if x := f.load(m, weightOf(bold)); x != nil && x.sf.GlyphIndex('A') != 0 {
					return x
				}
			}
		}
	}
	return nil
}
