package svg

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/gfx/colorglyph"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// The layout follows resvg's (usvg's text module), which matches
// Chrome in most cases: each chunk is split into bidi runs, each run
// into items of one font, script and shaping setting, the items are
// shaped with font/shape, and the glyph clusters are placed along the
// baseline with letter and word spacing, dx/dy shifts, rotation and the
// text anchor.

// spanStyle is the computed style of one text element's characters.
type spanStyle struct {
	s        *cascade.Style
	size     float64
	req      FontRequest
	reqKey   string
	face     *sfnt.Font // the first family's face; nil when none exists
	raw      *sfnt.Font // face before variable font axes are applied
	features []shape.Feature
	shapeKey string // features and language, to merge spans into items
	letter   float64
	word     float64
	visible  bool
	anchor   string  // of the left end, whatever the direction
	opacity  float64 // see textInh
	embeds   []embedding
	// Baseline: the shifts from baseline-shift on the element and its
	// ancestors inside the text element (see textInh), and the
	// baselines.
	shiftLen  float64
	sub       int
	super     int
	dominant  string
	alignment string
	// deco holds the styles whose fill and stroke draw the underline,
	// overline and line-through; nil when there is none.
	deco [3]*cascade.Style
	el   int // the element, in the list
	// slant is 1 for font-style italic, 2 for oblique; variations is
	// font-variation-settings as "tag=value;...".
	slant      int
	variations string
	orient     textOrientation // in vertical text
	central    bool            // vertical text with its middle on the line
	// declared is set when a family listed is declared by @font-face.
	declared bool
	// synthBold and synthStyle say what font-synthesis lets the
	// renderer add to a face that lacks it.
	synthBold  bool
	synthStyle bool
}

// textCache holds what a document's text has loaded. SVG images the
// document draws share it.
type textCache struct {
	instances map[instKey]*sfnt.Font
	shapers   map[*sfnt.Font]*shape.Font
	metrics   map[*sfnt.Font]*faceMetrics
	outlines  map[glyphKey][]sfnt.Segment
	colors    map[*sfnt.Font]*colorglyph.Font
	fallback  map[fallbackKey]*sfnt.Font
	primary   map[string]*sfnt.Font   // by request
	used      map[string][]*sfnt.Font // fallback faces found, by request
	scratch   sfnt.Outline
	bold      map[*sfnt.Font]bool // faces whose outlines are bold
	axes      map[*sfnt.Font][]sfnt.Axis
	// What the font properties' values parse to, so that a value that
	// elements inherit, or take from one rule, is read once; and the short
	// names of the long strings in keys (see intern).
	families   map[valueKey][]string
	variations map[valueKey]string
	features   map[featureKey]featureList
	ids        map[string]string

	thick emboldener
	// declared holds the faces that @font-face rules loaded, and their
	// instances; loads counts the fonts the rules tried to load, and
	// ruleSets the documents that have rules.
	declared map[*sfnt.Font]*cssFace
	nFaces   int // faces loaded by rules
	loads    int
	ruleSets int
	vertical map[vertKey]bool // see hasVerticalGlyph
	// asked counts FontSource calls, faces the distinct faces they
	// returned; both are bounded per document, SVG images included
	// (maxFontCalls, maxFaces), since each call can read a font file.
	asked  int
	faces  map[*sfnt.Font]bool
	byFile map[fontKey]*sfnt.Font // a FontSet's files opened so far
	// Text path geometry by shape element and by path data, and the
	// polyline segments made so far (bounded by maxFlowSegs).
	flowByElem map[flowKey]*flowGeom
	flowByData map[string]*flowGeom
	flowSegs   int
	faceList   []*sfnt.Font // the faces found, in order
	// glyphSegsLeft is how many more outline segments the text may
	// draw (glyphSegsPerChar).
	glyphSegsLeft int
	// loadsLeft is how many more glyph outlines may be read, and
	// shapeWork what is left for the rules of fonts (shape.Options.WorkLeft):
	// a document can bring fonts made to be slow.
	loadsLeft int
	shapeWork int
}

// Per-document bounds on font lookups, shared with the SVG images a
// document draws. Past them, characters use the faces already found.
const (
	maxFontCalls = 4096
	maxFaces     = 64 // font files a document may open
	maxInstances = 64
	maxFamilies  = 16
	// maxFamilyName is the longest family name looked for, in bytes.
	maxFamilyName = 256
)

// glyphSegsPerChar sets the bound on the glyph outline segments a
// document's text draws, SVG images included: this many per character
// MaxTextChars allows.
const glyphSegsPerChar = 32

// shapeWorkPerChar sets the bound on a document's shaping work likewise.
// Ordinary text takes about 10. It bounds the glyphs as well, at about four
// per character and one per character that MaxTextChars allows, since
// shape.Options.WorkLeft pays for growth past that.
const shapeWorkPerChar = 64

// maxGlyphLoads bounds the different glyphs a document draws.
const maxGlyphLoads = 1 << 14

// fontCount is how many faces the document has opened.
func (tc *textCache) fontCount() int { return len(tc.byFile) + len(tc.faces) + tc.nFaces }

// sourceFace calls the FontSource within the document's bounds. For a
// FontSet it keeps each font file it opens for the rest of the
// document, so a document reads at most maxFaces files however its
// requests cycle through fonts.
func (c *conv) sourceFace(req FontRequest, r rune) *sfnt.Font {
	tc := c.textCache()
	if tc.asked >= maxFontCalls {
		return nil
	}
	tc.asked++
	if fs, ok := c.opts.Fonts.(*FontSet); ok {
		k, ok := fs.match(req, r)
		if !ok {
			return nil
		}
		if f, ok := tc.byFile[k]; ok {
			return f
		}
		if tc.fontCount() >= maxFaces {
			return nil
		}
		f := fs.load(k)
		tc.byFile[k] = f
		if f != nil {
			tc.faceList = append(tc.faceList, f)
		}
		return f
	}
	f := c.opts.Fonts.Face(req, r)
	if f != nil && !tc.faces[f] {
		if tc.fontCount() >= maxFaces {
			return nil
		}
		tc.faces[f] = true
		tc.faceList = append(tc.faceList, f)
	}
	return f
}

// valueKey names a computed value by its slice, which elements share and
// nothing changes; the key holds it, so no other value takes its place.
type valueKey struct {
	first *css.Value
	n     int
}

func keyOf(vs []css.Value) valueKey {
	if len(vs) == 0 {
		return valueKey{}
	}
	return valueKey{&vs[0], len(vs)}
}

// intern gives equal strings one short name, so that a long font list or
// feature list is not copied into the keys of every element and hashed for
// every character.
func (tc *textCache) intern(s string) string {
	id, ok := tc.ids[s]
	if !ok {
		id = strconv.Itoa(len(tc.ids))
		tc.ids[s] = id
	}
	return id
}

type instKey struct {
	f                     *sfnt.Font
	weight, stretch, opsz float64
	slant                 int    // 0 normal, 1 italic, 2 oblique
	variations            string // font-variation-settings, as "tag=value;..."
}

type glyphKey struct {
	f  *sfnt.Font
	id sfnt.GlyphID
}

type fallbackKey struct {
	req  string
	r    rune
	pres emojiPres
}

func (c *conv) textCache() *textCache {
	if c.tcache == nil {
		c.tcache = &textCache{
			instances:  map[instKey]*sfnt.Font{},
			shapers:    map[*sfnt.Font]*shape.Font{},
			metrics:    map[*sfnt.Font]*faceMetrics{},
			outlines:   map[glyphKey][]sfnt.Segment{},
			bold:       map[*sfnt.Font]bool{},
			axes:       map[*sfnt.Font][]sfnt.Axis{},
			families:   map[valueKey][]string{},
			variations: map[valueKey]string{},
			features:   map[featureKey]featureList{},
			ids:        map[string]string{},
			declared:   map[*sfnt.Font]*cssFace{},
			colors:     map[*sfnt.Font]*colorglyph.Font{},
			fallback:   map[fallbackKey]*sfnt.Font{},
			primary:    map[string]*sfnt.Font{},
			used:       map[string][]*sfnt.Font{},
			faces:      map[*sfnt.Font]bool{},
			byFile:     map[fontKey]*sfnt.Font{},
			vertical:   map[vertKey]bool{},
			flowByElem: map[flowKey]*flowGeom{},
			flowByData: map[string]*flowGeom{},
		}
		switch t := c.opts.MaxTextChars; {
		case t < 0 || t > math.MaxInt/shapeWorkPerChar:
			c.tcache.glyphSegsLeft = math.MaxInt
			c.tcache.shapeWork = math.MaxInt
			c.tcache.loadsLeft = math.MaxInt
		default:
			if t == 0 {
				t = defaultMaxTextChars
			}
			c.tcache.glyphSegsLeft = t * glyphSegsPerChar
			c.tcache.shapeWork = t * shapeWorkPerChar
			c.tcache.loadsLeft = max(maxGlyphLoads, t/8)
		}
	}
	return c.tcache
}

