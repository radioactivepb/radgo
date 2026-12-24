package pdf

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
)

// StandardFont names one of the fonts every PDF viewer has: they need no
// embedding but cover only Western European text (Windows-1252).
type StandardFont string

// The standard Latin fonts.
const (
	Helvetica            StandardFont = "Helvetica"
	HelveticaBold        StandardFont = "Helvetica-Bold"
	HelveticaOblique     StandardFont = "Helvetica-Oblique"
	HelveticaBoldOblique StandardFont = "Helvetica-BoldOblique"
	TimesRoman           StandardFont = "Times-Roman"
	TimesBold            StandardFont = "Times-Bold"
	TimesItalic          StandardFont = "Times-Italic"
	TimesBoldItalic      StandardFont = "Times-BoldItalic"
	Courier              StandardFont = "Courier"
	CourierBold          StandardFont = "Courier-Bold"
	CourierOblique       StandardFont = "Courier-Oblique"
	CourierBoldOblique   StandardFont = "Courier-BoldOblique"
)

// Font is a font for drawing text on a Writer's pages: one of the
// standard fonts, or a TrueType or OpenType font that is embedded as a
// subset of the glyphs the document uses (whole, if its license forbids
// subsetting; see Writer.AddFont). A Font belongs to its Writer
// and is used from the Writer's goroutine.
type Font struct {
	w     *Writer
	index int
	ref   Ref

	std StandardFont

	sf     *sfnt.Font
	scale  float64 // 1000 / unitsPerEm
	psName string
	whole  bool // embedded whole: its license forbids subsetting
	// more is a further copy of the font in the file, for the codes that
	// do not fit in this one (see code), and copyOf says a Font is one.
	more   *Font
	copyOf bool
	used   bool // a page names it
	// The subset renumbers glyphs in order of first use, and a glyph's
	// code is its number in the subset.
	order  []sfnt.GlyphID
	codeOf map[sfnt.GlyphID]uint16 // a glyph's first code
	// Further codes of a glyph drawn with other texts than its first
	// code's (see code).
	alias map[glyphText]uint16
	// Characters the font lacks draw .notdef; each gets its own copy of
	// it, and so its own code, so that copying the text still works.
	missing map[string]uint16
	text    map[uint16]string // code to the text it stands for
}

// ErrNotEmbeddable is returned, possibly wrapped, by LoadFont and AddFont
// for fonts whose license flags (fsType in the OS/2 table) do not let a
// Writer embed them: restricted license embedding, bitmap embedding only
// (a Writer embeds outlines) or, for a font that cannot be embedded whole
// (see Writer.AddFont), no subsetting. Test for it with errors.Is.
var ErrNotEmbeddable = errors.New("pdf: font license does not allow embedding")

// StandardFont returns one of the standard fonts.
func (w *Writer) StandardFont(name StandardFont) *Font {
	for _, f := range w.fonts {
		if f.std == name {
			return f
		}
	}
	f := &Font{w: w, index: len(w.fonts), ref: w.alloc(), std: name, text: map[uint16]string{}}
	w.fonts = append(w.fonts, f)
	return f
}

// LoadFont loads a TrueType or OpenType font (the first font of a
// collection) for embedding. Only the glyphs drawn are embedded, unless
// the font's license forbids subsetting (see AddFont). A font
// with CFF2 outlines (a variable OpenType font) cannot be embedded yet:
// the error wraps errors.ErrUnsupported. A font whose license does not
// allow embedding is refused with an error wrapping ErrNotEmbeddable.
func (w *Writer) LoadFont(data []byte) (*Font, error) {
	sf, err := sfnt.Parse(data)
	if err != nil {
		return nil, err
	}
	return w.AddFont(sf)
}

