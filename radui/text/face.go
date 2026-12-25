package text

import (
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radlib/unicode/width"
)

// Face is a list of fonts at one size: the first font is the primary one,
// and characters it lacks are taken from the others in order. Sizes and
// every measurement derived from a face are in logical pixels (the units
// drawing code uses before the window's HiDPI scale is applied).
//
// A Face holds no cache, so changing its fields takes effect at the next
// call; layouts made earlier keep their glyphs.
type Face struct {
	// Fonts are the primary font, then the fallbacks.
	Fonts []*Font
	Size  float64 // em size in logical pixels
	// TabWidth is how wide a tab is, in spaces; 0 means 4. A tab
	// advances by that much, so tabs at the start of a line (indentation)
	// line up; tabs after other text do not snap to tab stops.
	TabWidth float64
}

// NewFace returns a face of the given em size using fonts in fallback
// order.
func NewFace(size float64, fonts ...*Font) *Face {
	return &Face{Fonts: fonts, Size: size}
}

// Metrics are vertical font metrics in logical pixels. Ascent and Descent
// are both positive distances from the baseline.
type Metrics struct {
	// Ascent and Descent are the distances above and below the
	// baseline, LineGap the extra space the font asks for between lines.
	Ascent, Descent, LineGap float64
	CapHeight, XHeight       float64 // 0 when the font does not say
}

// LineHeight is the baseline-to-baseline distance.
func (m Metrics) LineHeight() float64 { return m.Ascent + m.Descent + m.LineGap }

// Metrics returns the primary font's metrics at the face's size.
func (f *Face) Metrics() Metrics {
	if len(f.Fonts) == 0 {
		return Metrics{}
	}
	return f.fontMetrics(f.Fonts[0])
}

func (f *Face) fontMetrics(fo *Font) Metrics {
	d := fo.atSize(f.Size).data()
	m := d.metrics
	k := f.Size / d.upem
	return Metrics{
		Ascent:    float64(m.Ascent) * k,
		Descent:   -float64(m.Descent) * k,
		LineGap:   float64(m.LineGap) * k,
		CapHeight: float64(m.CapHeight) * k,
		XHeight:   float64(m.XHeight) * k,
	}
}

// Glyph is one positioned glyph of shaped text.
type Glyph struct {
	// Font is the font the glyph comes from (a fallback, possibly) and
	// ID the glyph in it. For a font that is fitted to its size, such as
	// San Francisco, it is not the Font of Face.Fonts but its instance
	// for this size. Advance is how far the pen moves after it.
	Font    *Font
	ID      sfnt.GlyphID
	X, Y    float64 // where to draw it, relative to the start of the run, y down
	Advance float64
	Cluster int // byte offset in the source string of the character it shows
	r       rune
	dx      float64 // X minus the pen position: the shaper's offset (marks), and lean
	lean    float64 // part of dx that keeps a raised glyph in place in a slanted font
}

// Run is a shaped stretch of text in one direction. Glyphs are in visual
// (left to right) order.
type Run struct {
	// Glyphs are the run's glyphs; Advance is the run's width, Start and
	// End its source bytes, RTL whether it reads right to left.
	Glyphs     []Glyph
	Size       float64 // em size the glyphs were shaped at
	X          float64 // offset of the run from the start of its line
	Advance    float64
	Start, End int // byte range in the source string
	RTL        bool
	// Span is the index of the rich-text span the run was shaped from
	// (LayoutRich); 0 in plain layouts.
	Span int
}

// Advance returns the width of s shaped left to right on one line.
func (f *Face) Advance(s string) float64 {
	return f.Shape(s, false).Advance
}

// Shape converts s to positioned glyphs with the OpenType shaper
// (radlib-go font/shape): ligatures, contextual forms, Arabic joining,
// kerning and mark positioning, with font fallback per grapheme
// cluster. When rtl is set the glyphs come out in visual order for
// right-to-left display, with mirrored brackets. Shape does no bidi
// reordering itself; Layout does that.
func (f *Face) Shape(s string, rtl bool) Run {
	return f.shape(s, 0, len(s), rtl, nil)
}

// item is a stretch of a run in one font and one script.
type item struct {
	font   *Font
	script string
	own    bool // a character of the item has this script; else it is a neighbour's
	a, b   int  // byte range
}