// spanStyle computes the style of element i's characters, or nil when
// they are not drawn (a font size that is not positive).
func (c *conv) spanStyle(d *textDoc, i int) *spanStyle {
	el := d.els[i]
	s := el.s
	st := &spanStyle{s: s, el: i, size: numPx(s.Value("font-size"), 16)}
	if !(st.size > 0) || math.IsInf(st.size, 0) {
		return nil
	}
	tc := c.textCache()
	family := s.Value("font-family")
	families, ok := tc.families[keyOf(family)]
	if !ok {
		families = fontFamilies(family)
		tc.families[keyOf(family)] = families
	}
	st.req = FontRequest{
		Families: slices.Clone(families), // a FontSource gets it
		Weight:   int(math.Round(numPx(s.Value("font-weight"), 400))),
		Stretch:  fontStretch(s.Value("font-width")),
		Lang:     d.inh[i].lang,
	}
	switch ident(s, "font-style") {
	case "italic":
		st.req.Italic, st.slant = true, 1
	case "oblique":
		st.req.Italic, st.slant = true, 2
	}
	settings := s.Value("font-variation-settings")
	variations, ok := tc.variations[keyOf(settings)]
	if !ok {
		variations = fontVariations(settings)
		tc.variations[keyOf(settings)] = variations
	}
	st.variations = variations
	st.synthBold = st.req.Weight >= boldThreshold && ident(s, "font-synthesis-weight") != "none"
	switch ident(s, "font-synthesis-style") {
	case "none":
	case "oblique-only":
		st.synthStyle = st.slant == 2
	default:
		st.synthStyle = st.slant != 0
	}
	// No name or language has a NUL, so no two requests share a key.
	st.reqKey = tc.intern(strings.Join(st.req.Families, "\x00")) + "|" + strconv.Itoa(st.req.Weight) + "|" +
		strconv.FormatFloat(st.req.Stretch, 'g', -1, 64) + "|" + strconv.FormatBool(st.req.Italic) + "|" + st.req.Lang + "\x00"
	if fr := c.fontRules(); fr != nil && fr.declares(st.req.Families) {
		// Its faces are this document's own, so is what is cached of them.
		st.declared = true
		st.reqKey += "|" + strconv.Itoa(fr.id) + "|" + strconv.Itoa(st.slant)
	}
	// Like browsers and resvg, a family list that names nothing
	// installed falls back to serif.
	face, ok := tc.primary[st.reqKey]
	if !ok {
		primary := st.req
		primary.Families = append(append([]string(nil), st.req.Families...), "serif")
		face = c.askFace(primary, 0, st.slant)
		if face == nil && len(tc.faceList) > 0 && (tc.asked >= maxFontCalls || tc.fontCount() >= maxFaces) {
			// Past the document's bounds: the first face found.
			face = tc.faceList[0]
		}
		tc.primary[st.reqKey] = face
	}
	st.raw = face
	st.face = c.instance(face, st)
	st.size *= c.sizeAdjust(s, st.face)
	fl := c.textFeatures(d, i)
	st.features = fl.features
	st.shapeKey = fl.key + "|" + st.req.Lang
	st.letter = c.spacing(s, "letter-spacing", st)
	st.word = c.spacing(s, "word-spacing", st)
	st.visible = ident(s, "visibility") == "visible"
	st.anchor = ident(s, "text-anchor")
	if ident(s, "direction") == "rtl" {
		switch st.anchor {
		case "start":
			st.anchor = "end"
		case "end":
			st.anchor = "start"
		}
	}
	st.opacity, st.embeds = d.inh[i].opacity, d.inh[i].embeds
	if d.line != lineAcross {
		st.orient = orientation(s)
		st.central = st.orient != orientSideways
	}

	in := &d.inh[i]
	st.shiftLen, st.sub, st.super = in.shiftLen, in.sub, in.super
	st.dominant = in.dominant
	if st.dominant == "" {
		st.dominant = ident(s, "dominant-baseline")
	}
	st.alignment = in.alignment
	if st.alignment == "" {
		st.alignment = ident(s, "alignment-baseline")
	}
	st.deco = in.deco
	return st
}

// sizeAdjust is the factor for the font size from font-size-adjust, which
// asks for lower-case letters (or another part of the font) of a given
// height, whatever the font.
func (c *conv) sizeAdjust(s *cascade.Style, f *sfnt.Font) float64 {
	metric, want := "", 0.0
	for _, v := range s.Value("font-size-adjust") {
		switch v.Type {
		case css.Ident:
			metric = strings.ToLower(v.Value)
		case css.Number:
			want = v.Num
		}
	}
	if want <= 0 || f == nil {
		return 1 // none, or from-font, which is the font as it is
	}
	advance := func(r rune) float64 { return float64(f.AdvanceWidth(f.GlyphIndex(r))) }
	m := c.faceMetrics(f)
	has := 0.0
	switch metric {
	case "", "ex-height":
		has = m.xHeight
	case "cap-height":
		has = float64(f.Metrics().CapHeight)
	case "ch-width":
		has = advance('0')
	case "ic-width":
		has = advance('\u6c34')
	}
	if has <= 0 {
		return 1
	}
	return want * m.upem / has
}

// textInh is what a text element takes from its ancestors, worked out
// top-down once per element so that deep nesting stays linear.
type textInh struct {
	// baseline-shift adds up from the element to the text element:
	// lengths in px and counts of sub and super.
	shiftLen   float64
	sub, super int
	// dominant-baseline and alignment-baseline from attributes, for
	// SVG 1.1 values that CSS does not accept; "" for none.
	dominant, alignment string
	// deco holds the styles whose paint draws the underline, overline
	// and line-through: those of the innermost element that declares the
	// decoration, which may be outside the text element.
	deco    [3]*cascade.Style
	lang    string
	kernOff bool
	flow    *flowPath // the enclosing textPath's path
	// opacity is that of the elements inside the text element. The text
	// element's own is its group's.
	opacity float64
	embeds  []embedding // for unicode-bidi, from the text element inwards
}

var decoNames = [3]string{"underline", "overline", "line-through"}

// An embedding is the characters that unicode-bidi puts around the text of
// an element.
type embedding struct {
	el        int
	open, end string
}

// maxEmbeds is how deep embeddings go. unicode/bidi stops at 125 levels.
const maxEmbeds = 128

// bidiControls returns the control characters for an element's
// unicode-bidi, as CSS Writing Modes defines it. The text element itself is
// a paragraph, which direction applies to as it is.
func bidiControls(s *cascade.Style, whole bool) (open, end string) {
	const (
		lre, rle, pdf, lro, rlo = "\u202a", "\u202b", "\u202c", "\u202d", "\u202e"
		lri, rli, fsi, pdi      = "\u2066", "\u2067", "\u2068", "\u2069"
	)
	pick := func(ltr, rtl string) string {
		if ident(s, "direction") == "rtl" {
			return rtl
		}
		return ltr
	}
	switch v := ident(s, "unicode-bidi"); {
	case v == "bidi-override", v == "isolate-override" && whole:
		return pick(lro, rlo), pdf
	case v == "isolate-override":
		return pick(lri, rli) + pick(lro, rlo), pdf + pdi
	case whole:
	case v == "embed":
		return pick(lre, rle), pdf
	case v == "isolate":
		return pick(lri, rli), pdi
	case v == "plaintext":
		return fsi, pdi
	}
	return "", ""
}