// AddFont is LoadFont for a font already parsed, such as one found with
// font/sysfont or shared with a font/shape.Font. An instance of a variable
// TrueType font (see sfnt.Font.Instance) is embedded as a font of its own
// with the instance's outlines and widths; an instance of a font with CFF
// outlines cannot be, and the error wraps errors.ErrUnsupported.
//
// The font's own license flags, fsType in its OS/2 table, are honoured,
// and a refusal wraps ErrNotEmbeddable. A font is refused if its only
// usage permission is restricted license embedding (where it also grants
// preview and print or editable embedding, that wins), or if it allows
// only its bitmaps to be embedded. A font without an OS/2 table is
// accepted.
//
// A font that forbids subsetting is embedded whole, with all its glyphs,
// which makes the file larger by about the font's compressed size. Only
// TrueType outlines can be embedded that way: with CFF outlines, as an
// instance of a variable font, or with more than 128 MiB of tables, such a
// font is refused. A font embedded whole that no page draws with is left
// out, and the copies of one font file share it.
func (w *Writer) AddFont(sf *sfnt.Font) (*Font, error) {
	if !sf.HasOutlines() {
		return nil, errors.New("pdf: font has no outlines")
	}
	// Before the formats that cannot be embedded yet: a license refusal
	// stands whatever the writer learns to embed.
	whole, err := checkLicense(sf.Table("OS/2"))
	if err != nil {
		return nil, err
	}
	if whole && (sf.IsCFF() || !sf.HasTable("glyf") || sf.NormalizedCoords() != nil) {
		// Whole embedding maps codes to glyphs with a CIDToGIDMap, which
		// only TrueType fonts have, and an instance is not the whole font.
		return nil, fmt.Errorf("%w: it forbids subsetting (fsType 0x0100), and only a TrueType font that is not an instance can be embedded whole", ErrNotEmbeddable)
	}
	if whole && wholeSize(sf) > maxWholeFont {
		return nil, fmt.Errorf("%w: it forbids subsetting (fsType 0x0100) and is too large to embed whole", ErrNotEmbeddable)
	}
	if sf.NormalizedCoords() != nil && !sf.HasTable("glyf") {
		return nil, fmt.Errorf("pdf: embedding an instance of a CFF font: %w", errors.ErrUnsupported)
	}
	if sf.HasTable("CFF2") && !sf.HasTable("CFF ") {
		// font/sfnt cannot subset CFF2 (variable) outlines; callers
		// such as radui's pdfcanvas then draw the glyphs as paths.
		return nil, fmt.Errorf("pdf: embedding CFF2 fonts: %w", errors.ErrUnsupported)
	}
	f := &Font{
		w: w, index: len(w.fonts), ref: w.alloc(), sf: sf,
		scale:  1000 / float64(sf.UnitsPerEm()),
		whole:  whole,
		order:  []sfnt.GlyphID{0},
		codeOf: map[sfnt.GlyphID]uint16{0: 0}, text: map[uint16]string{},
	}
	f.psName = postScriptName(sf.Name(sfnt.NameID(6)))
	w.fonts = append(w.fonts, f)
	return f, nil
}

// The bits of OS/2 fsType that bear on embedding. Bit 0 is reserved.
const (
	fsRestricted   = 0x0002
	fsPreviewPrint = 0x0004
	fsEditable     = 0x0008
	fsNoSubsetting = 0x0100
	fsBitmapOnly   = 0x0200
)

// checkLicense reports whether an OS/2 table's fsType lets a Writer embed
// the font, and whether it has to embed all of it. A table too short to
// hold fsType restricts nothing.
func checkLicense(os2 []byte) (whole bool, err error) {
	if len(os2) < 10 {
		return false, nil
	}
	t := binary.BigEndian.Uint16(os2[8:])
	switch {
	case t&(fsRestricted|fsPreviewPrint|fsEditable) == fsRestricted:
		// Of several usage permissions the least restrictive counts, so
		// restricted forbids only when it stands alone.
		return false, ErrNotEmbeddable
	case t&fsBitmapOnly != 0:
		return false, fmt.Errorf("%w: only its bitmaps may be embedded (fsType 0x0200)", ErrNotEmbeddable)
	}
	return t&fsNoSubsetting != 0, nil
}

func postScriptName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r > ' ' && r < 0x7F && !strings.ContainsRune("()<>[]{}/%#", r) {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "Font"
	}
	return b.String()
}

// Standard reports whether f is one of the standard fonts.
func (f *Font) Standard() bool { return f.std != "" }

// unitsPerEm returns the font's design units (1000 for standard fonts).
func (f *Font) unitsPerEm() float64 {
	if f.sf != nil {
		return float64(f.sf.UnitsPerEm())
	}
	return 1000
}

// Ascent returns the height above the baseline, in points, at a size.
func (f *Font) Ascent(size float64) float64 {
	if f.sf != nil {
		return float64(f.sf.Metrics().Ascent) * size / f.unitsPerEm()
	}
	return float64(standardMetrics(f.std)[0]) * size / 1000
}

