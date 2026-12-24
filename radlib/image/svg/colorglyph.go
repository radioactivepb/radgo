package svg

import (
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/gfx/colorglyph"
	graphemes "git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radlib/unicode/width"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// Colour glyphs (emoji) in text: which characters ask for one, which
// face they take, and the nodes that draw them. The choices follow
// Chrome.

// colorFont returns f's colour glyphs, read once per document.
func (c *conv) colorFont(f *sfnt.Font) *colorglyph.Font {
	tc := c.textCache()
	cf, ok := tc.colors[f]
	if !ok {
		cf = colorglyph.New(f)
		tc.colors[f] = cf
	}
	return cf
}

// isColor reports whether f draws r with a colour glyph.
func (c *conv) isColor(f *sfnt.Font, r rune) bool {
	return f != nil && c.colorFont(f).IsColorGlyph(f.GlyphIndex(r))
}

// emojiPres is how a character sequence asks to be drawn.
type emojiPres uint8

const (
	presNone    emojiPres = iota // as any character
	presDefault                  // emoji by default (U+1F600): in colour unless a family named has it
	presColor                    // as an emoji: U+FE0F, a skin tone, a ZWJ sequence
	presText                     // as text: U+FE0E
	presKeycap                   // as an emoji whose first character is not one: a digit, U+FE0F, U+20E3
)

// emojiPresOf returns the presentation of a grapheme cluster.
func emojiPresOf(rs []rune) emojiPres {
	base := rs[0]
	if len(rs) == 3 && isKeycap(base) && rs[1] == 0xFE0F && rs[2] == 0x20E3 {
		return presKeycap
	}
	zwj, tone := false, false
	for _, r := range rs[1:] {
		switch {
		case r == 0xFE0F:
			return presColor
		case r == 0xFE0E:
			return presText
		case r == 0x200D:
			zwj = true
		case r >= 0x1F3FB && r <= 0x1F3FF:
			tone = true
		}
	}
	if (zwj || tone) && graphemes.IsExtendedPictographic(base) {
		return presColor
	}
	if base >= 0x1F1E6 && base <= 0x1F1FF && len(rs) == 1 {
		return presNone // half a flag
	}
	if width.EmojiPresentation(base) {
		return presDefault
	}
	return presNone
}

// isKeycap reports whether r starts a keycap emoji.
func isKeycap(r rune) bool { return r >= '0' && r <= '9' || r == '#' || r == '*' }

// drawsColor reports whether f draws a sequence that starts with r and
// has presentation p in colour. A font may have no colour glyph for the
// digit of a keycap, only for the whole, so that one is shaped.
func (c *conv) drawsColor(f *sfnt.Font, r rune, p emojiPres) bool {
	if p != presKeycap || f == nil {
		return c.isColor(f, r)
	}
	if !c.colorFont(f).HasColor() || f.GlyphIndex(r) == 0 {
		return false
	}
	gs := shape.Shape(c.shaper(f), []rune{r, 0xFE0F, 0x20E3}, &shape.Options{WorkLeft: &c.textCache().shapeWork})
	return len(gs) > 0 && c.colorFont(f).IsColorGlyph(sfnt.GlyphID(gs[0].ID))
}

// maybeEmoji reports characters that can make a cluster's presentation
// something else than presNone.
func maybeEmoji(r rune) bool {
	return r == 0xFE0E || r == 0xFE0F || r == 0x200D || r >= 0x231A && width.EmojiPresentation(r)
}

// emojiFaces picks the faces of the emoji sequences in rs, in one face
// each, and leaves the other characters' faces nil. spanOf gives each
// character's span.
func (c *conv) emojiFaces(ch *textChunk, rs []rune, spanOf []int, faces []*sfnt.Font) {
	any := false
	for _, r := range rs {
		if maybeEmoji(r) {
			any = true
			break
		}
	}
	if !any {
		return
	}
	for i := 0; i < len(rs); {
		// The characters of one span up to the end of the cluster.
		j := i + 1
		if n := clusterLen(rs[i:]); n > 1 {
			for j < i+n && spanOf[j] == spanOf[i] {
				j++
			}
		}
		if p := emojiPresOf(rs[i:j]); p != presNone {
			if f := c.emojiFace(ch.spans[spanOf[i]].st, rs[i], p); f != nil {
				for k := i; k < j; k++ {
					if k == i || joinsPrevious(rs[k]) || rs[k] >= 0xE0020 && rs[k] <= 0xE007F || f.GlyphIndex(rs[k]) != 0 {
						faces[k] = f
					}
				}
			}
		}
		i = j
	}
}

// clusterLen is the number of characters in rs's first grapheme cluster.
func clusterLen(rs []rune) int {
	// Nearly every character is a cluster of its own; only what may
	// continue one needs the full rules.
	if len(rs) < 2 || rs[1] < 0x300 {
		return 1
	}
	// Clusters have no length limit, but no emoji sequence is this long.
	s := string(rs[:min(len(rs), 64)])
	return len([]rune(s[:graphemes.FirstGrapheme(s)]))
}

// listed reports whether f's family is one of fams by name, or fams has
// the generic family emoji.
func (c *conv) listed(f *sfnt.Font, fams []string) bool {
	names := []string{f.Name(sfnt.NameTypographicFamily), f.Name(sfnt.NameFamily)}
	if d := c.textCache().declared[f]; d != nil {
		names = []string{d.family} // the rule's name, not the file's
	}
	for _, n := range fams {
		n = strings.TrimSpace(n)
		if strings.EqualFold(n, "emoji") || n != "" && (strings.EqualFold(n, names[0]) || strings.EqualFold(n, names[len(names)-1])) {
			return true
		}
	}
	return false
}

// emojiFace picks the face of a sequence that starts with r and has
// presentation p, or nil to pick it as for any other character.
func (c *conv) emojiFace(st *spanStyle, r rune, p emojiPres) *sfnt.Font {
	if !st.declared && st.face != nil && st.face.GlyphIndex(r) != 0 && (p == presText) != c.drawsColor(st.face, r, p) {
		return st.face
	}
	tc := c.textCache()
	k := fallbackKey{st.reqKey, r, p}
	raw, ok := tc.fallback[k]
	if !ok {
		raw = c.emojiFallback(st, r, p)
		tc.fallback[k] = raw
	}
	if raw == nil {
		return nil
	}
	return c.instance(raw, st)
}

// emojiFallback finds a face with r, before axes are applied: from the
// families listed, then the platform's emoji fonts, or for text style
// any that draws it plainly. It returns nil when there is none.
//
// An emoji by default takes a plain glyph from a family listed by name,
// as in Chrome, but not from the one a generic name stands for, which
// the document did not choose.
func (c *conv) emojiFallback(st *spanStyle, r rune, p emojiPres) *sfnt.Font {
	tc := c.textCache()
	good := func(f *sfnt.Font) bool {
		return f != nil && f.GlyphIndex(r) != 0 && (p == presDefault || (p != presText) == c.drawsColor(f, r, p))
	}
	var named []string
	for _, f := range st.req.Families {
		if !genericFamilies[strings.ToLower(strings.TrimSpace(f))] {
			named = append(named, f)
		}
	}
	var lists [][]string
	switch p {
	case presDefault:
		if !st.declared && st.raw != nil && good(st.raw) && c.listed(st.raw, named) {
			return st.raw
		}
		lists = [][]string{append(named, "emoji")}
	case presColor, presKeycap:
		lists = [][]string{append(slices.Clone(st.req.Families), "emoji"), {"emoji"}}
	case presText:
		lists = [][]string{st.req.Families, {"sans-serif", "serif", "monospace"}}
	}
	// With no family listed but the span's own, a colour font found for
	// another emoji serves this one too, so that text of many emoji asks
	// the FontSource once and not once for each.
	// With families from @font-face, the families are tried one at a
	// time in their order, as for other characters. The FontSource's own
	// fallback below is left the ones without rules.
	if st.declared {
		fr := c.fontRules()
		for i, l := range lists {
			var rest []string
			for _, name := range l {
				req := st.req
				req.Families = []string{name}
				f, _ := c.listFace(fr, req, r, st.slant)
				if good(f) {
					return f
				}
				if !fr.declares(req.Families) {
					rest = append(rest, name)
				}
			}
			lists[i] = rest
		}
	}
	uk := st.reqKey + "|emoji"
	reuse := p != presText && len(named) <= 1
	if reuse {
		for _, f := range tc.used[uk] {
			if f.GlyphIndex(r) != 0 && c.drawsColor(f, r, p) {
				return f
			}
		}
	}
	for _, l := range lists {
		req := st.req
		req.Families = l
		if f := c.sourceFace(req, r); good(f) {
			if reuse && c.drawsColor(f, r, p) {
				tc.used[uk] = append(tc.used[uk], f)
			}
			return f
		}
	}
	return nil
}

// colorGlyphNodes adds nodes for a span's colour glyphs to g. p has the
// fill and stroke of the span. As in Chrome a glyph is drawn once for
// each of them, with the paint's opacity but not its colour.
func (c *conv) colorGlyphNodes(g *Group, glyphs []Glyph, p *Path) {
	if p.Fill == nil && p.Stroke == nil {
		return
	}
	black := gfx.RGB(0, 0, 0)
	paintOf := func(paint Paint, opacity float64) (gfx.Color, float64) {
		if col, ok := paint.(Color); ok {
			return gfx.RGB(col.R, col.G, col.B), opacity * float64(col.A) / 255
		}
		return black, opacity
	}
	type pass struct {
		fg      gfx.Color
		opacity float64
	}
	var passes []pass
	for _, part := range p.Order.Parts() {
		var ps pass
		switch {
		case part == PartFill && p.Fill != nil:
			ps.fg, ps.opacity = paintOf(p.Fill.Paint, p.Fill.Opacity)
		case part == PartStroke && p.Stroke != nil:
			ps.fg, ps.opacity = paintOf(p.Stroke.Paint, p.Stroke.Opacity)
		}
		if ps.opacity > 0 {
			passes = append(passes, ps)
		}
	}
	for _, gl := range glyphs {
		for _, ps := range passes {
			if !c.spend() {
				return
			}
			n := gl
			n.Foreground, n.Opacity = ps.fg, ps.opacity
			g.Children = append(g.Children, &n)
		}
	}
}

// spanPaint resolves only the paint of a span, for one that has colour
// glyphs and no outlines.
func (c *conv) spanPaint(s *cascade.Style, bbox gfx.Rect) *Path {
	p := &Path{Data: gfx.NewPath()}
	c.paintBox(p, nil, s, bbox)
	return p
}

// bounds is the box a glyph covers in its parent's coordinates, a
// little larger for the rounding of bitmap strikes.
func (n *Glyph) bounds() (gfx.Rect, bool) {
	if n.Font == nil {
		return gfx.Rect{}, false
	}
	b, ok := n.Font.Bounds(n.ID, n.Size)
	if !ok {
		return gfx.Rect{}, false
	}
	return transformRect(growRect(b, n.Size/32), n.Transform), true
}

// workGlyph is the work of a unit of colorglyph's, which are a few
// nanoseconds.
const workGlyph = 4

// renderGlyph draws a colour glyph. Its work counts against the
// rendering's budget wherever it is drawn: a character of the source is
// enough to ask for a glyph that takes a tenth of a second.
func (r *renderer) renderGlyph(cv gfx.Canvas, n *Glyph) {
	r.nodes++
	if n.Font == nil || !(n.Opacity > 0) || !r.spend(workNode) {
		return
	}
	left := (r.maxWork - r.work) / workGlyph
	if left <= 0 {
		r.dropped++
		return
	}
	cv.Save()
	defer cv.Restore()
	cv.Concat(n.Transform)
	cv.SetAlpha(n.Opacity)
	r.drawGlyph(cv, n, left)
}

// drawGlyph paints n at the canvas's resolution or, when that is over
// the limits of one glyph (a detailed emoji thousands of pixels large),
// at a lower one, scaled up, as filters do.
func (r *renderer) drawGlyph(cv gfx.Canvas, n *Glyph, left int64) {
	opts := &colorglyph.Options{MaxWork: left, Work: new(int64)}
	defer func() { r.work += *opts.Work * workGlyph }()
	if n.Font.Draw(cv, n.ID, n.Size, 0, 0, n.Foreground, opts) {
		return
	}
	const maxSide = 4096
	size := n.Size * scaleOf(cv.Transform())
	tries := 6
	if !(size >= 256) || math.IsInf(size, 0) {
		tries = 0
	}
	for range tries {
		size = min(size/2, maxSide)
		im, err := n.Font.Rasterize(n.ID, size, 0, n.Foreground, maxSide, opts)
		if err != nil {
			continue
		}
		if s := im.Surface; s != nil {
			// Charged on the canvas itself too, as all of a glyph's work is.
			k := n.Size / size
			at := gfx.Rect{X: float64(im.X) * k, Y: float64(im.Y) * k, W: float64(s.W) * k, H: float64(s.H) * k}
			w, h := cv.Size()
			seen := transformRect(at, cv.Transform()).Intersect(gfx.Rect{W: float64(w), H: float64(h)})
			if r.spend(math.Max(0, seen.W) * math.Max(0, seen.H) * workImage) {
				cv.DrawImage(s, at)
			}
		}
		return
	}
	if n.Font.IsColorGlyph(n.ID) {
		r.dropped++
	}
}