// inherit fills d.inh.
func (c *conv) inherit(d *textDoc) {
	d.inh = make([]textInh, len(d.els))
	for i, el := range d.els {
		in := &d.inh[i]
		if el.parent >= 0 {
			*in = d.inh[el.parent]
			in.opacity *= unitValue(el.s, "opacity")
		} else {
			in.opacity = 1
			// The text element: what comes from outside it.
			if p := el.e.parent; p != nil {
				in.lang, _ = c.inherited(p, ancLang)
				in.dominant, _ = c.inherited(p, ancDominant)
			}
			in.deco = c.decorations(el.s.Parent())
		}
		if open, end := bidiControls(el.s, el.parent < 0); open != "" && len(in.embeds) < maxEmbeds {
			in.embeds = append(slices.Clip(in.embeds), embedding{i, open, end})
		}
		in.alignment = ""
		if v, ok := el.e.attr("alignment-baseline"); ok {
			v = strings.ToLower(strings.TrimSpace(v))
			if v == "inherit" {
				v = "" // the cascade has the parent's value
				if el.parent >= 0 {
					v = d.inh[el.parent].alignment
				}
			}
			in.alignment = v
		}
		if v, ok := el.e.attr("dominant-baseline"); ok {
			switch v = strings.ToLower(strings.TrimSpace(v)); v {
			case "inherit":
			case "no-change":
				if el.parent < 0 {
					in.dominant = "auto"
				}
			default:
				in.dominant = v
			}
		}
		if v, ok := el.e.Attrib(XMLNS, "lang"); ok {
			in.lang = strings.TrimSpace(v)
		} else if v, ok := el.e.attr("lang"); ok {
			in.lang = strings.TrimSpace(v)
		}
		// The SVG 1.1 kerning attribute: 0 turns kerning off.
		if v, ok := el.e.attr("kerning"); ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "px")), 64)
			in.kernOff = err == nil && f == 0
		}
		if el.path {
			in.flow = el.flow
		}
		if v, ok := el.e.attr("textLength"); ok {
			if l, ok := c.attrLength(v, el.s, axisOther); ok && l >= 0 && !math.IsInf(l, 0) {
				d.els[i].textLength = l
				la, _ := el.e.attr("lengthAdjust")
				d.els[i].glyphsToo = strings.TrimSpace(la) == "spacingAndGlyphs"
				d.els[i].hasLength = true
			}
		}
		for k, name := range decoNames {
			if hasDecoration(el.s, name) {
				in.deco[k] = el.s
			}
		}
		vs := css.TrimWhitespace(el.s.Value("baseline-shift"))
		if len(vs) != 1 {
			continue
		}
		switch v := vs[0]; v.Type {
		case css.Ident:
			switch strings.ToLower(v.Value) {
			case "sub":
				in.sub++
			case "super":
				in.super++
			}
		case css.Percentage:
			in.shiftLen += numPx(el.s.Value("font-size"), 16) * v.Num / 100
		default:
			if n, ok := c.lengthOf(v, el.s, axisOther); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
				in.shiftLen += n
			}
		}
	}
}

// hasDecoration reports whether a style's own text-decoration-line
// includes name.
func hasDecoration(s *cascade.Style, name string) bool {
	for _, v := range cssIdents(s.Value("text-decoration-line")) {
		if v == name {
			return true
		}
	}
	return false
}

// spacing reads letter-spacing or word-spacing, whose ch and ex are the
// font's.
func (c *conv) spacing(s *cascade.Style, name string, st *spanStyle) float64 {
	c.unitFace = st.face
	defer func() { c.unitFace = nil }()
	vs := css.TrimWhitespace(s.Value(name))
	if len(vs) != 1 {
		return 0
	}
	v := vs[0]
	if n, ok := c.lengthOf(v, s, axisOther); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
		return n
	}
	return 0
}

// fontFamilies splits a font-family value into names.
func fontFamilies(vs []css.Value) []string {
	var out []string
	var cur []string
	seen := map[string]bool{}
	add := func(name string) {
		if len(name) > maxFamilyName {
			return // hashed for every character
		}
		if k := strings.ToLower(name); !seen[k] && len(out) < maxFamilies {
			seen[k] = true
			out = append(out, name)
		}
	}
	flush := func() {
		if len(cur) > 0 {
			add(strings.Join(cur, " "))
			cur = nil
		}
	}
	for _, v := range vs {
		switch v.Type {
		case css.Ident:
			cur = append(cur, v.Value)
		case css.String:
			flush()
			add(v.Value)
		case css.Comma:
			flush()
		}
	}
	flush()
	return out
}

// fontStretch is font-stretch as a percentage.
func fontStretch(vs []css.Value) float64 {
	vs = css.TrimWhitespace(vs)
	if len(vs) != 1 {
		return 100
	}
	v := vs[0]
	if v.Type == css.Percentage && v.Num >= 0 {
		return v.Num
	}
	switch strings.ToLower(v.Value) {
	case "ultra-condensed":
		return 50
	case "extra-condensed":
		return 62.5
	case "condensed":
		return 75
	case "semi-condensed":
		return 87.5
	case "semi-expanded":
		return 112.5
	case "expanded":
		return 125
	case "extra-expanded":
		return 150
	case "ultra-expanded":
		return 200
	}
	return 100
}

// numericFeatures maps font-variant-numeric values to features.
var numericFeatures = map[string]string{
	"lining-nums": "lnum", "oldstyle-nums": "onum", "proportional-nums": "pnum",
	"tabular-nums": "tnum", "diagonal-fractions": "frac", "stacked-fractions": "afrc",
	"ordinal": "ordn", "slashed-zero": "zero",
}

// featureKey is what an element's features come from.
type featureKey struct {
	caps              string
	kern              bool
	numeric, settings valueKey
}

// featureList is the features of an element, shared by those that have the
// same ones, and a short name for them.
type featureList struct {
	features []shape.Feature
	key      string
}

// textFeatures returns the OpenType features of element i.
func (c *conv) textFeatures(d *textDoc, i int) featureList {
	s := d.els[i].s
	caps := ident(s, "font-variant-caps")
	kern := ident(s, "font-kerning") != "none" && !d.inh[i].kernOff
	numeric, settings := s.Value("font-variant-numeric"), s.Value("font-feature-settings")
	k := featureKey{caps, kern, keyOf(numeric), keyOf(settings)}
	tc := c.textCache()
	fl, ok := tc.features[k]
	if !ok {
		fl.features = readFeatures(caps, kern, numeric, settings)
		var b strings.Builder
		for _, f := range fl.features {
			b.WriteString(f.Tag + "=" + strconv.Itoa(int(f.Value)) + ";")
		}
		fl.key = tc.intern(b.String())
		tc.features[k] = fl
	}
	return fl
}

// maxTextFeatures bounds the features of an element: fonts have a few
// dozen, and each one costs for every run of text shaped.
const maxTextFeatures = 256

// readFeatures collects the features of small caps, kerning,
// font-variant-numeric and font-feature-settings, which wins.
func readFeatures(caps string, kern bool, numeric, vs []css.Value) []shape.Feature {
	var fs []shape.Feature
	at := map[string]int{} // where each tag is in fs
	set := func(tag string, v uint32) {
		if k, ok := at[tag]; ok {
			fs[k].Value = v
		} else if len(fs) < maxTextFeatures {
			at[tag] = len(fs)
			fs = append(fs, shape.Feature{Tag: tag, Value: v})
		}
	}
	switch caps {
	case "small-caps":
		set("smcp", 1)
	case "all-small-caps":
		set("smcp", 1)
		set("c2sc", 1)
	}
	if !kern {
		set("kern", 0)
	}
	for _, v := range cssIdents(numeric) {
		if t, ok := numericFeatures[v]; ok {
			set(t, 1)
		}
	}
	var tag string
	val := uint32(1)
	var settings []shape.Feature
	valid := true
	flush := func() {
		if tag != "" || val != 1 {
			if !validTag(tag) {
				valid = false
			}
			settings = append(settings, shape.Feature{Tag: tag, Value: val})
		}
		tag, val = "", 1
	}
	for _, v := range vs {
		switch v.Type {
		case css.String:
			tag = v.Value
		case css.Number:
			if v.Num >= 0 && v.Num <= 1<<16 {
				val = uint32(v.Num)
			}
		case css.Ident:
			switch strings.ToLower(v.Value) {
			case "on":
				val = 1
			case "off":
				val = 0
			}
		case css.Comma:
			flush()
		}
	}
	flush()
	if valid { // one bad tag makes the declaration invalid
		for _, f := range settings {
			set(f.Tag, f.Value)
		}
	}
	return fs
}