// Descent returns the depth below the baseline, in points (positive).
func (f *Font) Descent(size float64) float64 {
	if f.sf != nil {
		return -float64(f.sf.Metrics().Descent) * size / f.unitsPerEm()
	}
	return -float64(standardMetrics(f.std)[1]) * size / 1000
}

// LineHeight returns the font's recommended distance between baselines,
// in points.
func (f *Font) LineHeight(size float64) float64 {
	if f.sf != nil {
		m := f.sf.Metrics()
		return float64(m.Ascent-m.Descent+m.LineGap) * size / f.unitsPerEm()
	}
	return 1.2 * size
}

// standardMetrics returns ascent, descent and cap height from the AFM
// files.
func standardMetrics(name StandardFont) [3]int {
	switch {
	case strings.HasPrefix(string(name), "Helvetica"):
		return [3]int{718, -207, 718}
	case strings.HasPrefix(string(name), "Times"):
		return [3]int{683, -217, 662}
	default: // Courier
		return [3]int{629, -157, 562}
	}
}

// Width returns the advance width of s in points at a size, as Text
// draws it (with kerning for embedded fonts).
func (f *Font) Width(s string, size float64) float64 {
	if f.std != "" {
		total := 0.0
		for _, c := range winAnsiBytes(s) {
			total += f.stdWidth(c)
		}
		return total * size / 1000
	}
	gs := f.simpleGlyphs(s)
	total := 0.0
	for _, g := range gs {
		total += g.XAdvance
	}
	return total * size / f.unitsPerEm()
}

var (
	winAnsiOnce sync.Once
	winAnsiRev  map[rune]byte
)

// winAnsiBytes encodes s in WinAnsiEncoding, the encoding the writer
// gives standard fonts. Characters it lacks become '?'.
func winAnsiBytes(s string) []byte {
	winAnsiOnce.Do(func() {
		winAnsiRev = map[rune]byte{}
		for c, name := range encoding("WinAnsi") {
			if name == "" {
				continue
			}
			if u := []rune(glyphUnicode(name)); len(u) == 1 {
				if _, dup := winAnsiRev[u[0]]; !dup {
					winAnsiRev[u[0]] = byte(c)
				}
			}
		}
	})
	b := make([]byte, 0, len(s))
	for _, r := range s {
		c, ok := winAnsiRev[r]
		if !ok {
			c = '?'
		}
		b = append(b, c)
	}
	return b
}

func (f *Font) stdWidth(c byte) float64 {
	name := encoding("WinAnsi")[c]
	if name == "" {
		name = "bullet"
	}
	w, _ := standardWidth(string(f.std), name)
	return w
}

// Glyph is one positioned glyph of shaped text, as font/shape produces
// (see ShapedGlyphs).
type Glyph struct {
	ID sfnt.GlyphID
	// XAdvance moves the pen after the glyph; XOffset and YOffset place
	// the glyph relative to the pen (y up). All in font units.
	XAdvance, XOffset, YOffset float64
	// Text is the text this glyph stands for, for copying and searching;
	// "" for glyphs after the first in a cluster. Each use keeps its own
	// text: a glyph drawn with different texts in different places gets
	// a code (a copy of the glyph in the embedded subset) for each.
	Text string
}

// ShapedGlyphs converts the output of font/shape.ShapeString for text
// into Glyphs, attaching each cluster's text to its first glyph.
func ShapedGlyphs(text string, gs []shape.Glyph) []Glyph {
	starts := map[int]bool{}
	for _, g := range gs {
		starts[g.Cluster] = true
	}
	var sorted []int
	for s := range starts {
		sorted = append(sorted, s)
	}
	sort.Ints(sorted)
	end := func(c int) int {
		i := sort.SearchInts(sorted, c+1)
		if i < len(sorted) {
			return sorted[i]
		}
		return len(text)
	}
	seen := map[int]bool{}
	out := make([]Glyph, len(gs))
	for i, g := range gs {
		out[i] = Glyph{ID: g.ID, XAdvance: float64(g.XAdvance), XOffset: float64(g.XOffset), YOffset: float64(g.YOffset)}
		if !seen[g.Cluster] && g.Cluster >= 0 && g.Cluster <= len(text) {
			seen[g.Cluster] = true
			out[i].Text = text[g.Cluster:end(g.Cluster)]
		}
	}
	return out
}

