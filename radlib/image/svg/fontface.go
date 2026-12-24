package svg

import (
	"cmp"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/woff"
	"git.radon.win/radon/radgo/radlib/net/dataurl"
	"git.radon.win/radon/radgo/radlib/net/url"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// Fonts that the document brings with @font-face rules. A family with
// rules stands for their faces only, never for an installed font of the
// same name. The matching follows CSS Fonts 4, and Chrome where they
// differ: of a family's faces, stretch, style and weight pick the best
// descriptors, and only the faces with those descriptors are tried for a
// character; if none has it, the next family in the list does.
//
// A document may be hostile, so what is looked at is bounded, and a font
// is read only when text asks for a character in its range.

const (
	maxFontRules   = 4096 // the last ones count, as later rules win
	maxRuleSources = 16
	// maxGroupFaces bounds the faces with the same descriptors, which
	// are tried one by one for a character.
	maxGroupFaces = 512
	maxGroups     = 64  // descriptor sets per family; the last ones count
	maxFontLoads  = 256 // fonts read or looked up, loaded or not
)

// fontRules are a document's @font-face rules.
type fontRules struct {
	id       int // tells this document's cache entries apart
	families map[string]*cssFamily
	fetched  map[string]*sfnt.Font    // by source; nil for one that failed
	others   map[familyKey]*sfnt.Font // faces of families without rules
	best     map[matchKey]*faceGroup  // the group each request takes
}

type cssFamily struct {
	groups []*faceGroup
}

// faceGroup holds the faces of one family with the same descriptors,
// which share the work of a face out by unicode-range.
type faceGroup struct {
	faceDesc
	faces []*cssFace // in the rules' order
	tree  *faceTree  // of faces, made when first asked for
	dead  int        // faces that failed to load since tree was made
	last  int        // the last rule, to settle ties
}

// faceTree finds the faces of a group that have a character without
// asking each: a group can have hundreds, and a text many characters.
type faceTree struct {
	set            runeSet  // of all the faces below together
	face           *cssFace // at a leaf
	earlier, later *faceTree
}

func newFaceTree(faces []*cssFace) *faceTree {
	switch len(faces) {
	case 0:
		return nil
	case 1:
		return &faceTree{set: faces[0].ranges, face: faces[0]}
	}
	n := &faceTree{earlier: newFaceTree(faces[:len(faces)/2]), later: newFaceTree(faces[len(faces)/2:])}
	if a, b := n.earlier.set, n.later.set; a != nil && b != nil {
		n.set = merged(slices.Concat(a, b))
	}
	return n
}

// find calls try with the faces that have r, those of later rules
// first, until it returns true, and returns that face's font.
func (t *faceTree) find(r rune, try func(*cssFace) *sfnt.Font) *sfnt.Font {
	if t == nil || !t.set.has(r) {
		return nil
	}
	if t.face != nil {
		return try(t.face)
	}
	if f := t.later.find(r, try); f != nil {
		return f
	}
	return t.earlier.find(r, try)
}

type faceStyle uint8

const (
	styleNormal faceStyle = iota
	styleItalic
	styleOblique
)

// faceDesc is what a rule says its face is. A descriptor left out has
// its default for matching, and the font itself says the rest.
type faceDesc struct {
	weight, stretch [2]float64
	style           faceStyle

	hasWeight, hasStretch, hasStyle bool
}

type cssFace struct {
	faceDesc
	family string
	ranges runeSet
	srcs   []fontSource
	tried  bool
	font   *sfnt.Font // nil until loaded, and for a face that failed
}

// fontSource is one item of a src descriptor.
type fontSource struct {
	url, local string
	sheet      string // the style sheet's address
}

type familyKey struct {
	name, lang string
	weight     int
	stretch    float64
	italic     bool
}

type matchKey struct {
	f       *cssFamily
	weight  int
	stretch float64
	slant   int
}

// runeSet is a sorted list of ranges that do not touch; nil is every
// character.
type runeSet []runeRange

type runeRange struct{ lo, hi rune }

func (s runeSet) has(r rune) bool {
	if s == nil {
		return true
	}
	i, _ := slices.BinarySearchFunc(s, r, func(x runeRange, r rune) int { return cmp.Compare(x.hi, r) })
	return i < len(s) && s[i].lo <= r
}

// merged sorts ranges and joins the ones that overlap or touch.
func merged(s []runeRange) runeSet {
	slices.SortFunc(s, func(a, b runeRange) int { return cmp.Compare(a.lo, b.lo) })
	out := s[:0]
	for _, x := range s {
		if n := len(out); n > 0 && x.lo <= out[n-1].hi+1 {
			out[n-1].hi = max(out[n-1].hi, x.hi)
			continue
		}
		out = append(out, x)
	}
	return out
}

// fontRules returns the document's @font-face rules, or nil when it has
// none or no text can be drawn.
func (c *conv) fontRules() *fontRules {
	if c.rulesRead {
		return c.rules
	}
	c.rulesRead = true
	at := c.st.c.AtRules("font-face")
	if len(at) > maxFontRules {
		at = at[len(at)-maxFontRules:]
	}
	fr := &fontRules{families: map[string]*cssFamily{}}
	type groupKey struct {
		f               *cssFamily
		weight, stretch [2]float64
		style           faceStyle
	}
	groups := map[groupKey]*faceGroup{}
	for i, r := range at {
		face, ok := fontFace(r)
		if !ok {
			continue
		}
		name := strings.ToLower(face.family)
		fam := fr.families[name]
		if fam == nil {
			fam = &cssFamily{}
			fr.families[name] = fam
		}
		k := groupKey{fam, face.weight, face.stretch, face.style}
		g := groups[k]
		if g == nil {
			g = &faceGroup{faceDesc: face.faceDesc}
			groups[k] = g
			fam.groups = append(fam.groups, g)
			if len(fam.groups) > maxGroups {
				d := &fam.groups[0].faceDesc
				delete(groups, groupKey{fam, d.weight, d.stretch, d.style})
				fam.groups = slices.Delete(fam.groups, 0, 1)
			}
		}
		g.last = i
		g.faces = append(g.faces, face)
		if len(g.faces) > maxGroupFaces {
			g.faces = g.faces[1:]
		}
	}
	if len(fr.families) == 0 {
		return nil
	}
	tc := c.textCache()
	tc.ruleSets++
	fr.id = tc.ruleSets
	fr.fetched = map[string]*sfnt.Font{}
	fr.others = map[familyKey]*sfnt.Font{}
	fr.best = map[matchKey]*faceGroup{}
	c.rules = fr
	return fr
}

// declares reports whether a rule declares one of the families.
func (fr *fontRules) declares(families []string) bool {
	for _, n := range families {
		if fr.families[strings.ToLower(strings.TrimSpace(n))] != nil {
			return true
		}
	}
	return false
}

// askFace picks a face with r (any with r = 0, see FontSource.Face),
// before variable font axes are applied: from the document's @font-face
// rules and Options.Fonts. slant is the span's font-style.
func (c *conv) askFace(req FontRequest, r rune, slant int) *sfnt.Font {
	if fr := c.fontRules(); fr != nil && fr.declares(req.Families) {
		f, rest := c.listFace(fr, req, r, slant)
		if f != nil || r == 0 {
			return f
		}
		req.Families = rest
	}
	return c.sourceFace(req, r)
}

// listFace goes through the families listed in order and returns the
// first face with r, or with r = 0 the first face that would draw a
// space. rest lists the families without rules, for the FontSource's
// own fallback.
func (c *conv) listFace(fr *fontRules, req FontRequest, r rune, slant int) (face *sfnt.Font, rest []string) {
	for _, name := range req.Families {
		if fam := fr.families[strings.ToLower(strings.TrimSpace(name))]; fam != nil {
			if f := c.declaredFace(fr, fam, req, r, slant); f != nil {
				return f, nil
			}
			continue
		}
		rest = append(rest, name)
		// Ask for this family alone, without a character, so that the
		// FontSource does not fall back to another one.
		k := familyKey{name, req.Lang, req.Weight, req.Stretch, req.Italic}
		f, ok := fr.others[k]
		if !ok {
			one := req
			one.Families = []string{name}
			f = c.sourceFace(one, 0)
			fr.others[k] = f
		}
		if f != nil && (r == 0 || f.GlyphIndex(r) != 0) {
			return f, nil
		}
	}
	return nil, rest
}

// declaredFace returns a family's face for r, loading it if need be.
func (c *conv) declaredFace(fr *fontRules, fam *cssFamily, req FontRequest, r rune, slant int) *sfnt.Font {
	k := matchKey{fam, req.Weight, req.Stretch, slant}
	g := fr.best[k]
	if g == nil {
		var score [3][2]float64
		for _, h := range fam.groups {
			s := h.rank(float64(req.Weight), req.Stretch, slant)
			d := -1
			if g != nil {
				d = compareRank(s, score)
			}
			if d < 0 || d == 0 && h.last > g.last {
				g, score = h, s
			}
		}
		fr.best[k] = g
	}
	want := r
	if r == 0 {
		want = ' '
	}
	if g.tree == nil {
		g.tree = newFaceTree(g.faces)
	}
	// Later rules win.
	f := g.tree.find(want, func(face *cssFace) *sfnt.Font {
		tried := face.tried
		f := c.loadFace(fr, face)
		if f == nil && !tried {
			g.dead++
		}
		if f == nil || r != 0 && f.GlyphIndex(r) == 0 {
			return nil
		}
		return f
	})
	// Faces that failed to load stay in the tree, passed over, until
	// there are enough of them to be worth making it again without.
	if g.dead >= 64 {
		g.faces = slices.DeleteFunc(g.faces, func(f *cssFace) bool { return f.tried && f.font == nil })
		g.tree, g.dead = nil, 0
	}
	return f
}

// rank says how far a face's descriptors are from a request: stretch,
// then style, then weight, each as CSS Fonts orders them (a class of
// candidates, and the distance within it). Lower is better.
func (d *faceDesc) rank(weight, stretch float64, slant int) [3][2]float64 {
	var out [3][2]float64
	// Stretch: up to normal, narrower faces come before wider ones,
	// and the other way round above it.
	switch lo, hi := d.stretch[0], d.stretch[1]; {
	case hi < stretch:
		out[0] = [2]float64{1, stretch - hi}
		if stretch > 100 {
			out[0][0] = 2
		}
	case lo > stretch:
		out[0] = [2]float64{2, lo - stretch}
		if stretch > 100 {
			out[0][0] = 1
		}
	}
	order := [3][3]float64{
		// normal, italic, oblique faces
		{0, 2, 1}, // for normal text
		{2, 0, 1}, // for italic
		{2, 1, 0}, // for oblique
	}
	out[1][0] = order[slant][d.style]
	lo, hi := d.weight[0], d.weight[1]
	switch {
	case lo <= weight && weight <= hi:
	case weight >= 400 && weight <= 500:
		switch {
		case lo > weight && lo <= 500:
			out[2] = [2]float64{1, lo - weight}
		case hi < weight:
			out[2] = [2]float64{2, weight - hi}
		default:
			out[2] = [2]float64{3, lo - 500}
		}
	case hi < weight:
		out[2] = [2]float64{1, weight - hi}
		if weight > 500 {
			out[2][0] = 2
		}
	default:
		out[2] = [2]float64{2, lo - weight}
		if weight > 500 {
			out[2][0] = 1
		}
	}
	return out
}

func compareRank(a, b [3][2]float64) int {
	for i := range a {
		if d := cmp.Or(cmp.Compare(a[i][0], b[i][0]), cmp.Compare(a[i][1], b[i][1])); d != 0 {
			return d
		}
	}
	return 0
}

// loadFace loads a face from its first source that works, once.
func (c *conv) loadFace(fr *fontRules, face *cssFace) *sfnt.Font {
	if face.tried {
		return face.font
	}
	tc := c.textCache()
	face.tried = true
	if tc.fontCount() >= maxFaces {
		return nil
	}
	for _, src := range face.srcs {
		if f := c.fetchFont(fr, src); f != nil {
			// A copy of its own: what a rule says about its face does not
			// hold for others with the same file.
			face.font = f.Instance(nil)
			tc.declared[face.font] = face
			tc.nFaces++
			break
		}
	}
	return face.font
}

// fetchFont reads the font a source names, once per source. It returns
// nil for anything that cannot be used.
func (c *conv) fetchFont(fr *fontRules, src fontSource) *sfnt.Font {
	tc := c.textCache()
	key, u := "local:"+src.local, ""
	if src.url != "" {
		u = src.url
		if !isDataURL(u) {
			u = c.resolveURL(resolveAgainst(u, src.sheet))
		}
		key = "url:" + u
	}
	if f, ok := fr.fetched[key]; ok {
		return f
	}
	var f *sfnt.Font
	switch {
	case tc.loads >= maxFontLoads:
		return nil
	case u == "":
		if fs, ok := c.opts.Fonts.(*FontSet); ok {
			tc.loads++
			f = fs.local(src.local)
		}
	case isDataURL(u):
		tc.loads++
		if d, err := dataurl.Parse(u); err == nil {
			f = c.parseFont(d.Body)
		}
	case c.opts.Load != nil:
		tc.loads++
		if data, err := c.opts.Load(u); err == nil {
			f = c.parseFont(data)
		}
	}
	fr.fetched[key] = f
	return f
}

func isDataURL(u string) bool { return len(u) >= 5 && strings.EqualFold(u[:5], "data:") }

// resolveAgainst resolves a reference in a style sheet against the
// sheet's address, when it has one.
func resolveAgainst(ref, sheet string) string {
	if sheet == "" {
		return ref
	}
	base, err := url.Parse(sheet)
	if err != nil {
		return ref
	}
	u, err := url.ParseRef(ref, base)
	if err != nil {
		return ref
	}
	return u.StringNoFragment()
}

// parseFont parses a downloaded font, sfnt or WOFF. The file and what it
// unpacks to count against the same budget as image data.
func (c *conv) parseFont(data []byte) *sfnt.Font {
	if !spend(&c.img.bytes, int64(len(data))) {
		return nil
	}
	if woff.IsWOFF(data) {
		left := c.img.bytes
		if left <= 0 {
			return nil // 0 would mean woff's own limit
		}
		out, _, err := woff.DecodeOptions(data, &woff.Options{MaxSize: int(left), SkipMetadata: true})
		if err != nil {
			var claim int64 // the size the header says the font has
			if len(data) >= 20 {
				claim = int64(binary.BigEndian.Uint32(data[16:]))
			}
			switch {
			case !errors.Is(err, woff.ErrTooLarge):
				// A broken file may have been unpacked in part: charge
				// what it claims to hold, so that many cannot each take
				// the most.
				c.img.bytes -= min(max(claim, 32*int64(len(data))), left)
			case claim <= left:
				// woff turns down a larger claim before it unpacks
				// anything, which costs no more than the file. This
				// font claims to fit and does not: it may have been
				// unpacked up to the limit. Half of what is left keeps
				// many such files cheap and still leaves room.
				c.img.bytes -= (left + 1) / 2
			}
			return nil
		}
		if !spend(&c.img.bytes, int64(len(out))) {
			return nil
		}
		data = out
	}
	coll, err := sfnt.ParseCollection(data)
	if err != nil {
		return nil
	}
	f, err := coll.Font(0)
	if err != nil || !usable(f) {
		return nil
	}
	return f
}

// usable reports whether f has glyphs to draw.
func usable(f *sfnt.Font) bool {
	return f.HasOutlines() || f.Table("CBDT") != nil || f.Table("sbix") != nil
}

// local returns the installed face with the full or PostScript name
// name, which is what local() names, or nil.
func (s *FontSet) local(name string) *sfnt.Font {
	for i := range s.fonts {
		f := &s.fonts[i]
		if strings.EqualFold(f.FullName, name) || strings.EqualFold(f.PSName, name) {
			return s.load(fontKey{f.Path, f.Index})
		}
	}
	return nil
}

// fontFace reads an @font-face rule. It needs a family and a src; other
// descriptors that do not parse are ignored, and the last valid one of
// each counts.
func fontFace(r *cascade.AtRule) (*cssFace, bool) {
	face := &cssFace{faceDesc: faceDesc{weight: [2]float64{400, 400}, stretch: [2]float64{100, 100}}}
	hasSrc := false
	for _, d := range r.Rule.Decls {
		v := css.TrimWhitespace(d.Value)
		if d.Important || len(v) == 0 {
			continue
		}
		switch strings.ToLower(d.Name) {
		case "font-family":
			if name := familyName(v); name != "" {
				face.family = name
			}
		case "src":
			sheet := ""
			if r.Sheet != nil {
				sheet = r.Sheet.URL
			}
			if srcs, ok := fontSources(v, sheet); ok {
				face.srcs, hasSrc = srcs, true
			}
		case "font-weight":
			if w, ok := descRange(v, weightValue); ok {
				face.weight, face.hasWeight = w, true
			}
		case "font-stretch", "font-width":
			if w, ok := descRange(v, stretchValue); ok {
				face.stretch, face.hasStretch = w, true
			}
		case "font-style":
			if s, ok := styleValue(v); ok {
				face.style, face.hasStyle = s, true
			}
		case "unicode-range":
			if s, ok := unicodeRanges(v); ok {
				face.ranges = s
			}
		}
	}
	return face, face.family != "" && hasSrc
}

// familyName reads one family name, quoted or as identifiers. A generic
// family cannot be declared. Chrome takes one in quotes, for text that
// asks for it in quotes, but [FontRequest] does not tell those apart.
func familyName(v []css.Value) string {
	var words []string
	for _, x := range v {
		switch x.Type {
		case css.Ident:
			words = append(words, x.Value)
		case css.String:
			if len(v) != 1 {
				return ""
			}
			words = append(words, strings.TrimSpace(x.Value))
		case css.Whitespace:
		default:
			return ""
		}
	}
	name := strings.Join(words, " ")
	if genericFamilies[strings.ToLower(name)] {
		return ""
	}
	return name
}

// descRange reads one value or two, the ends of a range in either order.
func descRange(v []css.Value, value func(css.Value) (float64, bool)) ([2]float64, bool) {
	var out []float64
	for _, x := range v {
		if x.Type == css.Whitespace {
			continue
		}
		n, ok := value(x)
		if !ok || len(out) == 2 {
			return [2]float64{}, false
		}
		out = append(out, n)
	}
	a, b := out[0], out[len(out)-1]
	return [2]float64{min(a, b), max(a, b)}, true
}

func weightValue(v css.Value) (float64, bool) {
	switch {
	case v.Type == css.Number && v.Num >= 1 && v.Num <= 1000:
		return v.Num, true
	case v.Type == css.Ident && strings.EqualFold(v.Value, "normal"):
		return 400, true
	case v.Type == css.Ident && strings.EqualFold(v.Value, "bold"):
		return 700, true
	}
	return 0, false
}

func stretchValue(v css.Value) (float64, bool) {
	switch {
	case v.Type == css.Percentage && v.Num >= 0:
		return v.Num, true
	case v.Type == css.Ident:
		n := fontStretch([]css.Value{v})
		return n, n != 100 || strings.EqualFold(v.Value, "normal")
	}
	return 0, false
}

func styleValue(v []css.Value) (faceStyle, bool) {
	if v[0].Type != css.Ident {
		return 0, false
	}
	switch strings.ToLower(v[0].Value) {
	case "normal":
		return styleNormal, len(v) == 1
	case "italic":
		return styleItalic, len(v) == 1
	case "oblique":
		// One angle or a range, 14 degrees when left out. As in Chrome, a
		// face that leans less counts as upright.
		n, most := 0, math.Inf(-1)
		for _, x := range v[1:] {
			if x.Type == css.Whitespace {
				continue
			}
			a, ok := angleDeg(x)
			if !ok || n == 2 {
				return 0, false
			}
			n, most = n+1, max(most, a)
		}
		if n > 0 && most < 14 {
			return styleNormal, true
		}
		return styleOblique, true
	}
	return 0, false
}

// unicodeRanges reads the unicode-range descriptor.
func unicodeRanges(v []css.Value) (runeSet, bool) {
	var out []runeRange
	for _, part := range css.SplitCommas(v) {
		part = css.TrimWhitespace(part)
		if len(part) != 1 || part[0].Type != css.UnicodeRange {
			return nil, false
		}
		lo, hi := part[0].Start, part[0].End
		if lo < 0 || lo > hi || hi > 0x10FFFF {
			return nil, false
		}
		out = append(out, runeRange{lo, hi})
	}
	if len(out) == 0 {
		return nil, false
	}
	return merged(out), true
}

// fontSources reads a src descriptor. Items that cannot be used, such
// as ones in a format or needing a technology that is not supported,
// are left out, without loading them. ok is false when no item is a
// url() or local() at all, which makes the descriptor invalid.
func fontSources(v []css.Value, sheet string) (out []fontSource, ok bool) {
	for n, part := range css.SplitCommas(v) {
		if n >= 4*maxRuleSources || len(out) >= maxRuleSources {
			break
		}
		part = css.TrimWhitespace(part)
		if len(part) == 0 {
			continue
		}
		var src fontSource
		x := part[0]
		switch {
		case x.Type == css.URL:
			src.url = x.Value
		case x.IsFunction("url"):
			if a := css.TrimWhitespace(x.Children); len(a) == 1 && a[0].Type == css.String {
				src.url = a[0].Value
			}
		case x.IsFunction("local"):
			a := css.TrimWhitespace(x.Children)
			if len(a) == 1 && a[0].Type == css.String {
				src.local = a[0].Value
			} else if len(a) > 0 {
				src.local = familyName(a)
			}
		}
		if src == (fontSource{}) {
			continue
		}
		ok = true
		if src.url != "" {
			src.sheet = sheet
		}
		if supportedSource(part[1:], src.url != "") {
			out = append(out, src)
		}
	}
	return out, ok
}

// The formats and technologies of src that are supported.
var (
	fontFormats = map[string]bool{
		"woff": true, "woff2": true, "truetype": true, "opentype": true, "collection": true,
		"woff-variations": true, "woff2-variations": true, "truetype-variations": true, "opentype-variations": true,
	}
	fontTechs = map[string]bool{
		"variations": true, "features-opentype": true, "color-colrv0": true,
		"color-colrv1": true, "color-cbdt": true, "color-sbix": true,
	}
)

// supportedSource checks the format() and tech() after a url().
func supportedSource(v []css.Value, isURL bool) bool {
	for _, x := range v {
		switch {
		case x.Type == css.Whitespace:
		case isURL && x.IsFunction("format"):
			a := css.TrimWhitespace(x.Children)
			if len(a) != 1 || a[0].Type != css.String && a[0].Type != css.Ident || !fontFormats[strings.ToLower(a[0].Value)] {
				return false
			}
		case isURL && x.IsFunction("tech"):
			for _, t := range css.SplitCommas(x.Children) {
				t = css.TrimWhitespace(t)
				if len(t) != 1 || t[0].Type != css.Ident || !fontTechs[strings.ToLower(t[0].Value)] {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}