// fontVariations reads font-variation-settings ("'wght' 700, ...") as
// "tag=value;..." sorted by tag; an invalid value gives "".
func fontVariations(vs []css.Value) string {
	m := map[string]float64{}
	var tag string
	var num float64
	n := 0 // tokens of the current item: tag, then number
	end := func() bool {
		if n != 2 || !validTag(tag) {
			return false
		}
		m[tag] = num
		n = 0
		return true
	}
	for _, v := range vs {
		switch v.Type {
		case css.Whitespace:
		case css.String:
			if n != 0 {
				return ""
			}
			tag, n = v.Value, 1
		case css.Number:
			if n != 1 || math.IsNaN(v.Num) || math.IsInf(v.Num, 0) {
				return ""
			}
			num, n = v.Num, 2
		case css.Comma:
			if !end() {
				return ""
			}
		default: // normal, or anything invalid
			return ""
		}
	}
	if !end() || len(m) > 64 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + strconv.FormatFloat(m[k], 'g', -1, 64) + ";")
	}
	return b.String()
}

// validTag reports a four-character OpenType tag of printable ASCII.
func validTag(t string) bool {
	if len(t) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if t[i] < 0x20 || t[i] > 0x7E {
			return false
		}
	}
	return true
}

// axes returns f's variation axes, asked for once per font: Axes reads a
// name for each, too much to do for every character.
func (c *conv) axes(f *sfnt.Font) []sfnt.Axis {
	tc := c.textCache()
	a, ok := tc.axes[f]
	if !ok {
		a = f.Axes()
		tc.axes[f] = a
	}
	return a
}

// instance applies a variable font's weight and width axes.
func (c *conv) instance(f *sfnt.Font, st *spanStyle) *sfnt.Font {
	if f == nil || len(c.axes(f)) == 0 {
		return f
	}
	tc := c.textCache()
	weight, stretch := float64(st.req.Weight), st.req.Stretch
	if d := tc.declared[f]; d != nil {
		// The axes stay within what the rule declares.
		if d.hasWeight {
			weight = min(max(weight, d.weight[0]), d.weight[1])
		}
		if d.hasStretch {
			stretch = min(max(stretch, d.stretch[0]), d.stretch[1])
		}
	}
	opsz := 0.0
	if ident(st.s, "font-optical-sizing") != "none" {
		opsz = math.Round(st.size*4) / 4
	}
	k := instKey{f, weight, stretch, opsz, st.slant, st.variations}
	if in, ok := tc.instances[k]; ok {
		return in
	}
	if len(tc.instances) < maxInstances {
		return c.instanceKey(k)
	}
	// Past the bound, keep weight and width but not the optical size.
	k.opsz = 0
	if in, ok := tc.instances[k]; ok || len(tc.instances) < 2*maxInstances {
		if ok {
			return in
		}
		return c.instanceKey(k)
	}
	return f
}

// instanceKey builds and caches the instance for k.
func (c *conv) instanceKey(k instKey) *sfnt.Font {
	tc := c.textCache()
	if in, ok := tc.instances[k]; ok {
		return in
	}
	loc := map[string]float64{}
	for _, a := range c.axes(k.f) {
		switch a.Tag {
		case "wght":
			loc["wght"] = k.weight
		case "wdth":
			if k.stretch != 100 {
				loc["wdth"] = k.stretch
			}
		case "opsz":
			// font-optical-sizing: auto follows the font size.
			if k.opsz > 0 {
				loc["opsz"] = k.opsz
			}
		case "ital":
			if k.slant == 1 {
				loc["ital"] = 1
			}
		case "slnt":
			if k.slant == 2 {
				loc["slnt"] = -12 // as resvg; CSS's default oblique angle is 14deg
			}
		}
	}
	// font-variation-settings wins over the axes set from properties.
	for _, kv := range strings.Split(k.variations, ";") {
		if t, v, ok := strings.Cut(kv, "="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				loc[t] = f
			}
		}
	}
	in := k.f
	if len(loc) > 0 {
		in = k.f.Instance(loc)
		if d := tc.declared[k.f]; d != nil {
			tc.declared[in] = d
		}
	}
	tc.instances[k] = in
	return in
}

// shows reports whether a font can show a character. As browsers do, the
// shaper draws the spaces that a font lacks with its space, at their own
// widths, and a non-breaking hyphen as a hyphen: small fonts made for one
// document have often neither.
func shows(f *sfnt.Font, r rune) bool {
	if f.GlyphIndex(r) != 0 {
		return true
	}
	switch {
	case r == 0xA0, r >= 0x2000 && r <= 0x200A, r == 0x202F, r == 0x205F, r == 0x3000:
		return f.GlyphIndex(' ') != 0
	case r == 0x2011:
		return f.GlyphIndex(0x2010) != 0
	}
	return false
}

// runeFace picks the face for one character: the span's face when it has
// the character, else a fallback.
//
// prev is the previous character's face, or nil: a character common to
// many scripts (punctuation, digits, spaces) that the span's face lacks
// stays in it when it can, so that it matches the text around it. It
// does not where that would draw a symbol in colour: see fallbackFace.
func (c *conv) runeFace(st *spanStyle, r rune, prev *sfnt.Font) *sfnt.Font {
	// With families from @font-face, each character goes down the list:
	// a face may be for some characters only.
	if !st.declared && st.face != nil && shows(st.face, r) {
		return st.face
	}
	if !st.declared && prev != nil && prev != st.face && shows(prev, r) && !c.isColor(prev, r) {
		switch shape.ScriptOf(r) {
		case "Zyyy", "Zinh":
			return prev
		}
	}
	tc := c.textCache()
	k := fallbackKey{st.reqKey, r, presNone}
	raw, ok := tc.fallback[k]
	if !ok {
		raw = c.fallbackFace(st, r)
		tc.fallback[k] = raw
	}
	if raw == nil {
		return st.face // draws the missing glyph
	}
	return c.instance(raw, st)
}

// fallbackFace finds a face, before axes are applied, for a character
// the span's face lacks.
func (c *conv) fallbackFace(st *spanStyle, r rune) *sfnt.Font {
	tc := c.textCache()
	req := st.req
	var f *sfnt.Font
	if st.declared {
		// The rules may have no font for r: then, as for families that are
		// not installed, it is the default serif font's turn.
		req.Families = append(slices.Clip(req.Families), "serif")
		f, req.Families = c.listFace(c.fontRules(), req, r, st.slant)
	}
	uk := st.reqKey + "|" + shape.ScriptOf(r)
	found := f != nil
	if !found {
		// A face already found for this request and script that has r:
		// text in another script asks the FontSource once per script,
		// not once per character.
		for _, g := range tc.used[uk] {
			if shows(g, r) {
				return g
			}
		}
		f = c.sourceFace(req, r)
	}
	if f == nil {
		// Past the document's bounds, any face found so far.
		for _, g := range tc.faceList {
			if shows(g, r) {
				return g
			}
		}
		return nil
	}
	if c.isColor(f, r) {
		// As in Chrome, a symbol that is not an emoji by default is drawn
		// in colour only from a family listed, or when no other font has
		// it. The colour font is not kept for the characters after it.
		if !c.listed(f, st.req.Families) {
			if g := c.emojiFallback(st, r, presText); g != nil {
				return g
			}
		}
		return f
	}
	if !found && f != st.raw {
		tc.used[uk] = append(tc.used[uk], f)
	}
	return f
}

// faceMetrics are a face's metrics in font units.
type faceMetrics struct {
	upem                     float64
	ascent, descent, xHeight float64
	underPos, underThick     float64
	strikePos                float64
	subOff, superOff         float64
	italic                   bool // the face is italic or oblique
}

// faceMetrics reads the metrics resvg uses, with its defaults.
func (c *conv) faceMetrics(f *sfnt.Font) *faceMetrics {
	tc := c.textCache()
	if m, ok := tc.metrics[f]; ok {
		return m
	}
	fm := f.Metrics()
	upem := float64(f.UnitsPerEm())
	if upem <= 0 {
		upem = 1000
	}
	m := &faceMetrics{upem: upem, ascent: float64(fm.Ascent), descent: float64(fm.Descent), italic: f.Style().Italic}
	m.xHeight = float64(fm.XHeight)
	if m.xHeight <= 0 {
		m.xHeight = math.Round((m.ascent - m.descent) * 0.45)
	}
	m.underPos, m.underThick = -math.Trunc(upem/9), math.Trunc(upem/12)
	if p := f.Table("post"); len(p) >= 12 {
		m.underPos = float64(int16(uint16(p[8])<<8 | uint16(p[9])))
		if t := float64(int16(uint16(p[10])<<8 | uint16(p[11]))); t > 0 {
			m.underThick = t
		}
	}
	m.strikePos = math.Trunc(m.xHeight / 2)
	m.subOff, m.superOff = math.Round(upem/5), math.Round(upem/3)
	if o := f.Table("OS/2"); len(o) >= 30 {
		i16 := func(off int) float64 { return float64(int16(uint16(o[off])<<8 | uint16(o[off+1]))) }
		m.subOff, m.superOff, m.strikePos = i16(16), i16(24), i16(28)
	}
	tc.metrics[f] = m
	return m
}