// simpleGlyphs maps text to glyphs through the font's cmap, with pair
// kerning: no shaping, which is enough for Latin, Greek and Cyrillic
// text and most symbols.
func (f *Font) simpleGlyphs(s string) []Glyph {
	var out []Glyph
	for _, r := range s {
		id := f.sf.GlyphIndex(r)
		adv := f.sf.AdvanceWidth(id)
		if n := len(out); n > 0 {
			out[n-1].XAdvance += float64(f.sf.Kern(out[n-1].ID, id))
		}
		out = append(out, Glyph{ID: id, XAdvance: float64(adv), Text: string(r)})
	}
	return out
}

// Text draws s with its baseline starting at (x, y) and returns the
// advance width in points. Embedded fonts map characters through their
// cmap with kerning; for scripts that need shaping, use Glyphs with
// font/shape. Standard fonts draw characters outside Windows-1252 as "?".
func (c *Canvas) Text(f *Font, size, x, y float64, s string) float64 {
	if f == nil || f.w != c.w {
		return 0
	}
	if f.std != "" {
		b := winAnsiBytes(s)
		for _, ch := range b {
			f.text[uint16(ch)] = ""
		}
		c.useFont(f)
		c.op("BT " + Format(f.resName()) + " " + num(size) + " Tf 1 0 0 -1 " + fnums(x, y) + " Tm " + Format(String(b)) + " Tj ET")
		return f.Width(s, size)
	}
	return c.Glyphs(f, size, x, y, f.simpleGlyphs(s))
}

func (f *Font) resName() Name { return Name("F" + strconv.Itoa(f.index)) }

func (c *Canvas) useFont(f *Font) {
	f.used = true
	c.fontRes[f.resName()] = f.ref
}

// maxFontCodes is the most codes one embedded font takes: codes are 16
// bits, and a subset holds at most 65,535 glyphs.
const maxFontCodes = 0xFFFF

// code returns the character code for a glyph, recording it as used, and
// the font in the file that has the code: f, or, once f's codes are used
// up, a further copy of it. Every glyph and text gets a code, then, however
// many the document draws; the text never goes wrong for want of one.
func (f *Font) code(g Glyph) (*Font, uint16) {
	if g.ID != 0 && int(g.ID) >= f.sf.NumGlyphs() {
		return f, 0
	}
	for p := f; ; p = p.more {
		if code, ok := p.lookup(g); ok {
			return p, code
		}
		if len(p.order) < f.w.maxCodes {
			return p, p.add(g)
		}
		if p.more == nil {
			p.more = p.another()
		}
	}
}

// lookup returns the code of f that stands for g with g's text, if f has
// one.
func (f *Font) lookup(g Glyph) (uint16, bool) {
	if g.ID == 0 && g.Text != "" {
		code, ok := f.missing[g.Text]
		return code, ok
	}
	// A ToUnicode map gives each code one text, so a glyph drawn with
	// different texts (a letter alone and as the first glyph of a
	// cluster, say) gets a code, a copy of the glyph, for each text.
	code, ok := f.codeOf[g.ID]
	if !ok {
		return 0, false
	}
	if t, set := f.text[code]; !set || t == g.Text {
		f.text[code] = g.Text
		return code, true
	}
	code, ok = f.alias[glyphText{g.ID, g.Text}]
	return code, ok
}

// add gives g with its text the next code of f.
func (f *Font) add(g Glyph) uint16 {
	code := uint16(len(f.order))
	f.order = append(f.order, g.ID)
	f.text[code] = g.Text
	switch _, ok := f.codeOf[g.ID]; {
	case g.ID == 0 && g.Text != "":
		if f.missing == nil {
			f.missing = map[string]uint16{}
		}
		f.missing[g.Text] = code
	case !ok:
		f.codeOf[g.ID] = code
	default:
		if f.alias == nil {
			f.alias = map[glyphText]uint16{}
		}
		f.alias[glyphText{g.ID, g.Text}] = code
	}
	return code
}

// another returns a new, empty copy of f in the file.
func (f *Font) another() *Font {
	n := &Font{
		w: f.w, index: len(f.w.fonts), ref: f.w.alloc(), sf: f.sf, scale: f.scale,
		psName: f.psName, whole: f.whole, copyOf: true,
		order:  []sfnt.GlyphID{0},
		codeOf: map[sfnt.GlyphID]uint16{0: 0}, text: map[uint16]string{},
	}
	f.w.fonts = append(f.w.fonts, n)
	return n
}