// itemize splits s[start:end] into items at grapheme clusters, by the
// font that shows each cluster and by script. Characters common to
// scripts (spaces, digits, punctuation) and combining marks join the
// script before them, or after them at the start.
func (f *Face) itemize(s string, start, end int, items []item) []item {
	items = items[:0]
	off := start
	for g := range graphemes(s[start:end]) {
		fo := f.pick(g)
		sc := ""
		if c := g[0]; len(g) == 1 && c < 0x80 {
			if c|0x20 >= 'a' && c|0x20 <= 'z' {
				sc = "Latn"
			}
		} else {
			for _, r := range g {
				if c := shape.ScriptOf(r); c != "Zyyy" && c != "Zinh" && c != "Zzzz" {
					sc = c
					break
				}
			}
		}
		own := sc != ""
		if n := len(items); n > 0 {
			last := &items[n-1]
			if last.script == "" && sc != "" {
				last.script = sc // a leading common stretch takes the first script
			}
			if last.font == fo && (sc == "" || sc == last.script) {
				last.b = off + len(g)
				last.own = last.own || sc != ""
				off += len(g)
				continue
			}
			if sc == "" {
				sc = last.script
			}
		}
		items = append(items, item{font: fo, script: sc, own: own, a: off, b: off + len(g)})
		off += len(g)
	}
	return items
}

func (f *Face) tabWidth() float64 {
	if f.TabWidth > 0 {
		return f.TabWidth
	}
	return 4
}

// shapedBytes counts the bytes handed to Face.shape while countShaped is
// set, so tests can check that layout does linear work (radui-go issue
// #106). Production code never sets countShaped, so shape only reads
// a flag that never changes. Tests that read deltas of shapedBytes
// must not run in parallel with other layout in this package.
var (
	countShaped atomic.Bool
	shapedBytes atomic.Int64
)

// shape shapes s[start:end], appending glyphs to buf.
func (f *Face) shape(s string, start, end int, rtl bool, buf []Glyph) Run {
	if countShaped.Load() {
		shapedBytes.Add(int64(max(end-start, 0)))
	}
	if cap(buf) < end-start {
		buf = make([]Glyph, 0, end-start) // usually at most one glyph per byte
	}
	run := Run{Start: start, End: end, RTL: rtl, Size: f.Size, Glyphs: buf[:0]}
	if len(f.Fonts) == 0 || start >= end {
		return run
	}
	items := f.itemize(s, start, end, nil)
	dir := shape.LTR
	if rtl {
		dir = shape.RTL
	}
	runes := make([]rune, 0, end-start)
	offs := make([]int, 0, end-start)
	x := 0.0
	for k := range items {
		it := items[k]
		if rtl {
			it = items[len(items)-1-k] // items in visual order
		}
		runes, offs = runes[:0], offs[:0]
		for i, r := range s[it.a:it.b] {
			switch r {
			case '\t', '\n', '\r', 0x2028, 0x2029, 0x85:
				r = ' ' // line ends are hidden by Layout
			}
			runes = append(runes, r)
			offs = append(offs, it.a+i)
		}
		script := it.script
		if !it.own && it.font.IsColor() {
			// Emoji beside Hebrew or Arabic are not of that script: shaped
			// as such, their sequences come reversed to a font that joins
			// them with morx (Apple Color Emoji), and fall apart.
			script = "Zyyy"
		}
		opt := shape.Options{
			Direction: dir, Script: script,
			BeginningOfText: it.a == 0, EndOfText: it.b == len(s),
			PreContext: contextBefore(s, it.a), PostContext: contextAfter(s, it.b),
			RemoveDefaultIgnorables: true,
		}
		font := it.font.atSize(f.Size)
		k, track := f.Size/font.data().upem, font.tracking(f.Size)
		slant := font.SyntheticSlant()
		for _, g := range shape.Shape(font.shapeFont(), runes, &opt) {
			dx := float64(g.XOffset) * k
			// The Renderer slants a glyph about its own origin, so one
			// that the shaper raised (a mark over its letter) is moved
			// along the slant to stay where the letter is.
			lean := 0.0
			if slant != 0 && g.YOffset != 0 {
				lean = slant * float64(g.YOffset) * k
				dx += lean
			}
			adv := float64(g.XAdvance) * k
			if g.XAdvance != 0 { // not a mark
				adv += track * k
			}
			if s[offs[g.Cluster]] == '\t' {
				adv *= f.tabWidth() // shaped as a space
			}
			run.Glyphs = append(run.Glyphs, Glyph{
				Font: font, ID: g.ID, X: x + dx, Y: -float64(g.YOffset) * k,
				Advance: adv, Cluster: offs[g.Cluster], r: runes[g.Cluster], dx: dx, lean: lean,
			})
			x += adv
		}
	}
	run.Advance = x
	return run
}