// baselineOffset is how far a baseline name lies above the alphabetic
// baseline, in px, as Chrome and resvg place them.
func (m *faceMetrics) baselineOffset(name string, size float64) float64 {
	k := size / m.upem
	asc, desc := m.ascent*k, m.descent*k
	switch name {
	case "before-edge", "text-before-edge", "text-top":
		return asc
	case "middle":
		return m.xHeight * k / 2
	case "central":
		return asc - (asc-desc)/2
	case "after-edge", "text-after-edge", "text-bottom", "ideographic":
		return desc
	case "hanging":
		return asc * 0.8
	case "mathematical":
		return asc * 0.5
	}
	return 0
}

// placedGlyph is a glyph in its cluster, in px with y down.
type placedGlyph struct {
	face  *sfnt.Font
	id    sfnt.GlyphID
	x, y  float64
	scale float64 // px per font unit
	// oblique slants the glyph: italic was asked for and the face is
	// not italic (synthetic oblique, as browsers do).
	oblique bool
	// bold is how far the outline is thickened on each side, in font
	// units, for bold text in a face that is not (synthetic bold).
	bold float64
}

// cluster is a group of glyphs that cannot be split, with the
// characters they draw.
type cluster struct {
	char    int // the first character, in the chunk
	span    int // index into the chunk's spans
	r       rune
	glyphs  []placedGlyph
	advance float64
	width   float64
	ascent  float64
	descent float64
	xf      gfx.Affine
	turn    gfx.Affine // of the glyphs within the cluster, in vertical text
	shifted bool       // moved apart from the previous cluster (dx, dy, rotate)
	hidden  bool       // off the end of a text path
	// lenSpacing is the spacing textLength added to advance; lenScale
	// the scale along the line that it applies (lengthAdjust
	// spacingAndGlyphs), in advance and width already, 1 when none.
	lenSpacing float64
	lenScale   float64
}

// drawAdvance is the advance in the cluster's own transform, which
// applies lenScale.
func (k *cluster) drawAdvance() float64 {
	return k.advance / k.lenScale
}

// layoutText lays out the chunks into g's children and returns the
// text's bounding box from the font metrics, which is what
// objectBoundingBox units on the text refer to.
func (c *conv) layoutText(d *textDoc, chunks []*textChunk, g *Group) (gfx.Rect, bool) {
	type spanOut struct {
		st      *spanStyle
		glyphs  *gfx.Path
		colors  []Glyph
		deco    [3]*gfx.Path
		visible bool
	}
	var outs []spanOut
	box := emptyBox()
	lastX, lastY := 0.0, 0.0
	var prevFlow *flowPath // the path the previous chunk followed
	prevAlong := 0.0       // and where along it it ended
	shaped := make([][]cluster, len(chunks))
	for i, ch := range chunks {
		shaped[i] = c.shapeChunk(d, ch)
		applySpacing(ch, shaped[i])
	}
	c.adjustLengths(d, chunks, shaped)
	for ci, ch := range chunks {
		x, y := ch.x, ch.y
		if math.IsNaN(x) {
			x = lastX
		}
		if math.IsNaN(y) {
			y = lastY
		}
		if ch.flow != nil {
			// On a path, x and y are offsets along it (x) and do not
			// move the origin.
			x, y = 0, 0
		}
		cl := shaped[ci]
		if len(cl) == 0 {
			continue
		}

		// Each span's clusters, in visual order, its metrics and its
		// baseline offset.
		bySpan := make([][]int, len(ch.spans))
		for i, k := range cl {
			bySpan[k.span] = append(bySpan[k.span], i)
		}
		metrics := make([]*faceMetrics, len(ch.spans))
		baselines := make([]float64, len(ch.spans))
		for si := range ch.spans {
			st := ch.spans[si].st
			if len(bySpan[si]) == 0 {
				continue
			}
			m := c.spanMetrics(st, cl, bySpan[si])
			if m == nil {
				continue
			}
			metrics[si] = m
			k0 := st.size / m.upem
			shift := st.shiftLen - float64(st.sub)*m.subOff*k0 + float64(st.super)*m.superOff*k0
			bl := -shift
			if st.central {
				// The line is on the central baseline.
			} else if st.alignment == "" || st.alignment == "auto" || st.alignment == "baseline" {
				bl += m.baselineOffset(st.dominant, st.size)
			} else {
				bl += m.baselineOffset(st.alignment, st.size)
			}
			baselines[si] = bl
		}
		if ch.flow != nil {
			along := math.NaN()
			if prevFlow == ch.flow {
				along = prevAlong
			}
			endX, endY, endAlong, ok := placeOnPath(d, ch, cl, baselines, along)
			prevFlow, prevAlong = ch.flow, endAlong
			if ok {
				lastX, lastY = endX, endY
			}
		} else {
			endX, endY := placeClusters(d, ch, cl)
			endX, endY = d.line.onPage(endX, endY)
			lastX, lastY = x+endX, y+endY
			prevFlow = nil
		}

		for si := range ch.spans {
			st := ch.spans[si].st
			idx := bySpan[si]
			m := metrics[si]
			if len(idx) == 0 || m == nil {
				continue
			}
			spanXf := gfx.Translate(x, y+baselines[si])
			if ch.flow != nil {
				spanXf = gfx.Identity // the clusters hold the baseline
			} else if d.line != lineAcross {
				spanXf = spanXf.Then(d.line.turn(x, y))
			}
			o := spanOut{st: st, visible: st.visible, glyphs: gfx.NewPath()}
			for _, i := range idx {
				k := &cl[i]
				if k.hidden {
					continue
				}
				adv := k.drawAdvance()
				if adv <= 0 {
					adv = 1
				}
				box.addRect(gfx.Rect{X: 0, Y: -k.ascent, W: adv, H: k.ascent - k.descent}, k.xf.Then(spanXf))
				for _, gl := range k.glyphs {
					xf := k.turn.Then(k.xf).Then(spanXf)
					if cf := c.colorFont(gl.face); cf.IsColorGlyph(gl.id) {
						m := gfx.Translate(gl.x, gl.y)
						if gl.oblique {
							m.C = -syntheticSlant
						}
						o.colors = append(o.colors, Glyph{Font: cf, ID: gl.id, Size: st.size, Transform: m.Then(xf)})
						continue
					}
					c.appendGlyph(o.glyphs, gl, xf)
				}
			}
			k := st.size / m.upem
			thick := m.underThick * k
			lines := [3]float64{-m.underPos * k, -m.ascent * k, -m.strikePos * k}
			if st.central {
				half := (m.ascent - m.descent) * k / 2
				lines = [3]float64{half, -half, 0}
			}
			for di, dy := range lines {
				if st.deco[di] == nil {
					continue
				}
				p := decorationPath(cl, idx, dy, thick, spanXf)
				if p != nil {
					box.addPath(p)
					o.deco[di] = p
				}
			}
			if n := len(outs); n > 0 && outs[n-1].st == st {
				// The same element's characters in the next chunk: one
				// Path for both.
				last := &outs[n-1]
				appendPath(last.glyphs, o.glyphs)
				last.colors = append(last.colors, o.colors...)
				for di := range o.deco {
					if o.deco[di] != nil {
						if last.deco[di] == nil {
							last.deco[di] = o.deco[di]
						} else {
							appendPath(last.deco[di], o.deco[di])
						}
					}
				}
				continue
			}
			outs = append(outs, o)
		}
	}
	if box.empty() {
		return gfx.Rect{}, false
	}
	bbox := box.rect()
	whole := g
	for _, o := range outs {
		if !o.visible {
			continue
		}
		g := whole
		if o.st.opacity < 1 {
			g = &Group{Transform: gfx.Identity, Opacity: o.st.opacity}
			whole.Children = append(whole.Children, g)
		}
		add := func(data *gfx.Path, s *cascade.Style) *Path {
			if data == nil || data.Empty() || !c.spend() {
				return nil
			}
			p := &Path{Data: data}
			c.paintBox(p, nil, s, bbox)
			if p.Fill != nil {
				p.Fill.Rule = gfx.NonZero
			}
			switch ident(d.els[0].s, "text-rendering") {
			case "optimizespeed":
				p.Aliased = true
			}
			g.Children = append(g.Children, p)
			return p
		}
		add(o.deco[0], o.st.deco[0])
		add(o.deco[1], o.st.deco[1])
		p := add(o.glyphs, o.st.s)
		if len(o.colors) > 0 {
			if p == nil {
				p = c.spanPaint(o.st.s, bbox)
			}
			c.colorGlyphNodes(g, o.colors, p)
		}
		add(o.deco[2], o.st.deco[2])
	}
	return bbox, true
}