// glyphText is a glyph drawn with a given text.
type glyphText struct {
	id   sfnt.GlyphID
	text string
}

// Glyphs draws positioned glyphs of an embedded font with the pen
// starting at (x, y) on the baseline, and returns the advance width in
// points.
func (c *Canvas) Glyphs(f *Font, size, x, y float64, glyphs []Glyph) float64 {
	if f == nil || f.w != c.w || f.sf == nil {
		return 0
	}
	c.useFont(f)
	upm := f.unitsPerEm()
	var b strings.Builder
	b.WriteString("BT " + Format(f.resName()) + " " + num(size) + " Tf 1 0 0 -1 " + fnums(x, y) + " Tm [")
	rise := 0.0
	var pendingAdj float64 // TJ adjustment in 1/1000 em before the next glyph
	total := 0.0
	flushAdj := func() {
		if a := math1000(pendingAdj); a != 0 {
			b.WriteString(" " + num(a) + " ")
		}
		pendingAdj = 0
	}
	cur := f
	for _, g := range glyphs {
		in, code := f.code(g)
		if in != cur {
			flushAdj()
			c.useFont(in)
			b.WriteString("] TJ " + Format(in.resName()) + " " + num(size) + " Tf [")
			cur = in
		}
		if r := g.YOffset * size / upm; r != rise {
			flushAdj()
			b.WriteString("] TJ " + num(r) + " Ts [")
			rise = r
		}
		pendingAdj -= g.XOffset * f.scale
		flushAdj()
		fmt.Fprintf(&b, "<%04X>", code)
		adv := f.sf.AdvanceWidth(g.ID)
		// PDF advances by the glyph's width; correct to XAdvance and
		// undo the offset.
		pendingAdj += (float64(adv) - g.XAdvance + g.XOffset) * f.scale
		total += g.XAdvance
	}
	b.WriteString("] TJ")
	if rise != 0 {
		b.WriteString(" 0 Ts")
	}
	b.WriteString(" ET")
	c.op(b.String())
	return total * size / upm
}

func math1000(v float64) float64 {
	r := float64(int64(v*100+copysign(0.5, v))) / 100
	if r > -0.005 && r < 0.005 {
		return 0
	}
	return r
}

func copysign(a, b float64) float64 {
	if b < 0 {
		return -a
	}
	return a
}

