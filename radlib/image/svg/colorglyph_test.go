package svg

import (
	"encoding/binary"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/internal/colrtest"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// fontData reads one of the vendored test fonts.
func fontData(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/resvg/fonts/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parseFont(t testing.TB, b []byte) *sfnt.Font {
	t.Helper()
	f, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// families is a FontSource of one face a family; the family "" has the
// face for characters no listed family has.
type families map[string]*sfnt.Font

func (s families) Face(req FontRequest, r rune) *sfnt.Font {
	for _, n := range append(req.Families, "") {
		if f := s[n]; f != nil && (r == 0 && n != "" || r != 0 && f.GlyphIndex(r) != 0) {
			return f
		}
	}
	return nil
}

// emojiFonts has a text font (Latin), an outline font with the emoji of
// the colour one (Plain) and that colour font as the platform's.
func emojiFonts(t testing.TB) families {
	colr := fontData(t, "NotoColorEmojiCOLR.subset.ttf")
	color := parseFont(t, colr)
	latin := parseFont(t, fontData(t, "NotoSans-Regular.subset.ttf"))
	plain := parseFont(t, colrtest.SwapTable(t, colr, "COLR", nil))
	return families{"Latin": latin, "serif": latin, "Plain": plain, "sans-serif": plain, "Color": color, "emoji": color, "": plain}
}

// glyphs returns the colour glyphs of a document's first text.
func glyphs(doc *Document) []*Glyph {
	var out []*Glyph
	for _, g := range textGroups(doc) {
		for _, n := range g.Children {
			if gl, ok := n.(*Glyph); ok {
				out = append(out, gl)
			}
		}
	}
	return out
}

// Which face an emoji takes: an emoji by default is in colour unless a
// family listed by name has it, U+FE0F asks for colour and U+FE0E for
// text whatever the families.
func TestEmojiFace(t *testing.T) {
	fonts := emojiFonts(t)
	for _, tc := range []struct {
		family, text string
		color        bool
	}{
		{"Latin", "🐶", true},
		{"Latin, sans-serif", "🐶", true},
		{"sans-serif", "🐶", true},
		{"Plain", "🐶", false},
		{"Latin, Plain", "🐶", false},
		{"Plain", "🐶\ufe0f", true},
		{"Plain, Color", "🐶\ufe0f", true},
		{"Color", "🐶", true},
		{"Color, Plain", "🐶", true},
		{"Color", "🐶\ufe0e", false},
		{"Latin", "🐶\ufe0e", false},
		{"Latin", "a🐶b", true},
	} {
		doc := buildText(t, `<text y="50" font-family="`+tc.family+`">`+tc.text+`</text>`, &Options{Fonts: fonts})
		if n := len(glyphs(doc)); n != 1 && tc.color || n != 0 && !tc.color {
			t.Errorf("%s %+q: %d colour glyphs, want colour %v", tc.family, tc.text, n, tc.color)
		}
	}
}

// cmapOf is a cmap table (format 12) of the glyph id for each of rs.
func cmapOf(rs string, id sfnt.GlyphID) []byte {
	m := map[rune]bool{}
	for _, r := range rs {
		m[r] = true
	}
	be := binary.BigEndian
	b := []byte{0, 0, 0, 1, 0, 3, 0, 10, 0, 0, 0, 12, 0, 12, 0, 0}
	b = be.AppendUint32(b, uint32(16+12*len(m)))
	b = be.AppendUint32(b, 0)
	b = be.AppendUint32(b, uint32(len(m)))
	for _, r := range slices.Sorted(maps.Keys(m)) {
		b = be.AppendUint32(b, uint32(r))
		b = be.AppendUint32(b, uint32(r))
		b = be.AppendUint32(b, uint32(id))
	}
	return b
}

// A symbol that is not an emoji by default stays plain when a plain font
// has it, also after an emoji, and whatever came before in the document.
func TestSymbolFace(t *testing.T) {
	colr := fontData(t, "NotoColorEmojiCOLR.subset.ttf")
	id := parseFont(t, colr).GlyphIndex('🐶')
	withCmap := func(rs string, color bool) *sfnt.Font {
		b := colrtest.SwapTable(t, colr, "cmap", cmapOf(rs, id))
		if !color {
			b = colrtest.SwapTable(t, b, "COLR", nil)
		}
		return parseFont(t, b)
	}
	color := withCmap("😀☀❤♥", true)
	// The font for any character is the colour one, as on a system where
	// it comes first; ♥ is only in it.
	fonts := families{"Latin": parseFont(t, fontData(t, "NotoSans-Regular.subset.ttf")),
		"serif": withCmap("☀❤", false), "Noto Color Emoji COLR": color, "emoji": color, "": color}
	for _, tc := range []struct {
		family, text string
		want         int // colour glyphs
	}{
		{"Latin", "☀", 0},
		{"Latin", "😀", 1},
		{"Latin", "😀☀", 1},
		{"Latin", "😀 ❤☀", 1},
		{"Latin", "☀😀❤", 1},
		{"Latin", "☀\ufe0f❤", 1},
		{"Latin", "♥", 1},
		{"Latin", "♥☀", 1},
		{"Latin", "☀♥", 1},
		{"Latin", "♥</text><text>☀❤", 0}, // the second text's are plain
		{"Latin, Noto Color Emoji COLR", "☀❤", 2},
		{"Latin, emoji", "☀❤", 2},
	} {
		doc := buildText(t, `<g font-family="`+tc.family+`"><text y="50">`+tc.text+`</text></g>`, &Options{Fonts: fonts})
		n := len(glyphs(doc))
		if strings.Contains(tc.text, "<text>") {
			n-- // ♥
		}
		if n != tc.want {
			t.Errorf("%s %+q: %d colour glyphs, want %d", tc.family, tc.text, n, tc.want)
		}
	}
}

// An emoji too detailed to paint thousands of pixels large is painted
// smaller and scaled up, not left out.
func TestGlyphLarge(t *testing.T) {
	fonts := emojiFonts(t)
	const size = 4000
	body := func(attrs string) string {
		return `<text y="900" font-size="1000" font-family="Color"` + attrs + `>🥳</text>`
	}
	draw := func(b string, px int) (*renderer, *gfx.Surface) {
		doc := buildText(t, `<svg width="200" height="200" viewBox="0 0 1250 1250">`+b+`</svg>`, &Options{Fonts: fonts})
		s := gfx.NewSurface(px, px)
		s.Scale(float64(px)/200, float64(px)/200)
		return doc.render(s), s
	}
	for _, tc := range []struct{ name, body string }{
		{"plain", body("")},
		{"mask", `<mask id="m" style="mask-type:alpha">` + body("") + `</mask><rect width="1250" height="1250" fill="lime" mask="url(#m)"/>`},
	} {
		_, small := draw(tc.body, 250)
		x0, y0, x1, y1, r0, g0, b0 := inkBox(small)
		r, big := draw(tc.body, size)
		X0, Y0, X1, Y1, r1, g1, b1 := inkBox(big)
		if r.dropped != 0 {
			t.Errorf("%s: %d left out", tc.name, r.dropped)
		}
		const k = size / 250
		for _, d := range []int{X0 - x0*k, Y0 - y0*k, X1 - x1*k, Y1 - y1*k} {
			if d < -2*k || d > 2*k {
				t.Errorf("%s: drawn in (%d, %d)-(%d, %d), want %d times (%d, %d)-(%d, %d)", tc.name, X0, Y0, X1, Y1, k, x0, y0, x1, y1)
				break
			}
		}
		for _, d := range []float64{r1 - r0, g1 - g0, b1 - b0} {
			if d < -6 || d > 6 {
				t.Errorf("%s: mean colour %.0f %.0f %.0f, want %.0f %.0f %.0f", tc.name, r1, g1, b1, r0, g0, b0)
				break
			}
		}
	}
}

// A glyph refused as too complex takes little of the budget: a filter
// after it is still drawn.
func TestGlyphRefused(t *testing.T) {
	colr := fontData(t, "NotoColorEmojiCOLR.subset.ttf")
	id := uint16(parseFont(t, colr).GlyphIndex('🐶'))
	f := parseFont(t, colrtest.SwapTable(t, colr, "COLR", colrtest.V1(map[uint16][]byte{id: colrtest.NestComposite(1, 60)}, nil)))
	doc := buildText(t, `<text y="50" font-size="100" font-family="F">`+strings.Repeat("🐶", 200)+`</text>
		<rect x="20" y="20" width="60" height="60" fill="lime" style="filter:blur(4px)"/>`, &Options{Fonts: families{"F": f}})
	s := gfx.NewSurface(100, 100)
	r := doc.render(s)
	if r.dropped != 200 {
		t.Errorf("%d left out, want 200", r.dropped)
	}
	if r.work > r.maxWork/4 {
		t.Errorf("work %d of %d", r.work, r.maxWork)
	}
	if _, _, _, _, _, g, _ := inkBox(s); g < 100 {
		t.Errorf("the blurred rectangle is missing: mean green %.0f", g)
	}
}

func TestEmojiPresentation(t *testing.T) {
	for _, tc := range []struct {
		s    string
		want emojiPres
	}{
		{"a", presNone}, {"❤", presNone}, {"1", presNone}, {"é", presNone},
		{"😀", presDefault}, {"🇯🇵", presDefault}, {"🇯", presNone},
		{"❤️", presColor}, {"1️⃣", presKeycap}, {"#️⃣", presKeycap}, {"1\ufe0f", presColor}, {"❤️⃣", presColor}, {"👍🏽", presColor}, {"👩‍🚀", presColor},
		{"😀︎", presText}, {"क्‍ष", presNone},
	} {
		if got := emojiPresOf([]rune(tc.s)); got != tc.want {
			t.Errorf("%+q: %d, want %d", tc.s, got, tc.want)
		}
	}
	for _, tc := range []struct {
		s string
		n int
	}{{"a", 1}, {"ab", 1}, {"👩‍🚀x", 3}, {"🇯🇵🇫🇷", 2}, {"1️⃣2", 3}} {
		if n := clusterLen([]rune(tc.s)); n != tc.n {
			t.Errorf("clusterLen(%+q) = %d, want %d", tc.s, n, tc.n)
		}
	}
}

// A colour glyph takes the opacity of the fill and the stroke, and is
// drawn once for each, but not their colours, as in Chrome.
func TestGlyphPaint(t *testing.T) {
	fonts := emojiFonts(t)
	const grad = `<linearGradient id="g"><stop stop-color="red" stop-opacity="0"/><stop offset="1" stop-color="red"/></linearGradient>`
	for _, tc := range []struct {
		attrs string
		want  []float64 // opacities
		fg    gfx.Color
	}{
		{``, []float64{1}, gfx.RGB(0, 0, 0)},
		{`fill="red"`, []float64{1}, gfx.RGB(255, 0, 0)},
		{`fill="rgba(255,0,0,.2)" fill-opacity=".5"`, []float64{0.1}, gfx.RGB(255, 0, 0)},
		{`fill="none"`, nil, gfx.Color{}},
		{`fill="none" stroke="lime"`, []float64{1}, gfx.RGB(0, 255, 0)},
		{`fill="lime" fill-opacity=".25" stroke="lime" stroke-opacity=".5"`, []float64{0.25, 0.5}, gfx.RGB(0, 255, 0)},
		{`paint-order="stroke" fill="lime" fill-opacity=".25" stroke="lime" stroke-opacity=".5"`, []float64{0.5, 0.25}, gfx.RGB(0, 255, 0)},
		{`fill="url(#g)" fill-opacity=".5"`, []float64{0.5}, gfx.RGB(0, 0, 0)},
		{`visibility="hidden"`, nil, gfx.Color{}},
	} {
		doc := buildText(t, grad+`<text y="50" font-family="Color" `+tc.attrs+`>🐶</text>`, &Options{Fonts: fonts})
		gs := glyphs(doc)
		if len(gs) != len(tc.want) {
			t.Errorf("%s: %d glyphs, want %d", tc.attrs, len(gs), len(tc.want))
			continue
		}
		for i, g := range gs {
			if d := g.Opacity - tc.want[i]; d > 1e-3 || d < -1e-3 || g.Foreground != tc.fg {
				t.Errorf("%s: glyph %d has opacity %g and colour %v, want %g and %v", tc.attrs, i, g.Opacity, g.Foreground, tc.want[i], tc.fg)
			}
		}
	}
}

// inkBox returns the pixels a rendering covers and their mean colour.
func inkBox(s *gfx.Surface) (x0, y0, x1, y1 int, r, g, b float64) {
	x0, y0 = s.W, s.H
	n := 0.0
	for y := range s.H {
		for x := range s.W {
			p := s.Pix[y*s.Stride+x*4:]
			if p[3] < 128 {
				continue
			}
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x+1), max(y1, y+1)
			r, g, b, n = r+float64(p[2]), g+float64(p[1]), b+float64(p[0]), n+1
		}
	}
	return x0, y0, x1, y1, r / n, g / n, b / n
}

// Colour glyphs clip, mask, filter and transform like other content.
// 😀 is a bitmap about 60 px wide at font-size 50, 🐶 a COLR paint.
func TestGlyphRender(t *testing.T) {
	fonts := emojiFonts(t)
	bitmap := parseFont(t, fontData(t, "NotoColorEmojiCBDT.subset.ttf"))
	fonts["Bitmap"] = bitmap
	for _, em := range []struct{ family, char string }{{"Color", "🐶"}, {"Bitmap", "😀"}} {
		text := func(attrs string) string {
			return `<text x="50" y="60" font-size="50" font-family="` + em.family + `" ` + attrs + `>` + em.char + `</text>`
		}
		draw := func(body string) *gfx.Surface {
			return buildText(t, body, &Options{Fonts: fonts}).Rasterize(200, 100)
		}
		x0, y0, x1, y1, r, g, b := inkBox(draw(text("")))
		if x1-x0 < 40 || y1-y0 < 40 || x0 < 45 || x1 > 120 || y1 > 80 {
			t.Fatalf("%s: drawn in (%d, %d)-(%d, %d)", em.char, x0, y0, x1, y1)
		}
		if r < g || g < b || r-b < 20 {
			t.Errorf("%s: mean colour %.0f %.0f %.0f, want an emoji's", em.char, r, g, b)
		}
		same := func(what string, s *gfx.Surface, dx, dy, tol int) {
			t.Helper()
			a0, b0, a1, b1, _, _, _ := inkBox(s)
			for _, d := range []int{a0 - x0 - dx, a1 - x1 - dx, b0 - y0 - dy, b1 - y1 - dy} {
				if d > tol || d < -tol {
					t.Errorf("%s %s: drawn in (%d, %d)-(%d, %d), want (%d, %d)-(%d, %d) moved by (%d, %d)", em.char, what, a0, b0, a1, b1, x0, y0, x1, y1, dx, dy)
					return
				}
			}
		}
		same("moved", draw(`<g transform="translate(20 10)">`+text("")+`</g>`), 20, 10, 0)
		clip := draw(`<clipPath id="c">` + text("") + `</clipPath><rect width="200" height="100" fill="lime" clip-path="url(#c)"/>`)
		same("clip path", clip, 0, 0, 1)
		if _, _, _, _, r, g, b := inkBox(clip); r > 1 || b > 1 || g < 200 {
			t.Errorf("%s clip path: mean colour %.0f %.0f %.0f, want green", em.char, r, g, b)
		}
		same("alpha mask", draw(`<mask id="m" style="mask-type:alpha">`+text("")+`</mask><rect width="200" height="100" fill="lime" mask="url(#m)"/>`), 0, 0, 1)
		same("filter", draw(text(`style="filter:brightness(.5)"`)), 0, 0, 1)
		// A shadow far outside the text's own box is not cut off.
		x, _, X, _, _, _, _ := inkBox(draw(text(`style="filter:drop-shadow(60px 0 blue)"`)))
		if x != x0 || X < x1+58 || X > x1+62 {
			t.Errorf("%s shadow: drawn from %d to %d, want %d to %d", em.char, x, X, x0, x1+60)
		}
		// Synthetic oblique leans right above the baseline.
		if x, _, X, _, _, _, _ := inkBox(draw(text(`font-style="italic"`))); X < x1+4 || x < x0-6 {
			t.Errorf("%s italic: drawn from %d to %d, upright %d to %d", em.char, x, X, x0, x1)
		}
	}
}

// The work of colour glyphs is bounded for a whole rendering, not only
// for each glyph: 😀 as thousands of layers, thousands of times.
func TestGlyphBudget(t *testing.T) {
	colr := fontData(t, "NotoColorEmojiCOLR.subset.ttf")
	id := uint16(parseFont(t, colr).GlyphIndex('🐶'))
	em := map[uint16][4]int16{id: {0, 0, 1000, 1000}}
	root, layers := colrtest.Grid(60, 255, colrtest.Solid())
	silentRoot, silent := colrtest.Grid(64, 255, colrtest.Layers(0, 0))
	for _, tc := range []struct {
		name   string
		root   []byte
		layers [][]byte
	}{
		{"many fills", root, layers},
		{"paints that draw nothing", silentRoot, silent},
	} {
		f := parseFont(t, colrtest.SwapTable(t, colr, "COLR", colrtest.V1Clip(map[uint16][]byte{id: tc.root}, tc.layers, em)))
		doc := buildText(t, `<text y="50" font-family="F">`+strings.Repeat("🐶", 20000)+`</text>`, &Options{Fonts: families{"F": f}})
		if n := len(glyphs(doc)); n != 20000 {
			t.Fatalf("%s: %d glyphs", tc.name, n)
		}
		r := doc.render(gfx.NewSurface(64, 64))
		if r.dropped == 0 {
			t.Errorf("%s: no glyph was left out, work %d of %d", tc.name, r.work, r.maxWork)
		}
		if r.work > r.maxWork+r.maxWork/8 {
			t.Errorf("%s: work %d of %d", tc.name, r.work, r.maxWork)
		}
	}
	// Ordinary emoji are far within it.
	s := gfx.NewSurface(200, 200)
	r := buildText(t, strings.Repeat(`<text y="50" font-family="Color">🐶🐝🌓🥳</text>`, 100), &Options{Fonts: emojiFonts(t)}).render(s)
	if r.dropped != 0 || r.work > r.maxWork/4 {
		t.Errorf("400 emoji: %d left out, work %d of %d", r.dropped, r.work, r.maxWork)
	}
	t.Logf("400 emoji of 16 px: work %d", r.work)
}

func BenchmarkEmojiText(b *testing.B) {
	doc, err := ParseString(textHead+strings.Repeat(`<text y="50" font-family="Color">🐶🐝🌓🥳</text>`, 100)+`</svg>`, &Options{Fonts: emojiFonts(b)})
	if err != nil {
		b.Fatal(err)
	}
	var r *renderer
	for b.Loop() {
		r = doc.render(gfx.NewSurface(200, 200))
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(r.work), "ns/unit")
}

// Apple's emoji font has a plain glyph for the digit of a keycap and a
// colour one for the whole. The digit alone, also with U+FE0F, comes from
// the text font.
func TestSystemKeycap(t *testing.T) {
	if testing.Short() {
		t.Skip("scans the system's fonts")
	}
	fonts := SystemFonts()
	if len(glyphs(buildText(t, `<text y="50">😀</text>`, &Options{Fonts: fonts}))) != 1 {
		t.Skip("no colour emoji font installed")
	}
	for _, tc := range []struct {
		text string
		n    int
	}{{"1\ufe0f\u20e3", 1}, {"a#\ufe0f\u20e3 *\ufe0f\u20e3", 2}, {"😀1\ufe0f\u20e3", 2}, {"1", 0}, {"12", 0}} {
		if n := len(glyphs(buildText(t, `<text y="50">`+tc.text+`</text>`, &Options{Fonts: fonts}))); n != tc.n {
			t.Errorf("%+q: %d colour glyphs, want %d", tc.text, n, tc.n)
		}
	}
}