// spanMetrics returns the metrics for a span's baseline and decorations:
// its face's, else those of the first face its clusters use.
func (c *conv) spanMetrics(st *spanStyle, cl []cluster, idx []int) *faceMetrics {
	if st.face != nil {
		return c.faceMetrics(st.face)
	}
	for _, i := range idx {
		if len(cl[i].glyphs) > 0 {
			return c.faceMetrics(cl[i].glyphs[0].face)
		}
	}
	return nil
}

// decorationPath builds a decoration's rectangles under a span's
// clusters (idx, in visual order), one per run of clusters that are
// next to each other and not shifted apart.
func decorationPath(cl []cluster, idx []int, dy, thick float64, spanXf gfx.Affine) *gfx.Path {
	p := gfx.NewPath()
	var width float64
	var xf gfx.Affine
	flush := func() {
		if width > 0 && thick > 0 {
			m := gfx.Translate(0, dy).Then(xf).Then(spanXf)
			pts := [4]gfx.Point{{X: 0, Y: -thick / 2}, {X: width, Y: -thick / 2}, {X: width, Y: thick / 2}, {X: 0, Y: thick / 2}}
			for i, q := range pts {
				q = m.Apply(q)
				if i == 0 {
					p.MoveTo(q.X, q.Y)
				} else {
					p.LineTo(q.X, q.Y)
				}
			}
			p.Close()
		}
	}
	for n, i := range idx {
		k := &cl[i]
		if k.hidden {
			continue
		}
		if n == 0 || i != idx[n-1]+1 || k.shifted {
			if n > 0 {
				flush()
			}
			width, xf = k.drawAdvance(), k.xf
		} else {
			width += k.drawAdvance()
		}
	}
	flush()
	if p.Empty() {
		return nil
	}
	return p
}

// appendPath appends q's subpaths to p.
func appendPath(p, q *gfx.Path) {
	q.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo:
			p.MoveTo(pts[0].X, pts[0].Y)
		case gfx.PathLineTo:
			p.LineTo(pts[0].X, pts[0].Y)
		case gfx.PathQuadTo:
			p.QuadTo(pts[0].X, pts[0].Y, pts[1].X, pts[1].Y)
		case gfx.PathCubicTo:
			p.CubicTo(pts[0].X, pts[0].Y, pts[1].X, pts[1].Y, pts[2].X, pts[2].Y)
		case gfx.PathClose:
			p.Close()
		}
	})
}

// syntheticSlant is the horizontal shift per unit of height of a
// synthetic oblique, about 14 degrees, as Chrome (Skia) draws it.
const syntheticSlant = 0.25

// appendGlyph adds a glyph's outline to p.
func (c *conv) appendGlyph(p *gfx.Path, gl placedGlyph, xf gfx.Affine) {
	segs := c.glyphOutline(gl.face, gl.id)
	if len(segs) == 0 {
		return
	}
	tc := c.textCache()
	if len(segs) > tc.glyphSegsLeft {
		// Past the outline budget, glyphs are left out.
		tc.glyphSegsLeft = 0
		return
	}
	tc.glyphSegsLeft -= len(segs)
	if gl.bold > 0 {
		segs = tc.thick.embolden(segs, gl.bold)
	}
	m := gfx.Affine{A: gl.scale, D: -gl.scale, E: gl.x, F: gl.y}
	if gl.oblique {
		m.C = gl.scale * syntheticSlant
	}
	m = m.Then(xf)
	pt := func(q sfnt.Point) gfx.Point { return m.Apply(gfx.Point{X: float64(q.X), Y: float64(q.Y)}) }
	open := false
	for _, s := range segs {
		switch s.Op {
		case sfnt.MoveTo:
			if open {
				p.Close()
			}
			q := pt(s.Args[0])
			p.MoveTo(q.X, q.Y)
			open = true
		case sfnt.LineTo:
			q := pt(s.Args[0])
			p.LineTo(q.X, q.Y)
		case sfnt.QuadTo:
			a, b := pt(s.Args[0]), pt(s.Args[1])
			p.QuadTo(a.X, a.Y, b.X, b.Y)
		case sfnt.CubicTo:
			a, b, e := pt(s.Args[0]), pt(s.Args[1]), pt(s.Args[2])
			p.CubicTo(a.X, a.Y, b.X, b.Y, e.X, e.Y)
		}
	}
	if open {
		p.Close()
	}
}

// glyphOutline loads a glyph's outline once per document.
func (c *conv) glyphOutline(f *sfnt.Font, id sfnt.GlyphID) []sfnt.Segment {
	tc := c.textCache()
	k := glyphKey{f, id}
	if s, ok := tc.outlines[k]; ok {
		return s
	}
	if tc.glyphSegsLeft <= 0 || tc.loadsLeft <= 0 {
		return nil
	}
	tc.loadsLeft--
	var segs []sfnt.Segment
	if err := f.LoadGlyph(id, &tc.scratch); err == nil {
		if len(tc.scratch.Segments) > tc.glyphSegsLeft {
			// Past the outline budget, glyphs are left out.
			tc.glyphSegsLeft = 0
			return nil
		}
		segs = append([]sfnt.Segment(nil), tc.scratch.Segments...)
	}
	tc.outlines[k] = segs
	return segs
}

// shapeItem is a run of characters shaped together.
type shapeItem struct {
	start, end int // in the chunk
	face       *sfnt.Font
	span       int // the first character's span
	script     string
	rtl        bool
	central    bool // vertical text with its middle on the line
	upright    bool // and standing upright there
}

// shapeChunk shapes a chunk into clusters in visual order.
func (c *conv) shapeChunk(d *textDoc, ch *textChunk) []cluster {
	rs := ch.runes
	n := len(rs)
	spanOf := make([]int, n)
	for si, sp := range ch.spans {
		for i := sp.start; i < sp.end; i++ {
			spanOf[i] = si
		}
	}
	faces := make([]*sfnt.Font, n)
	c.emojiFaces(ch, rs, spanOf, faces)
	emoji := slices.Clone(faces) // nil for the other characters
	for i, r := range rs {
		if emoji[i] != nil {
			continue
		}
		st := ch.spans[spanOf[i]].st
		if i > 0 && spanOf[i-1] == spanOf[i] && faces[i-1] != nil && joinsPrevious(r) {
			faces[i] = faces[i-1]
			continue
		}
		var prev *sfnt.Font
		if i > 0 && spanOf[i-1] == spanOf[i] && emoji[i-1] == nil {
			prev = faces[i-1]
		}
		faces[i] = c.runeFace(st, r, prev)
	}
	scripts := resolveScripts(rs)
	upright := make([]bool, n)
	if d.line != lineAcross {
		upright = c.uprightRunes(ch, rs, spanOf, faces)
	}

	// Bidi runs, in visual order.
	var text strings.Builder
	byteToRune := make(map[int]int, n+1)
	var embeds []embedding
	for i, r := range rs {
		if next := ch.spans[spanOf[i]].st.embeds; i == 0 || spanOf[i] != spanOf[i-1] {
			same := 0
			for same < len(embeds) && same < len(next) && embeds[same].el == next[same].el {
				same++
			}
			for j := len(embeds) - 1; j >= same; j-- {
				text.WriteString(embeds[j].end)
			}
			for _, e := range next[same:] {
				text.WriteString(e.open)
			}
			embeds = next
		}
		byteToRune[text.Len()] = i
		text.WriteRune(r)
	}
	off := text.Len()
	byteToRune[off] = n
	toRune := func(b int) int {
		for b < off {
			if i, ok := byteToRune[b]; ok {
				return i
			}
			b++
		}
		return n
	}
	dir := bidi.LeftToRight
	if ident(d.els[0].s, "direction") == "rtl" {
		dir = bidi.RightToLeft
	}
	res := bidi.Resolve(text.String(), dir)
	var out []cluster
	for _, p := range res.Paragraphs() {
		for _, run := range res.VisualRuns(p.Start, p.End) {
			a, b := toRune(run.Start), toRune(run.End)
			// An item is what is shaped together. As in browsers, kerning
			// and ligatures don't go past a change of the font or its
			// size; the forms of letters that join do.
			var items []shapeItem
			for i := a; i < b; {
				j := i + 1
				st := ch.spans[spanOf[i]].st
				for ; j < b && faces[j] == faces[i] && scripts[j] == scripts[i] && upright[j] == upright[i]; j++ {
					if next := ch.spans[spanOf[j]].st; next.shapeKey != st.shapeKey || next.size != st.size {
						break
					}
				}
				it := shapeItem{start: i, end: j, face: faces[i], span: spanOf[i], script: scripts[i], rtl: run.RTL(), central: ch.spans[spanOf[i]].st.central, upright: upright[i]}
				items = append(items, it)
				i = j
			}
			if run.RTL() {
				for l, r := 0, len(items)-1; l < r; l, r = l+1, r-1 {
					items[l], items[r] = items[r], items[l]
				}
			}
			for _, it := range items {
				gs := c.shapeItem(ch, rs, it)
				out = c.clusters(ch, rs, spanOf, it, gs, out)
			}
		}
	}
	return out
}

