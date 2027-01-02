package ass

import (
	"io"
	"math"
	"strings"
	"sync"
	"unicode/utf16"

	"git.radon.win/radon/radgo/internal/regfile"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// This file follows libass' ass_font.c and ass_fontselect.c (ISC licence,
// see NOTICE).

// fontSize is the size in pixels that outlines are kept at. They are scaled
// from there, unhinted.
const fontSize = 256

// fontFile is a font to draw with.
type fontFile struct {
	sf    *sfnt.Font
	shape *shape.Font

	scale     float64 // font units to 26.6 at fontSize
	asc, desc int32   // at fontSize, as Windows measures them
	// advance is scale, but for the advances of text. They are whole pixels,
	// and with many fonts so is the em.
	advance float64

	weight int32
	italic bool
}

func s16(b []byte, off int) int32 {
	if off+2 > len(b) {
		return 0
	}
	return int32(int16(uint16(b[off])<<8 | uint16(b[off+1])))
}

func newFontFile(f *sfnt.Font) *fontFile {
	st := f.Style()
	ff := &fontFile{sf: f, shape: shape.NewFont(f), weight: int32(st.Weight), italic: st.Italic}
	// Font sizes are the height between winAscent and winDescent, as in GDI.
	os2 := f.Table("OS/2")
	asc, desc := s16(os2, 74), s16(os2, 76)
	if asc+desc == 0 {
		m := f.Metrics()
		asc, desc = int32(m.Ascent), int32(-m.Descent)
		if asc+desc == 0 {
			asc, desc = s16(os2, 68), -s16(os2, 70)
		}
		if asc+desc == 0 {
			asc, desc = int32(m.Bounds[3]), int32(-m.Bounds[1])
		}
	}
	h := asc + desc
	if h <= 0 {
		h = int32(max(f.UnitsPerEm(), 1))
	}
	ff.scale = fontSize * 64 / float64(h)
	ff.asc, ff.desc = ff.units(asc), ff.units(desc)
	ff.advance = ff.scale
	if head := f.Table("head"); s16(head, 16)&8 != 0 {
		em := float64(max(f.UnitsPerEm(), 1))
		ff.advance = math.Round(em*ff.scale/64) * 64 / em
	}
	return ff
}

func (ff *fontFile) units(v int32) int32 {
	return int32(math.Floor(float64(v)*ff.scale + 0.5))
}

// width is how far text goes on after a glyph. libass has it from FreeType
// with hinting, unlike the outlines.
func (ff *fontFile) width(units int) float64 {
	w := int64(math.Floor(float64(units)*ff.advance + 0.5))
	return float64((w + 32) &^ 63)
}

// Ways a glyph differs from the font's.
const (
	glyphBold = 1 << iota
	glyphOblique
	glyphUnderline
	glyphStrike
	glyphRotate
)

// glyph makes the outline of a glyph at fontSize, y down, and its advance. work
// is what the font's own outline took, in points, whether there is one or not.
func (ff *fontFile) glyph(id sfnt.GlyphID, flags uint8) (o *outline, adv int32, work int) {
	var so sfnt.Outline
	o = &outline{}
	if ff.sf.LoadGlyph(id, &so) == nil {
		ff.convert(o, so.Segments)
	}
	if flags&glyphOblique != 0 {
		for i := range o.pts {
			o.pts[i].x -= int32(math.Round(float64(o.pts[i].y) * (0x366a / 65536.0)))
		}
	}
	if flags&glyphBold != 0 {
		o.embolden(ff.units(int32(ff.sf.UnitsPerEm())) / 64)
	}
	adv = ff.units(int32(ff.sf.AdvanceWidth(id)))
	os2 := ff.sf.Table("OS/2")
	if flags&glyphRotate != 0 {
		adv = ff.vertAdvance(id)
		desc := ff.units(s16(os2, 70))
		for i, p := range o.pts {
			o.pts[i] = vec{adv + desc + p.y, -desc - p.x}
		}
	}
	if adv > 0 && flags&(glyphUnderline|glyphStrike) != 0 {
		dir := o.area()
		line := func(pos, size int32) {
			if size <= 0 {
				return
			}
			pos, size = ff.units(pos), ff.units(size)
			y0 := -pos - size>>1
			y1 := y0 + size
			if dir < 0 {
				y0, y1 = y1, y0
			}
			o.addRect(0, y0, adv, y1)
		}
		if post := ff.sf.Table("post"); flags&glyphUnderline != 0 && s16(post, 8) <= 0 {
			line(s16(post, 8), s16(post, 10))
		}
		if flags&glyphStrike != 0 && s16(os2, 28) >= 0 {
			line(s16(os2, 28), s16(os2, 26))
		}
	}
	return o, adv, so.Work()
}

// vertAdvance is how far a glyph takes the pen in vertical text.
func (ff *fontFile) vertAdvance(id sfnt.GlyphID) int32 {
	vhea, vmtx := ff.sf.Table("vhea"), ff.sf.Table("vmtx")
	if n := s16(vhea, 34) & 0xffff; n > 0 && len(vmtx) >= 4 {
		if off := 4 * min(int(id), int(n)-1); off+4 <= len(vmtx) {
			return ff.units(s16(vmtx, off) & 0xffff)
		}
	}
	os2 := ff.sf.Table("OS/2")
	if h := s16(os2, 68) - s16(os2, 70); h > 0 {
		return ff.units(h)
	}
	m := ff.sf.Metrics()
	return ff.units(int32(m.Ascent - m.Descent))
}

// convert appends a font's outline.
func (ff *fontFile) convert(o *outline, segs []sfnt.Segment) {
	at := func(p sfnt.Point) vec {
		const far = outlineMax
		x, y := float64(p.X)*ff.scale, float64(p.Y)*ff.scale
		return vec{int32(math.Round(min(max(x, -far), far))), int32(math.Round(-min(max(y, -far), far)))}
	}
	for len(segs) > 0 {
		n := 1
		for n < len(segs) && segs[n].Op != sfnt.MoveTo {
			n++
		}
		c := segs[1:n]
		first := segs[0].Args[0]
		segs = segs[n:]
		p0, s0 := len(o.pts), len(o.segs)
		o.pts = append(o.pts, at(first))
		last := first
		for _, s := range c {
			k := segLine
			switch s.Op {
			case sfnt.QuadTo:
				k = segQuad
			case sfnt.CubicTo:
				k = segCubic
			}
			for _, p := range s.Args[:k] {
				o.pts = append(o.pts, at(p))
			}
			o.segs = append(o.segs, uint8(k))
			last = s.Args[k-1]
		}
		if last == first && len(c) > 0 {
			o.pts = o.pts[:len(o.pts)-1]
		} else {
			o.segs = append(o.segs, segLine)
		}
		if len(o.pts)-p0 < 3 { // broken fonts have contours without an inside
			o.pts, o.segs = o.pts[:p0], o.segs[:s0]
			continue
		}
		o.closeContour()
	}
}

// contours calls f with the points of every contour.
func (o *outline) contours(f func(p []vec)) {
	start, cur := 0, 0
	for _, s := range o.segs {
		cur += int(s & segMask)
		if s&segEnd != 0 {
			f(o.pts[start:cur])
			start = cur
		}
	}
}

// area is twice the area inside, positive for contours that go clockwise on
// the screen, as TrueType's do.
func (o *outline) area() float64 {
	a := 0.0
	o.contours(func(p []vec) {
		q := p[len(p)-1]
		for _, r := range p {
			a += float64(q.x)*float64(r.y) - float64(r.x)*float64(q.y)
			q = r
		}
	})
	return a
}

// embolden moves every edge outwards by half of by, and the whole right and
// up by as much, so that the letter's left and lower edges stay.
func (o *outline) embolden(by int32) {
	h := float64(by / 2)
	if a := o.area(); h > 0 && a != 0 {
		o.emboldenBy(h, math.Copysign(1, a))
	}
}

// emboldenBy does it for contours whose inside is on the right if sign is 1,
// or the left for -1.
func (o *outline) emboldenBy(h, sign float64) {
	o.contours(func(p []vec) {
		n := len(p)
		old := append([]vec(nil), p...)
		// Equal points next to each other are moved alike. Begin after some.
		first := 0
		for first < n && old[first] == old[(first+n-1)%n] {
			first++
		}
		if first == n {
			return
		}
		j := (first + n - 1) % n // the last point that is another one
		k := first               // and the next
		for c := range n {
			i := (first + c) % n
			v := old[i]
			if u := (i + n - 1) % n; old[u] != v {
				j = u
			}
			if k == i {
				for old[k] == v {
					k = (k + 1) % n
				}
			}
			in := dvec{float64(v.x) - float64(old[j].x), float64(v.y) - float64(old[j].y)}
			out := dvec{float64(old[k].x) - float64(v.x), float64(old[k].y) - float64(v.y)}
			li, lo := length(in), length(out)
			in, out = dvec{in.x / li, in.y / li}, dvec{out.x / lo, out.y / lo}
			var s dvec
			// A point between edges that turn back stays where it is.
			if d := dot(in, out); d > -0.9375 {
				d++
				s = dvec{sign * (in.y + out.y), -sign * (in.x + out.x)}
				// Between short edges it moves less, or they would cross.
				q, l := -sign*cross(in, out), min(li, lo)
				f := h / d
				if h*q > l*d {
					f = l / q
				}
				s = dvec{s.x * f, s.y * f}
			}
			p[i] = vec{v.x + int32(math.Round(h+s.x)), v.y - int32(math.Round(h-s.y))}
		}
	})
}

// face is a font as a script asks for it, with the files that its
// characters come from.
type face struct {
	family   string
	bold     int32 // 400, 700, or another weight
	italic   bool
	vertical bool

	fonts  []*fontFile
	glyphs map[rune]faceGlyph
}

type faceGlyph struct {
	font uint8
	id   sfnt.GlyphID
}

type faceKey struct {
	family   string
	bold     int32
	italic   bool
	vertical bool
}

const (
	maxFaceFonts  = 10
	maxFaceGlyphs = 1 << 16
	maxFaces      = 1024 // fonts and styles that one script may ask for
	maxFamily     = 256

	findWork = 1 << 16 // what a search counts for, see Options.MaxWork
)

// glyph finds the font and glyph for r.
func (r *Renderer) glyph(f *face, c rune) faceGlyph {
	if c < 0x20 || len(f.fonts) == 0 {
		return faceGlyph{}
	}
	if c == 0xa0 {
		c = ' '
	}
	if g, ok := f.glyphs[c]; ok {
		return g
	}
	var g faceGlyph
	for i, ff := range f.fonts {
		if g.id = ff.sf.GlyphIndex(c); g.id != 0 {
			g.font = uint8(i)
			break
		}
	}
	if g.id == 0 && len(f.fonts) < maxFaceFonts {
		r.work -= findWork
		if ff := r.fonts.find(f.family, f.bold, f.italic, c); ff != nil {
			i := 0
			for i < len(f.fonts) && f.fonts[i] != ff {
				i++
			}
			if i == len(f.fonts) {
				f.fonts = append(f.fonts, ff)
			}
			g = faceGlyph{uint8(i), ff.sf.GlyphIndex(c)}
		}
	}
	if len(f.glyphs) < maxFaceGlyphs {
		f.glyphs[c] = g
	}
	return g
}

// pickFont makes the font that the tags have asked for the current one.
func (s *state) pickFont() {
	k := faceKey{family: s.family, bold: s.bold, italic: s.italic > 0}
	if k.family, k.vertical = strings.CutPrefix(k.family, "@"); k.vertical && k.family == "" {
		k.family, k.vertical = "@", false
	}
	k.family = strings.ToLower(k.family[:min(len(k.family), maxFamily)])
	switch {
	case k.bold == 1 || k.bold == -1:
		k.bold = 700
	case k.bold <= 0:
		k.bold = 400
	}
	r := s.r
	f := r.faces[k]
	if f == nil {
		if len(r.faces) >= maxFaces {
			// Enough: everything else looks like the first one.
			s.font = r.faces[faceKey{bold: 400}]
			return
		}
		f = &face{family: k.family, bold: k.bold, italic: k.italic, vertical: k.vertical, glyphs: map[rune]faceGlyph{}}
		r.work -= findWork
		if ff := r.fonts.find(k.family, k.bold, k.italic, 0); ff != nil {
			f.fonts = []*fontFile{ff}
		}
		r.faces[k] = f
	}
	s.font = f
}

// flags says how to change the glyphs of ff for this face.
func (f *face) flags(ff *fontFile) uint8 {
	var v uint8
	if f.italic && !ff.italic {
		v |= glyphOblique
	}
	if f.bold > ff.weight+150 {
		v |= glyphBold
	}
	return v
}

// fontSet has the fonts of a script's file and of the system.
type fontSet struct {
	own    []*ownFont
	system *systemFonts
	open   map[sysKey]*fontFile
	loaded int // bytes in open
}

// ownFont is a font that came with the subtitles.
type ownFont struct {
	families, full []string // lower case
	ps             string
	sf             *sfnt.Font
	file           *fontFile
	weight         int32
	italic         bool
}

type sysKey struct {
	path   string
	index  int
	weight int
}

// systemFonts is a list of installed fonts to search.
type systemFonts struct {
	fonts  []sysfont.Font
	index  *sysfont.Index
	byName map[string]int // by full name or PostScript name
	// preferred lists the families to try for a name, the name included.
	preferred func(family string) []string
}

func newSystemFonts(fonts []sysfont.Font, preferred func(string) []string) *systemFonts {
	s := &systemFonts{fonts: fonts, index: sysfont.NewIndex(fonts, nil), byName: map[string]int{}, preferred: preferred}
	for i, f := range fonts {
		name := f.FullName
		if f.CFF && f.PSName != "" {
			name = f.PSName
		}
		for _, n := range [2]string{name, f.FullName} {
			if n = strings.ToLower(n); n != "" {
				if _, ok := s.byName[n]; !ok {
					s.byName[n] = i
				}
			}
		}
	}
	return s
}

var installedFonts = sync.OnceValue(func() *systemFonts {
	return newSystemFonts(sysfont.Scan(), func(family string) []string {
		if family == "" {
			return sysfont.Preferred("sans-serif", "")
		}
		return append([]string{family}, sysfont.Preferred(family, "")...)
	})
})

const (
	maxOwnFonts  = 512
	maxFontNames = 64
)

// add takes the fonts of a file. What isn't a font is skipped.
func (s *fontSet) add(fonts []subtitle.Font) {
	for _, f := range fonts {
		one := func(sf *sfnt.Font, err error) {
			if err == nil && sf.HasOutlines() && len(s.own) < maxOwnFonts {
				s.own = append(s.own, newOwnFont(sf))
			}
		}
		if strings.HasPrefix(string(f.Data[:min(len(f.Data), 4)]), "ttcf") {
			c, err := sfnt.ParseCollection(f.Data)
			if err != nil {
				continue
			}
			for i := range min(c.NumFonts(), maxOwnFonts) {
				one(c.Font(i))
			}
			continue
		}
		one(sfnt.Parse(f.Data))
	}
}

func newOwnFont(sf *sfnt.Font) *ownFont {
	st := sf.Style()
	o := &ownFont{sf: sf, weight: int32(st.Weight), italic: st.Italic}
	// Scripts name fonts by any of their names, in any language.
	t := sf.Table("name")
	u16 := func(i int) int { return int(s16(t, i)) & 0xffff }
	str := u16(4)
	for i := range min(u16(2), 4096) {
		rec := 6 + 12*i
		id, off, n := u16(rec+6), str+u16(rec+10), u16(rec+8)
		if u16(rec) != 3 || id != 1 && id != 4 && id != 6 || off+n > len(t) || n > 2*maxFamily {
			continue
		}
		if len(o.families)+len(o.full) >= maxFontNames {
			break
		}
		u := make([]uint16, n/2)
		for j := range u {
			u[j] = uint16(u16(off + 2*j))
		}
		name := strings.ToLower(string(utf16.Decode(u)))
		switch {
		case name == "":
		case id == 1:
			o.families = append(o.families, name)
		case id == 4:
			o.full = append(o.full, name)
		default:
			o.ps = name
		}
	}
	name := func(id sfnt.NameID) string {
		if n := sf.Name(id); len(n) <= 4*maxFamily {
			return strings.ToLower(n)
		}
		return ""
	}
	if len(o.families) == 0 {
		o.families = append(o.families, name(1))
	}
	if len(o.full) == 0 {
		o.full = append(o.full, name(4))
	}
	if o.ps == "" {
		o.ps = name(6)
	}
	return o
}

// score is how far the font is from what is asked for, the lower the
// better, or -1 if it has another name.
func (o *ownFont) score(family string, bold int32, italic bool) int32 {
	for _, n := range o.families {
		if n == family {
			return likeness(o.weight, o.italic, bold, italic)
		}
	}
	full := false
	for _, n := range o.full {
		full = full || n == family
	}
	ps := o.ps == family
	if full != ps && o.sf.IsCFF() == full {
		return -1
	}
	if full || ps {
		return 0
	}
	return -1
}

func likeness(weight int32, italic bool, bold int32, wantItalic bool) int32 {
	d := weight - bold
	s := max(d, -d)
	switch {
	case italic && wantItalic:
		s += 10
	case italic:
		s += 110
	case wantItalic:
		s += 100
	}
	return s
}

// find returns the best font for a family, or nil. It has the character c if
// that isn't 0; then another family will do.
func (s *fontSet) find(family string, bold int32, italic bool, c rune) *fontFile {
	best := int32(math.MaxInt32)
	var own *ownFont
	if family != "" {
		for _, o := range s.own {
			if v := o.score(family, bold, italic); v >= 0 && v < best && (c == 0 || o.sf.GlyphIndex(c) != 0) {
				own, best = o, v
			}
		}
	}
	if own != nil {
		return own.open()
	}
	sys := s.system
	if family != "" {
		if i, ok := sys.byName[family]; ok {
			if _, named := sysfont.Match(sys.fonts, []string{family}, int(bold), italic); !named {
				if ff := s.load(sys.fonts[i], bold); ff != nil && (c == 0 || ff.sf.GlyphIndex(c) != 0) {
					return ff
				}
			}
		}
	}
	families := sys.preferred(family)
	var f sysfont.Font
	var ok bool
	if c == 0 {
		if f, ok = sysfont.Match(sys.fonts, families, int(bold), italic); !ok {
			f, ok = sysfont.Match(sys.fonts, sys.preferred(""), int(bold), italic)
		}
	} else if f, ok = sys.index.Match(c, families, int(bold), italic); ok && family != "" {
		// Nothing of the name has it: take the system's choice.
		if g, ok := sys.index.Match(c, append(families, sys.preferred("")...), int(bold), italic); ok {
			f = g
		}
	}
	if ok {
		if ff := s.load(f, bold); ff != nil {
			return ff
		}
	}
	for _, o := range s.own {
		if v := likeness(o.weight, o.italic, bold, italic); v < best && (c == 0 || o.sf.GlyphIndex(c) != 0) {
			own, best = o, v
		}
	}
	if own != nil {
		return own.open()
	}
	if c == 0 && len(sys.fonts) > 0 {
		return s.load(sys.fonts[0], bold)
	}
	return nil
}

func (o *ownFont) open() *fontFile {
	if o.file == nil {
		o.file = newFontFile(o.sf)
	}
	return o.file
}

// maxFontFile bounds an installed font's file, and maxLoaded all those that a
// script has opened: it could name every one there is.
const (
	maxFontFile = 256 << 20
	maxLoaded   = 512 << 20
)

// load opens an installed font, once.
func (s *fontSet) load(f sysfont.Font, bold int32) *fontFile {
	k := sysKey{f.Path, f.Index, 0}
	if f.MaxWeight > 0 {
		k.weight = min(max(int(bold), f.MinWeight), f.MaxWeight)
	}
	if ff, ok := s.open[k]; ok {
		return ff
	}
	if s.loaded > maxLoaded {
		return nil
	}
	var ff *fontFile
	sf, size := readFont(f)
	s.loaded += size
	if sf != nil && sf.HasOutlines() {
		if k.weight > 0 {
			sf = sf.Instance(map[string]float64{"wght": float64(k.weight)})
		}
		ff = newFontFile(sf)
		if k.weight > 0 {
			ff.weight = int32(k.weight)
		}
	}
	s.open[k] = ff
	return ff
}

func readFont(f sysfont.Font) (sf *sfnt.Font, size int) {
	file, err := regfile.Open(f.Path)
	if err != nil {
		return nil, 0
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxFontFile+1))
	if err != nil || len(b) > maxFontFile {
		return nil, 0
	}
	if strings.HasPrefix(string(b[:min(len(b), 4)]), "ttcf") {
		c, err := sfnt.ParseCollection(b)
		if err != nil {
			return nil, 0
		}
		sf, err = c.Font(f.Index)
		if err != nil {
			return nil, 0
		}
		return sf, len(b)
	}
	sf, err = sfnt.Parse(b)
	if err != nil {
		return nil, 0
	}
	return sf, len(b)
}