// write writes the font objects (at Close, once all glyphs are known).
func (f *Font) write(w *Writer) error {
	if f.std != "" {
		w.writeObject(f.ref, Dict{"Type": Name("Font"), "Subtype": Name("Type1"), "BaseFont": Name(f.std), "Encoding": Name("WinAnsiEncoding")})
		return nil
	}
	if f.whole && !f.used {
		return nil // no page names it: do not write the whole file for nothing
	}
	codes := make([]uint16, len(f.order))
	for i := range codes {
		codes[i] = uint16(i)
	}
	glyphOf := func(code uint16) sfnt.GlyphID { return f.order[code] }
	var sub []byte
	var err error
	id := fmt.Sprint(f.psName, f.order)
	if f.copyOf {
		id += fmt.Sprint(" ", f.index) // the same glyphs, other texts
	}
	switch nc := f.sf.NormalizedCoords(); {
	case f.whole:
		// The file is written once however many PDF fonts use it.
		if _, ok := w.wholeFiles[f.sf]; !ok {
			sub = wholeFont(f.sf)
		}
	case nc != nil:
		sub, err = f.sf.SubsetInstance(f.order)
		id += fmt.Sprint(nc) // two instances need two names
	default:
		sub, _, err = f.sf.SubsetRenumbered(f.order)
	}
	if err != nil {
		return fmt.Errorf("pdf: subsetting font %s: %w", f.psName, err)
	}
	h := md5.Sum([]byte(id))
	var tag [6]byte
	for i := range tag {
		tag[i] = 'A' + h[i]%26
	}
	base := Name(string(tag[:]) + "+" + f.psName)
	if f.whole {
		base = Name(f.psName) // a tag says the font is a subset
	}

	var fileRef Ref
	written := false
	if f.whole {
		fileRef, written = w.wholeFiles[f.sf]
	}
	if !written {
		fileRef = w.alloc()
		if f.sf.IsCFF() {
			w.writeStream(fileRef, Dict{"Subtype": Name("OpenType")}, sub, true)
		} else {
			w.writeStream(fileRef, Dict{"Length1": len(sub)}, sub, true)
		}
		if f.whole {
			if w.wholeFiles == nil {
				w.wholeFiles = map[*sfnt.Font]Ref{}
			}
			w.wholeFiles[f.sf] = fileRef
		}
	}
	desc := Dict{}
	if f.sf.IsCFF() {
		desc["FontFile3"] = fileRef
	} else {
		desc["FontFile2"] = fileRef
	}
	m := f.sf.Metrics()
	st := f.sf.Style()
	flags := 4 // symbolic: glyphs outside the standard Latin set
	if st.FixedPitch {
		flags |= 1
	}
	if st.Italic {
		flags |= 64
	}
	capH := m.CapHeight
	if capH == 0 {
		capH = m.Ascent * 7 / 10
	}
	sc := func(v int) float64 { return float64(int(float64(v)*f.scale + 0.5*sign(v))) }
	desc["Type"] = Name("FontDescriptor")
	desc["FontName"] = base
	desc["Flags"] = flags
	desc["FontBBox"] = Array{sc(m.Bounds[0]), sc(m.Bounds[1]), sc(m.Bounds[2]), sc(m.Bounds[3])}
	desc["ItalicAngle"] = st.ItalicAngle
	desc["Ascent"] = sc(m.Ascent)
	desc["Descent"] = sc(m.Descent)
	desc["CapHeight"] = sc(capH)
	desc["StemV"] = 10 + 220*(st.Weight-50)/900
	descRef := w.alloc()
	w.writeObject(descRef, desc)

	// Widths, grouped into runs of consecutive codes.
	var wArr Array
	for i := 0; i < len(codes); {
		j := i
		var ws Array
		for j < len(codes) && (j == i || codes[j] == codes[j-1]+1) {
			adv := f.sf.AdvanceWidth(glyphOf(codes[j]))
			ws = append(ws, float64(int(float64(adv)*f.scale+0.5)))
			j++
		}
		wArr = append(wArr, int(codes[i]), ws)
		i = j
	}
	cidFont := Dict{
		"Type":           Name("Font"),
		"BaseFont":       base,
		"CIDSystemInfo":  Dict{"Registry": String("Adobe"), "Ordering": String("Identity"), "Supplement": 0},
		"FontDescriptor": descRef,
		"W":              wArr,
	}
	if f.sf.IsCFF() {
		cidFont["Subtype"] = Name("CIDFontType0")
	} else {
		cidFont["Subtype"] = Name("CIDFontType2")
		cidFont["CIDToGIDMap"] = Name("Identity")
		if f.whole {
			// A subset's glyphs are numbered by code; the whole font's
			// are not.
			m := make([]byte, 0, 2*len(f.order))
			for _, g := range f.order {
				m = binary.BigEndian.AppendUint16(m, uint16(g))
			}
			mapRef := w.alloc()
			w.writeStream(mapRef, nil, m, true)
			cidFont["CIDToGIDMap"] = mapRef
		}
	}
	cidRef := w.alloc()
	w.writeObject(cidRef, cidFont)
	tuRef := w.alloc()
	w.writeStream(tuRef, nil, toUnicodeCMap(codes, f.text), true)
	w.writeObject(f.ref, Dict{
		"Type": Name("Font"), "Subtype": Name("Type0"), "BaseFont": base,
		"Encoding": Name("Identity-H"), "DescendantFonts": Array{cidRef}, "ToUnicode": tuRef,
	})
	return nil
}

func sign(v int) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// toUnicodeCMap writes a ToUnicode CMap for two-byte codes.
func toUnicodeCMap(codes []uint16, text map[uint16]string) []byte {
	var b bytes.Buffer
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	var entries []string
	for _, c := range codes {
		t := text[c]
		if t == "" || !utf8.ValidString(t) {
			continue
		}
		var hex strings.Builder
		for _, u := range utf16.Encode([]rune(t)) {
			fmt.Fprintf(&hex, "%04X", u)
		}
		entries = append(entries, fmt.Sprintf("<%04X> <%s>", c, hex.String()))
	}
	for len(entries) > 0 {
		n := min(100, len(entries))
		fmt.Fprintf(&b, "%d beginbfchar\n%s\nendbfchar\n", n, strings.Join(entries[:n], "\n"))
		entries = entries[n:]
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return b.Bytes()
}