// joinsPrevious reports characters that take the font of the character
// before them: combining marks, joiners and variation selectors.
func joinsPrevious(r rune) bool {
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0x200C || r == 0x200D ||
		(r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF)
}

// shaper returns f prepared for shaping, once per document.
func (c *conv) shaper(f *sfnt.Font) *shape.Font {
	tc := c.textCache()
	sf, ok := tc.shapers[f]
	if !ok {
		sf = shape.NewFont(f)
		tc.shapers[f] = sf
	}
	return sf
}

// shapeItem shapes the characters of an item.
func (c *conv) shapeItem(ch *textChunk, rs []rune, it shapeItem) []shape.Glyph {
	lo, hi := it.start, it.end
	if it.face == nil {
		return nil
	}
	sf := c.shaper(it.face)
	st := ch.spans[it.span].st
	opt := &shape.Options{
		Direction: shape.LTR,
		Script:    it.script,
		Language:  st.req.Lang,
		Features:  st.features,
	}
	if it.rtl {
		opt.Direction = shape.RTL
	}
	if it.upright {
		opt.Direction = shape.TTB
	}
	opt.PreContext = rs[max(0, lo-8):lo]
	opt.PostContext = rs[hi:min(len(rs), hi+8)]
	opt.BeginningOfText = lo == 0
	opt.EndOfText = hi == len(rs)
	opt.WorkLeft = &c.textCache().shapeWork
	gs := shape.Shape(sf, rs[lo:hi], opt)
	if it.upright && it.rtl {
		// Top to bottom is logical order; the line's is visual order.
		slices.Reverse(gs)
		for i := 0; i < len(gs); {
			j := i + 1
			for j < len(gs) && gs[j].Cluster == gs[i].Cluster {
				j++
			}
			slices.Reverse(gs[i:j])
			i = j
		}
	}
	return gs
}

// clusters appends the clusters of an item, whose shaped glyphs are gs.
func (c *conv) clusters(ch *textChunk, rs []rune, spanOf []int, it shapeItem, gs []shape.Glyph, out []cluster) []cluster {
	if it.face == nil {
		return out
	}
	m := c.faceMetrics(it.face)
	for i := 0; i < len(gs); {
		j := i + 1
		for j < len(gs) && gs[j].Cluster == gs[i].Cluster {
			j++
		}
		char := it.start + gs[i].Cluster
		sp := ch.spans[spanOf[char]].st
		scale := sp.size / m.upem
		k := cluster{char: char, span: spanOf[char], r: rs[char],
			ascent: m.ascent * scale, descent: m.descent * scale, xf: gfx.Identity, turn: gfx.Identity, lenScale: 1}
		x, y := 0.0, 0.0
		oblique := sp.synthStyle && !m.italic
		thicken := sp.synthBold && !c.isBold(it.face)
		if d := c.textCache().declared[it.face]; d != nil {
			// The rule's descriptors say what the face is.
			oblique = oblique && (!d.hasStyle || d.style == styleNormal)
			if d.hasWeight {
				thicken = sp.synthBold && d.weight[1] < boldThreshold && !heavy(it.face)
			}
		}
		bold := 0.0
		if thicken {
			bold = boldStrength(sp.size, m.upem)
		}
		k.glyphs = make([]placedGlyph, 0, j-i)
		for _, g := range gs[i:j] {
			k.glyphs = append(k.glyphs, placedGlyph{face: it.face, id: g.ID,
				x: (x + float64(g.XOffset)) * scale, y: -(y + float64(g.YOffset)) * scale, scale: scale,
				oblique: oblique, bold: bold})
			x += float64(g.XAdvance)
			y += float64(g.YAdvance)
			adv := float64(g.XAdvance) * scale
			if it.upright {
				adv = -float64(g.YAdvance) * scale
			}
			k.advance += adv
			k.width = math.Max(k.width, adv)
		}
		if it.central {
			k.stand(it.upright)
		}
		out = append(out, k)
		i = j
	}
	return out
}

// cursiveScripts are the scripts that letter-spacing does not apply to.
var cursiveScripts = map[string]bool{
	"Arab": true, "Syrc": true, "Nkoo": true, "Mani": true, "Phlp": true, "Mand": true,
	"Mong": true, "Phag": true, "Deva": true, "Beng": true, "Guru": true, "Modi": true,
	"Shrd": true, "Sylo": true, "Tirh": true, "Ogam": true,
}

// applySpacing applies letter-spacing and word-spacing.
func applySpacing(ch *textChunk, cl []cluster) {
	for i := range cl {
		k := &cl[i]
		st := ch.spans[k.span].st
		if st.letter != 0 && !cursiveScripts[shape.ScriptOf(k.r)] {
			// No spacing after the last cluster, which would move the
			// anchor.
			if i != len(cl)-1 {
				k.advance += st.letter
			}
			if k.advance < 0 {
				k.advance, k.width, k.glyphs = 0, 0, nil
			}
		}
		if st.word != 0 && isWordSeparator(k.r) {
			k.advance += st.word
		}
	}
}

func isWordSeparator(r rune) bool {
	switch r {
	case 0x20, 0xA0, 0x1361, 0x10100, 0x10101, 0x1039F, 0x1091F:
		return true
	}
	return false
}

// placeClusters sets each cluster's transform within the chunk and
// returns where the next chunk continues, relative to the chunk origin.
func placeClusters(d *textDoc, ch *textChunk, cl []cluster) (float64, float64) {
	shiftX, shiftY, order := relativeShifts(d, ch, cl)
	for i := 1; i < len(cl); i++ {
		if shiftX[i] != shiftX[i-1] || shiftY[i] != shiftY[i-1] {
			cl[i].shifted = true
		}
	}
	left, right := math.Inf(1), math.Inf(-1)
	adv := 0.0
	for i, k := range cl {
		start := adv + shiftX[i]
		end := start + k.advance - k.lenSpacing
		left = math.Min(left, math.Min(start, end))
		right = math.Max(right, math.Max(start, end))
		adv += k.advance
	}
	first, last := order[0], order[len(order)-1]
	x := shiftX[first] - left
	switch ch.anchor {
	case "middle":
		x -= (right - left) / 2
	case "end":
		x -= right - left
	}
	for i := range cl {
		k := &cl[i]
		k.xf = gfx.Translate(x+shiftX[i], shiftY[i])
		if a := d.rotate[ch.pos[k.char]]; a != 0 && !math.IsNaN(a) && !math.IsInf(a, 0) {
			k.xf = gfx.Rotate(a * math.Pi / 180).Then(k.xf)
			k.shifted = true
		}
		if k.lenScale != 1 {
			k.xf = gfx.Scale(k.lenScale, 1).Then(k.xf)
		}
		x += k.advance
	}
	return x + shiftX[last], shiftY[last]
}