// contextBefore and contextAfter return a few characters around an
// item, for the shaper's contextual decisions (Arabic joining across a
// font change).
func contextBefore(s string, a int) []rune {
	var c []rune
	for i := a; i > 0 && len(c) < 5; {
		r, n := utf8.DecodeLastRuneInString(s[:i])
		c = append(c, r)
		i -= n
	}
	for i, j := 0, len(c)-1; i < j; i, j = i+1, j-1 {
		c[i], c[j] = c[j], c[i]
	}
	return c
}

func contextAfter(s string, b int) []rune {
	var c []rune
	for _, r := range s[b:] {
		if len(c) == 5 {
			break
		}
		c = append(c, r)
	}
	return c
}

// pick returns the first font that has every visible character of the
// grapheme cluster g, or failing that the first that has its base
// character, or the primary font.
func (f *Face) pick(g string) *Font {
	if len(g) == 1 && g[0] < 128 {
		b := g[0]
		if b > ' ' && b != 0x7f {
			for _, fo := range f.Fonts {
				if fo.glyph(rune(b)) != 0 {
					return fo
				}
			}
		}
		return f.Fonts[0]
	}
	base, _ := utf8.DecodeRuneInString(g)
	var baseFont, last *Font // last has base, but is not for such text
	// Emoji-style clusters prefer colour fonts and text-style ones
	// (U+FE0E) the others, among the fonts that have them; then any
	// font that does.
	if pres := presentation(g, base); pres != 0 {
		for i, fo := range f.Fonts {
			if i > 0 && fo.pingFang && !cjkText(base) {
				continue
			}
			if pres > 0 && !fo.mayColor() {
				continue
			}
			// hasAll first: a font without g is not read for its colours.
			if fo.hasAll(g) && fo.IsColor() == (pres > 0) {
				return fo
			}
		}
	}
	for i, fo := range f.Fonts {
		if i > 0 && fo.pingFang && !cjkText(base) {
			if last == nil && fo.Has(base) {
				last = fo
			}
			continue
		}
		all := true
		for i, r := range g {
			if fo.Has(r) {
				continue
			}
			if i == 0 {
				if unicode.IsSpace(r) || unicode.IsControl(r) {
					continue
				}
				all = false
				break
			}
			if !ignorable(r) {
				all = false
				break
			}
		}
		if all {
			return fo
		}
		if baseFont == nil && fo.Has(base) {
			baseFont = fo
		}
	}
	if baseFont != nil {
		return baseFont
	}
	if last != nil {
		return last
	}
	return f.Fonts[0]
}

// presentation returns 1 when cluster g, starting with base, should be
// drawn as a colour emoji, -1 when it asks for text style, and 0 when
// either will do: U+FE0F and U+FE0E decide; otherwise the
// Emoji_Presentation property, emoji modifier and ZWJ sequences, and
// regional-indicator flags.
func presentation(g string, base rune) int {
	for _, r := range g {
		switch r {
		case 0xFE0F:
			return 1
		case 0xFE0E:
			return -1
		}
	}
	if width.EmojiPresentation(base) {
		return 1
	}
	if segment.IsExtendedPictographic(base) && strings.ContainsRune(g, 0x200D) {
		return 1
	}
	// The decoded size, not utf8.RuneLen(base): an invalid byte decodes
	// to U+FFFD, whose encoding is longer (radui-go issue #110).
	_, n := utf8.DecodeRuneInString(g)
	for _, r := range g[n:] {
		if r >= 0x1F3FB && r <= 0x1F3FF { // skin tone modifiers
			return 1
		}
	}
	return 0
}

// hasAll reports whether fo has every visible character of g.
func (fo *Font) hasAll(g string) bool {
	for i, r := range g {
		if fo.Has(r) || ignorable(r) || (i == 0 && (unicode.IsSpace(r) || unicode.IsControl(r))) {
			continue
		}
		return false
	}
	return true
}

// ignorable reports default-ignorable code points that may be dropped when
// a font has no glyph for them.
func ignorable(r rune) bool {
	switch {
	case r == 0x200C || r == 0x200D || r == 0x2060 || r == 0xFEFF || r == 0x00AD:
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return true // variation selectors
	case r >= 0x200E && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true // bidi controls
	case r >= 0xE0000 && r <= 0xE007F:
		return true // tags
	}
	return false
}