// shift is a character's dx and dy, along the line and across it.
func (d *textDoc) shift(char int) (float64, float64) {
	dx, dy := d.dx[char], d.dy[char]
	if math.IsNaN(dx) {
		dx = 0
	}
	if math.IsNaN(dy) {
		dy = 0
	}
	return d.line.alongLine(dx, dy)
}

// relativeShifts adds up dx and dy in logical order: each shifts its
// character and every one after it. It returns each cluster's shift and
// the clusters in logical order.
func relativeShifts(d *textDoc, ch *textChunk, cl []cluster) (sx, sy []float64, order []int) {
	order = make([]int, len(cl))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return cl[order[a]].char < cl[order[b]].char })
	sx = make([]float64, len(cl))
	sy = make([]float64, len(cl))
	x, y := 0.0, 0.0
	for _, i := range order {
		dx, dy := d.shift(ch.pos[cl[i].char])
		x += dx * cl[i].lenScale
		y += dy
		sx[i], sy[i] = x, y
	}
	return sx, sy, order
}

// placeOnPath places a chunk's clusters along its text path, as resvg
// does: each cluster's middle sits on the path at its distance along
// it, turned to the path's direction, and clusters past either end are
// hidden. It returns where the next chunk continues.
//
// along is where the previous chunk on the same path ended, or NaN: a
// chunk without an x continues from there, as in Chrome. It returns
// ok = false when no cluster is on the path, and the distance along the
// path where the chunk ends.
func placeOnPath(d *textDoc, ch *textChunk, cl []cluster, baselines []float64, along float64) (endX, endY, endAlong float64, ok bool) {
	shiftX, shiftY, _ := relativeShifts(d, ch, cl)
	fp := ch.flow
	total := 0.0
	for _, k := range cl {
		total += k.advance
	}
	start := fp.start
	switch {
	case !math.IsNaN(ch.x):
		start += ch.x
	case !math.IsNaN(along):
		start = along
	}
	switch ch.anchor {
	case "middle":
		start -= total / 2
	case "end":
		start -= total
	}
	adv := start
	for i := range cl {
		k := &cl[i]
		hw := k.width / 2
		off := adv + shiftX[i] + hw
		adv += k.advance
		px, py, angle, on := fp.at(off)
		if !on {
			k.hidden = true
			continue
		}
		// Decorations break at every cluster on a path.
		k.shifted = true
		m := gfx.Translate(0, shiftY[i]+baselines[k.span])
		if a := d.rotate[ch.pos[k.char]]; a != 0 && !math.IsNaN(a) && !math.IsInf(a, 0) {
			m = gfx.Rotate(a * math.Pi / 180).Then(m)
		}
		if k.lenScale != 1 {
			m = gfx.Scale(k.lenScale, 1).Then(m)
		}
		// Turn around the cluster's middle on the baseline.
		turn := gfx.Translate(-hw, 0).Then(gfx.Rotate(angle * math.Pi / 180)).Then(gfx.Translate(hw, 0))
		k.xf = m.Then(turn).Then(gfx.Translate(px-hw, py))
		endX, endY, ok = px+k.advance, py, true
	}
	return endX, endY, adv, ok
}

// adjustLengths stretches the elements with textLength to that length, by
// spacing (lengthAdjust="spacing") or by scaling the glyphs too
// (spacingAndGlyphs), those further inside first (SVG 2, "Text layout
// algorithm", step 5). An element's length is that of all its text put on
// one line, wherever its chunks are.
func (c *conv) adjustLengths(d *textDoc, chunks []*textChunk, shaped [][]cluster) {
	// up is the closest element with textLength from an element outward.
	up := make([]int, len(d.els))
	found := false
	for i := range d.els {
		up[i] = -1
		if p := d.els[i].parent; p >= 0 {
			up[i] = up[p]
		}
		if d.els[i].hasLength {
			up[i], found = i, true
		}
	}
	if !found {
		return
	}
	outside := func(el int) int {
		if p := d.els[el].parent; p >= 0 {
			return up[p]
		}
		return -1
	}

	// The clusters in logical order; those of an element are together.
	type item struct {
		k     *cluster
		order int // on the line
		dx    float64
		in    int // the outermost element stretched so far that it is in, or -1
	}
	var items []item
	type reach struct{ from, to int }
	parts := map[int]reach{}
	for ci, cl := range shaped {
		ch := chunks[ci]
		first := len(items)
		for i := range cl {
			items = append(items, item{k: &cl[i], order: first + i, in: -1})
		}
		row := items[first:]
		sort.SliceStable(row, func(a, b int) bool { return row[a].k.char < row[b].k.char })
		for i := range row {
			k := row[i].k
			row[i].dx, _ = d.shift(ch.pos[k.char])
			for el := up[ch.spans[k.span].st.el]; el >= 0; el = outside(el) {
				r, ok := parts[el]
				if !ok {
					r.from = first + i
				}
				r.to = first + i + 1
				parts[el] = r
				if i%64 == 0 && !c.spend() {
					return
				}
			}
		}
	}

	for el := len(d.els) - 1; el >= 0; el-- {
		r, ok := parts[el]
		if !ok {
			continue
		}
		its := items[r.from:r.to]
		// A unit is a cluster, or an element inside that has a length of
		// its own.
		length, units, end := 0.0, 0, 0
		for i := range its {
			it := &its[i]
			length += it.k.advance
			if i > 0 {
				length += it.dx * it.k.lenScale
			}
			if it.order > its[end].order {
				end = i
			}
			if i == 0 || it.in < 0 || it.in != its[i-1].in {
				units++
			}
		}
		length -= its[end].k.lenSpacing
		target := d.els[el].textLength
		if d.els[el].glyphsToo {
			f := target / length
			if f >= 0.001 && !math.IsInf(f, 0) {
				for _, it := range its {
					it.k.lenScale *= f
					it.k.advance *= f
					it.k.width *= f
					it.k.lenSpacing *= f
				}
			}
		} else if units > 1 {
			f := (target - length) / float64(units-1)
			for i := 0; i < len(its); {
				last := i
				j := i + 1
				for ; j < len(its) && its[i].in >= 0 && its[j].in == its[i].in; j++ {
					if its[j].order > its[last].order {
						last = j
					}
				}
				its[last].k.advance += f
				its[last].k.lenSpacing += f
				i = j
			}
		}
		for i := range its {
			its[i].in = el
		}
	}
}

// textBox accumulates a bounding box.
type textBox struct{ x0, y0, x1, y1 float64 }

func emptyBox() textBox {
	return textBox{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
}

func (b *textBox) add(p gfx.Point) {
	if math.IsNaN(p.X) || math.IsNaN(p.Y) {
		return
	}
	b.x0, b.y0 = math.Min(b.x0, p.X), math.Min(b.y0, p.Y)
	b.x1, b.y1 = math.Max(b.x1, p.X), math.Max(b.y1, p.Y)
}

func (b *textBox) addRect(r gfx.Rect, m gfx.Affine) {
	for _, p := range [4]gfx.Point{{X: r.X, Y: r.Y}, {X: r.X + r.W, Y: r.Y}, {X: r.X, Y: r.Y + r.H}, {X: r.X + r.W, Y: r.Y + r.H}} {
		b.add(m.Apply(p))
	}
}

func (b *textBox) addPath(p *gfx.Path) {
	r := p.Bounds()
	b.add(gfx.Point{X: r.X, Y: r.Y})
	b.add(gfx.Point{X: r.X + r.W, Y: r.Y + r.H})
}

func (b *textBox) empty() bool { return !(b.x1 > b.x0) || !(b.y1 > b.y0) }

func (b *textBox) rect() gfx.Rect {
	return gfx.Rect{X: b.x0, Y: b.y0, W: b.x1 - b.x0, H: b.y1 - b.y0}
}

// resolveScripts gives each character a script. Common and inherited
// characters take the script before them; leading ones take the first
// real script.
func resolveScripts(rs []rune) []string {
	n := len(rs)
	scripts := make([]string, n)
	prev := ""
	for i, r := range rs {
		sc := shape.ScriptOf(r)
		if sc == "Zyyy" || sc == "Zinh" || sc == "Zzzz" {
			sc = prev
		}
		scripts[i], prev = sc, sc
	}
	// Leading common characters take the first real script.
	if k := 0; n > 0 && scripts[0] == "" {
		for k < n && scripts[k] == "" {
			k++
		}
		if k < n {
			for i := 0; i < k; i++ {
				scripts[i] = scripts[k]
			}
		}
	}
	return scripts
}
