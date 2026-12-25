package svg

import (
	"encoding/xml"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/web/css"
)

var (
	testFontsOnce sync.Once
	testFontSet   *FontSet
)

// testFonts is a FontSet over font/shape's test fonts: DejaVu Sans
// (Latin, Hebrew, Arabic), JetBrains Mono and Noto Sans subsets.
func testFonts(t testing.TB) *FontSet {
	testFontsOnce.Do(func() {
		fonts := sysfont.Scan("../../font/shape/testdata")
		testFontSet = NewFontSet(fonts, &FontSetOptions{Generic: map[string][]string{
			"serif":      {"DejaVu Sans"},
			"sans-serif": {"DejaVu Sans"},
			"monospace":  {"JetBrains Mono"},
		}})
	})
	if len(testFontSet.fonts) == 0 {
		t.Skip("no test fonts")
	}
	return testFontSet
}

const textHead = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100">`

// textGroups returns the groups made from <text> elements.
func textGroups(doc *Document) []*Group {
	var out []*Group
	var walk func(g *Group)
	walk = func(g *Group) {
		if g.Text != "" {
			out = append(out, g)
		}
		for _, n := range g.Children {
			if c, ok := n.(*Group); ok {
				walk(c)
			}
		}
	}
	walk(doc.Root)
	return out
}

func buildText(t *testing.T, body string, opts *Options) *Document {
	t.Helper()
	if opts == nil {
		opts = &Options{}
	}
	if opts.Fonts == nil {
		opts.Fonts = testFonts(t)
	}
	doc, err := ParseString(textHead+body+`</svg>`, opts)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestTextNeedsFonts(t *testing.T) {
	doc, err := ParseString(textHead+`<text x="10" y="50">Hello</text></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gs := textGroups(doc); len(gs) != 0 {
		t.Errorf("text drawn without Options.Fonts: %d groups", len(gs))
	}
}

func TestTextBasic(t *testing.T) {
	doc := buildText(t, `<text id="t" x="10" y="50" font-size="20" fill="#f00">Hello</text>`, nil)
	gs := textGroups(doc)
	if len(gs) != 1 {
		t.Fatalf("got %d text groups", len(gs))
	}
	g := gs[0]
	if g.Text != "Hello" || g.ID != "t" {
		t.Errorf("Text %q ID %q", g.Text, g.ID)
	}
	if len(g.Children) != 1 {
		t.Fatalf("got %d children", len(g.Children))
	}
	p := g.Children[0].(*Path)
	if p.Fill == nil || p.Fill.Paint.(Color).Color != gfx.RGB(255, 0, 0) {
		t.Errorf("fill %+v", p.Fill)
	}
	b := p.Data.Bounds()
	// Cap height of DejaVu Sans is 0.73 em; "Hello" is about 2.7 em wide.
	if b.X < 10 || b.X > 13 || math.Abs(b.Y+b.H-50) > 0.5 || b.H < 13 || b.H > 16 || b.W < 45 || b.W > 60 {
		t.Errorf("bounds %+v", b)
	}
	img := doc.Rasterize(200, 100)
	if c := img.At(int(b.X+1), int(b.Y+b.H-1)); c == nil {
		t.Error("no pixel")
	}
}

func TestTextWhiteSpace(t *testing.T) {
	tests := []struct{ body, want string }{
		{`<text>  a   b  </text>`, "a b"},
		{"<text>\n a\tb\n</text>", "a b"},
		{`<text>a <tspan> b </tspan> c</text>`, "a b c"},
		{`<text xml:space="preserve">  a  b </text>`, "  a  b "},
		{`<text>a<tspan xml:space="preserve">  b  </tspan>c</text>`, "a  b  c"},
		{`<text><tspan>a </tspan><tspan> b</tspan></text>`, "a b"},
		{`<text>a<tspan> b</tspan></text>`, "a b"},
		{`<text>a<tspan> </tspan><tspan> </tspan>b<tspan> </tspan></text>`, "a b"},
		{`<text xml:space="preserve">a <tspan xml:space="default"> </tspan>b</text>`, "a  b"},
		{`<text>a <tspan xml:space="preserve"> b</tspan></text>`, "a  b"},
		{`<text> <tspan xml:space="preserve"> a </tspan> </text>`, " a "},
		{`<text>a <tspan display="none">x</tspan> b</text>`, "a xb"},
	}
	for _, tc := range tests {
		gs := textGroups(buildText(t, tc.body, nil))
		if len(gs) != 1 || gs[0].Text != tc.want {
			var got []string
			for _, g := range gs {
				got = append(got, g.Text)
			}
			t.Errorf("%s: got %q, want %q", tc.body, got, tc.want)
		}
	}
}

// textBounds is the union of a text group's path bounds.
func textBounds(t *testing.T, doc *Document) gfx.Rect {
	t.Helper()
	gs := textGroups(doc)
	if len(gs) == 0 {
		t.Fatal("no text")
	}
	return groupBounds(gs[0])
}

func TestTextAnchor(t *testing.T) {
	start := textBounds(t, buildText(t, `<text x="100" y="50">Hello</text>`, nil))
	mid := textBounds(t, buildText(t, `<text x="100" y="50" text-anchor="middle">Hello</text>`, nil))
	end := textBounds(t, buildText(t, `<text x="100" y="50" text-anchor="end">Hello</text>`, nil))
	if math.Abs(start.X-100) > 2 {
		t.Errorf("start %+v", start)
	}
	if c := mid.X + mid.W/2; math.Abs(c-100) > 2 {
		t.Errorf("middle %+v", mid)
	}
	if r := end.X + end.W; math.Abs(r-100) > 2 {
		t.Errorf("end %+v", end)
	}
}

func TestTextPositions(t *testing.T) {
	doc := buildText(t, `<text x="10 60 110" y="50 50 90" font-size="20">lll</text>`, nil)
	g := textGroups(doc)[0]
	p := g.Children[0].(*Path)
	// Three separate glyphs: count the subpaths' x positions.
	var xs []float64
	p.Data.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		if op == gfx.PathMoveTo {
			xs = append(xs, pts[0].X)
		}
	})
	if len(xs) != 3 || xs[0] > 20 || xs[1] < 60 || xs[1] > 70 || xs[2] < 110 {
		t.Errorf("glyph starts %v", xs)
	}
	b := p.Data.Bounds()
	if b.Y+b.H < 89 {
		t.Errorf("third glyph not moved down: %+v", b)
	}
	// dx shifts the character and everything after it.
	a := textBounds(t, buildText(t, `<text x="10" y="50">ab</text>`, nil))
	s := textBounds(t, buildText(t, `<text x="10" y="50" dx="0 30">ab</text>`, nil))
	if d := s.W - a.W; math.Abs(d-30) > 0.5 {
		t.Errorf("dx widened by %v", d)
	}
}

func TestTextDecoration(t *testing.T) {
	doc := buildText(t, `<text x="10" y="50" text-decoration="underline line-through">Hi</text>`, nil)
	g := textGroups(doc)[0]
	if len(g.Children) != 3 {
		t.Fatalf("got %d children, want underline, glyphs, line-through", len(g.Children))
	}
	ul := g.Children[0].(*Path).Data.Bounds()
	lt := g.Children[2].(*Path).Data.Bounds()
	if ul.Y+ul.H/2 < 50 || lt.Y > 50 || ul.H > 3 {
		t.Errorf("underline %+v line-through %+v", ul, lt)
	}
}

func TestTextBidi(t *testing.T) {
	// Hebrew is laid out right to left: the first letter is rightmost.
	doc := buildText(t, `<text x="10" y="50" font-size="20">אב</text>`, nil)
	p := textGroups(doc)[0].Children[0].(*Path)
	var xs []float64
	p.Data.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		if op == gfx.PathMoveTo {
			xs = append(xs, pts[0].X)
		}
	})
	if len(xs) < 2 {
		t.Fatalf("subpaths %v", xs)
	}
	one := textBounds(t, buildText(t, `<text x="10" y="50" font-size="20">א</text>`, nil))
	two := textBounds(t, buildText(t, `<text x="10" y="50" font-size="20">אב</text>`, nil))
	// Alef is drawn last in visual order, so the box grows to the left
	// of it: its right edge moves right.
	if !(two.X+two.W > one.X+one.W+5) {
		t.Errorf("alef %+v, alef bet %+v", one, two)
	}
}

func TestTextLimits(t *testing.T) {
	doc := buildText(t, `<text x="10" y="50">Hello</text><text x="10" y="80">abc</text>`, &Options{MaxTextChars: 7})
	gs := textGroups(doc)
	if len(gs) != 1 || gs[0].Text != "Hello" {
		t.Errorf("MaxTextChars 7: got %d groups", len(gs))
	}
	// Each span's path counts against MaxNodes.
	var b strings.Builder
	b.WriteString(`<text x="10" y="50">`)
	for i := 0; i < 2000; i++ {
		b.WriteString(`<tspan>a</tspan>`)
	}
	b.WriteString(`</text>`)
	doc = buildText(t, b.String(), &Options{MaxNodes: 500})
	n := 0
	for _, g := range textGroups(doc) {
		n += len(g.Children)
	}
	if n > 500 {
		t.Errorf("%d paths past MaxNodes 500", n)
	}
}

func TestTextFallbackAndFeatures(t *testing.T) {
	// JetBrains Mono lacks Hebrew: those characters come from DejaVu.
	doc := buildText(t, `<text x="10" y="50" font-family="JetBrains Mono">aא</text>`, nil)
	p := textGroups(doc)[0].Children[0].(*Path)
	n := 0
	p.Data.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		if op == gfx.PathMoveTo {
			n++
		}
	})
	if n < 2 {
		t.Errorf("fallback glyph missing: %d subpaths", n)
	}
	// An unknown family falls back to serif.
	if gs := textGroups(buildText(t, `<text x="10" y="50" font-family="Nope">a</text>`, nil)); len(gs) != 1 {
		t.Error("unknown family drew nothing")
	}
	// A bad tag makes font-feature-settings invalid; this must not panic.
	buildText(t, `<text x="10" y="50" style="font-feature-settings: 'liga' 0, 'x'">fi</text>`, nil)
}

func TestTextPaintBBox(t *testing.T) {
	// objectBoundingBox gradients on text use the whole text's box.
	doc := buildText(t, `<linearGradient id="g"><stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>
<text x="10" y="50" fill="url(#g)">a<tspan>b</tspan></text>`, nil)
	g := textGroups(doc)[0]
	if len(g.Children) != 2 {
		t.Fatalf("children %d", len(g.Children))
	}
	l0 := g.Children[0].(*Path).Fill.Paint.(*LinearGradient)
	l1 := g.Children[1].(*Path).Fill.Paint.(*LinearGradient)
	if l0.Transform != l1.Transform {
		t.Errorf("spans use different boxes: %v %v", l0.Transform, l1.Transform)
	}
}

// FuzzText builds random text with nested spans and position lists; it
// must not panic and must stay fast.
func FuzzText(f *testing.F) {
	f.Add("abc", "10 20", "1 2 3", "0 10", 0, false)
	f.Add("שלום abc", "", "", "", 2, true)
	f.Add(" a \t b ", "1", "-5", "45 90", 5, false)
	fonts := testFonts(f)
	f.Fuzz(func(t *testing.T, text, xs, dxs, rot string, depth int, preserve bool) {
		if len(text) > 200 || len(xs) > 100 || len(dxs) > 100 || len(rot) > 100 {
			return
		}
		depth = depth % 8
		if depth < 0 {
			depth = -depth
		}
		var b strings.Builder
		b.WriteString(textHead)
		b.WriteString(`<text x="` + escAttr(xs) + `" y="40" dx="` + escAttr(dxs) + `" rotate="` + escAttr(rot) + `"`)
		if preserve {
			b.WriteString(` xml:space="preserve"`)
		}
		b.WriteString(`>`)
		if preserve {
			b.WriteString(`<textPath path="M 0 20 C ` + escAttr(xs) + `" startOffset="` + escAttr(dxs) + `" textLength="` + escAttr(rot) + `">` + escText(text) + `</textPath>`)
		}
		for i := 0; i < depth; i++ {
			b.WriteString(`<tspan dy="` + escAttr(dxs) + `" font-size="` + escAttr(xs) + `" text-decoration="underline" letter-spacing="` + escAttr(dxs) + `">` + escText(text))
		}
		b.WriteString(escText(text))
		for i := 0; i < depth; i++ {
			b.WriteString(`</tspan>`)
		}
		b.WriteString(`</text></svg>`)
		doc, err := ParseString(b.String(), &Options{Fonts: fonts})
		if err != nil {
			return
		}
		checkWork(t, doc.render(gfx.NewSurface(50, 25)))
	})
}

func escAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;").Replace(s)
}

func escText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// TestTextScale checks that hostile text stays near linear: alternating
// scripts, many spans in one chunk, deep nesting and many font sizes on
// a variable font.
func TestTextScale(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	checkTextGrowth(t, "alternating", 2000, func(n int) string {
		return `<text x="0" y="50">` + strings.Repeat("aα", n) + `</text>`
	})
	checkTextGrowth(t, "spans", 1000, func(n int) string {
		return `<text x="0" y="50" text-decoration="underline">` + strings.Repeat(`<tspan>a</tspan>`, n) + `</text>`
	})
	checkTextGrowth(t, "nested", 400, func(n int) string {
		return `<text x="0" y="50">` + strings.Repeat(`<tspan baseline-shift="1">a`, n) + strings.Repeat(`</tspan>`, n) + `</text>`
	})
	checkTextGrowth(t, "sizes", 250, func(n int) string {
		var b strings.Builder
		b.WriteString(`<text x="0" y="50" font-family="Noto Sans">`)
		for i := 0; i < n; i++ {
			b.WriteString(`<tspan font-size="` + strconv.Itoa(10+i) + `">a</tspan>`)
		}
		b.WriteString(`</text>`)
		return b.String()
	})
}

// checkTextGrowth checks that parsing a document grows about linearly
// from size n to 8n, and that it draws text.
func checkTextGrowth(t *testing.T, name string, n int, body func(n int) string) {
	t.Helper()
	fonts := testFonts(t)
	parse := func(src string) *Document {
		doc, err := ParseString(src, &Options{Fonts: fonts, MaxNodes: -1})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return doc
	}
	if len(textGroups(parse(textHead+body(8*n)+`</svg>`))) == 0 {
		t.Errorf("%s: no text", name)
	}
	if testutil.RaceEnabled || testing.Short() {
		return
	}
	testutil.CheckGrowth(t, n, 8*n, 1.6, func(n int) func() {
		src := textHead + body(n) + `</svg>`
		return func() { parse(src) }
	})
}

func TestTextHiddenSpanLists(t *testing.T) {
	// Characters of a display: none span take entries when the lists
	// are assigned but not when they are read, as in resvg and Chrome:
	// here the 50 shift lands on "e".
	a := textBounds(t, buildText(t, `<text x="10" y="50" dx="0 0 0 50">ab<tspan display="none">c</tspan>de</text>`, nil))
	b := textBounds(t, buildText(t, `<text x="10" y="50" dx="0 0 0 0 50">ab<tspan display="none">c</tspan>de</text>`, nil))
	c := textBounds(t, buildText(t, `<text x="10" y="50">abde</text>`, nil))
	if math.Abs(a.W-c.W-50) > 0.5 || math.Abs(b.W-c.W) > 0.5 {
		t.Errorf("widths %v %v %v", a.W, b.W, c.W)
	}
}

func TestTextPath(t *testing.T) {
	// Along a vertical line going down, glyphs stack downwards.
	doc := buildText(t, `<path id="p" d="M 50 10 L 50 190"/>
<text font-size="10"><textPath href="#p">llll</textPath></text>`, nil)
	b := textBounds(t, doc)
	if b.H < 8 || b.W > 10 || b.Y < 9 || b.X < 49 {
		t.Errorf("text on a vertical path: %+v", b)
	}
	// startOffset moves the text along the path.
	doc = buildText(t, `<path id="p" d="M 0 50 L 200 50"/>
<text font-size="10"><textPath href="#p" startOffset="50%">l</textPath></text>`, nil)
	if b := textBounds(t, doc); b.X < 98 || b.X > 104 {
		t.Errorf("startOffset 50%%: %+v", b)
	}
	// The SVG 2 path attribute, and characters past the end are hidden.
	doc = buildText(t, `<text font-size="10"><textPath path="M 0 50 L 20 50">llllllllllllllllllll</textPath></text>`, nil)
	if b := textBounds(t, doc); b.X+b.W > 22 {
		t.Errorf("characters past the path's end drawn: %+v", b)
	}
	// A textPath without a path draws nothing, and the text after it
	// starts a new chunk.
	doc = buildText(t, `<text x="10" y="50">a<textPath href="#none">bbbb</textPath>c</text>`, nil)
	if gs := textGroups(doc); len(gs) != 1 || len(gs[0].Children) != 1 {
		t.Fatalf("groups %d", len(gs))
	}
}

func TestTextLength(t *testing.T) {
	plain := textBounds(t, buildText(t, `<text x="10" y="50">abc</text>`, nil))
	spaced := textBounds(t, buildText(t, `<text x="10" y="50" textLength="100">abc</text>`, nil))
	scaled := textBounds(t, buildText(t, `<text x="10" y="50" textLength="100" lengthAdjust="spacingAndGlyphs">abc</text>`, nil))
	if spaced.W < 90 || spaced.W > 105 || plain.W > 40 {
		t.Errorf("spacing: plain %v spaced %v", plain.W, spaced.W)
	}
	if scaled.W < 90 || scaled.W > 105 {
		t.Errorf("spacingAndGlyphs: %v", scaled.W)
	}
}

func TestFontVariations(t *testing.T) {
	tests := []struct{ in, want string }{
		{`'wght' 700`, "wght=700;"},
		{`"wdth" 50, 'wght' 300`, "wdth=50;wght=300;"},
		{`normal`, ""},
		{`'wght'`, ""},
		{`'wgh' 1`, ""},
		{`'wght' 1 2`, ""},
	}
	for _, tc := range tests {
		got := fontVariations(css.ParseComponentValues(tc.in))
		if got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTextSyntheticOblique(t *testing.T) {
	// DejaVu Sans in the test set has no italic face: italic slants it.
	up := textBounds(t, buildText(t, `<text x="10" y="50" font-size="40">l</text>`, nil))
	it := textBounds(t, buildText(t, `<text x="10" y="50" font-size="40" font-style="italic">l</text>`, nil))
	if it.W < up.W+5 {
		t.Errorf("upright %+v italic %+v", up, it)
	}
}

func TestTextS5ReviewFixes(t *testing.T) {
	// textLength is that of all the text of an element, less than a pixel of
	// which is beside the letters here.
	plain := textBounds(t, buildText(t, `<text x="10" y="50">ab<tspan>cd</tspan></text>`, nil))
	b := textBounds(t, buildText(t, `<text x="10" y="50" textLength="150">ab<tspan>cd</tspan></text>`, nil))
	if b.W < 146 || b.W > 150 || plain.W > 50 {
		t.Errorf("textLength: width %v (plain %v)", b.W, plain.W)
	}
	// Two runs: the leading and the trailing space both go.
	gs := textGroups(buildText(t, `<text> A<tspan>B </tspan></text>`, nil))
	if len(gs) != 1 || gs[0].Text != "AB" {
		t.Errorf("text %q", gs[0].Text)
	}
	// A second chunk on the same path continues after the first.
	one := textBounds(t, buildText(t, `<path id="p" d="M 0 50 L 200 50"/><text font-size="10"><textPath href="#p">ab</textPath></text>`, nil))
	two := textBounds(t, buildText(t, `<path id="p" d="M 0 50 L 200 50"/><text font-size="10"><textPath href="#p">ab<tspan y="0">cd</tspan></textPath></text>`, nil))
	if two.W < one.W+8 {
		t.Errorf("second chunk overlaps the first: %+v vs %+v", two, one)
	}
	// Many textPaths on one long path share its polyline.
	checkTextGrowth(t, "textPaths", 500, func(n int) string {
		return `<path id="p" d="M 0 0` + strings.Repeat(" C 1 2 3 4 5 6", n/4) + `"/><text>` + strings.Repeat(`<textPath href="#p">x</textPath>`, n) + `</text>`
	})
}

func TestTextWholeReviewFixes(t *testing.T) {
	// Leading punctuation takes the script after it.
	if got := resolveScripts([]rune("«(שלום")); got[0] != "Hebr" || got[1] != "Hebr" {
		t.Errorf("leading scripts %v", got)
	}
	if got := resolveScripts([]rune("1+2")); got[0] != "" {
		t.Errorf("all common %v", got)
	}
	// Nested rotate lists: the inner list wins, and each list's last
	// value repeats to the end of its own element.
	el := func(rot string, start, end int) textEl {
		e := &Element{Name: "tspan"}
		if rot != "" {
			e.Attr = []xml.Attr{{Name: xml.Name{Local: "rotate"}, Value: rot}}
		}
		return textEl{e: e, start: start, end: end}
	}
	d := &textDoc{n: 8, els: []textEl{el("1 2", 0, 8), el("7", 3, 5), el("9 8 6", 6, 7)}}
	d.rotate = make([]float64, d.n)
	(&conv{}).rotations(d)
	if want := []float64{1, 2, 2, 7, 7, 2, 9, 2}; !slices.Equal(d.rotate, want) {
		t.Errorf("rotate %v, want %v", d.rotate, want)
	}
	// Against the direct rule on random nestings.
	rng := rand.New(rand.NewPCG(1, 2))
	for iter := 0; iter < 200; iter++ {
		n := 1 + rng.IntN(30)
		d := &textDoc{n: n, els: []textEl{el("0", 0, n)}}
		var nest func(lo, hi, depth int)
		nest = func(lo, hi, depth int) {
			for lo < hi && depth < 4 {
				a := lo + rng.IntN(hi-lo)
				b := a + rng.IntN(hi-a+1)
				var vs []string
				for k := rng.IntN(4); k > 0; k-- {
					vs = append(vs, strconv.Itoa(1+rng.IntN(99)))
				}
				d.els = append(d.els, el(strings.Join(vs, " "), a, b))
				nest(a, b, depth+1)
				lo = b + 1
			}
		}
		nest(0, n, 0)
		want := make([]float64, n)
		for _, e := range d.els {
			v, _ := e.e.attr("rotate")
			rs, ok := parseNumbers(v)
			if !ok || len(rs) == 0 || e.end == e.start {
				continue
			}
			last := 0.0
			for i := 0; i < e.end-e.start; i++ {
				if i < len(rs) {
					last = rs[i]
				}
				want[e.start+i] = last
			}
		}
		d.rotate = make([]float64, n)
		(&conv{}).rotations(d)
		if !slices.Equal(d.rotate, want) {
			t.Fatalf("rotate %v, want %v", d.rotate, want)
		}
	}
	// Deep nesting and long runs of white space stay linear.
	checkTextGrowth(t, "rotate", 250, func(n int) string {
		return `<text rotate="1">` + strings.Repeat(`<tspan rotate="2">x`, n) + strings.Repeat("y", 25*n) + strings.Repeat(`</tspan>`, n) + `</text>`
	})
	checkTextGrowth(t, "white space", 500, func(n int) string {
		return `<text>a` + strings.Repeat(`<tspan>`+strings.Repeat(" ", 100)+`</tspan>`, n) + `b</text>`
	})
	// Raw text far past the budget is dropped before it is copied.
	big := `<text>` + strings.Repeat("abcdefgh", 1<<14) + `</text><text x="10" y="50">ok</text>`
	if gs := textGroups(buildText(t, big, &Options{MaxTextChars: 100})); len(gs) != 0 {
		t.Errorf("over budget: %d text groups", len(gs))
	}
}

func TestTextSecurityReviewFixes(t *testing.T) {
	// Zero-length segments of a text path are dropped, so lookups at
	// the start of the path stay fast.
	checkTextGrowth(t, "zero-length segments", 1000, func(n int) string {
		return `<path id="p" d="M0 50` + strings.Repeat(" L0 50", 10*n) + ` L200 50"/><text letter-spacing="-1000" font-size="10"><textPath href="#p">` + strings.Repeat("x", n) + `</textPath></text>`
	})
	g := newFlowGeom(mustPath(t, "M0 0 L0 0 L0 0 L10 0 L10 0 L20 0"), 100)
	if len(g.segs) != 2 || g.length != 20 {
		t.Errorf("segments %d, length %v", len(g.segs), g.length)
	}
	if g := newFlowGeom(mustPath(t, "M5 5 L5 5 L5 5"), 100); len(g.segs) != 1 {
		t.Errorf("a path of zero length keeps one segment, has %d", len(g.segs))
	}

	// Many text elements under a deep tree walk it once.
	checkTextGrowth(t, "deep text ancestors", 500, func(n int) string {
		return `<defs>` + strings.Repeat(`<g>`, n) + `<text id="t" x="10" y="50">x</text>` + strings.Repeat(`</g>`, n) + `</defs>` + strings.Repeat(`<use href="#t"/>`, n)
	})
	// The inherited values still come through.
	if b := textBounds(t, buildText(t, `<g writing-mode="inherit" xml:space="preserve"><g dominant-baseline="hanging"><text x="10" y="50"> x</text></g></g>`, nil)); b.Y < 50 || b.X < 12 {
		t.Errorf("inherited attributes: %+v", b)
	}

	// Glyph outlines stop at the budget.
	c := &conv{opts: &Options{Fonts: testFonts(t)}}
	fs := testFonts(t)
	k, ok := fs.match(FontRequest{Families: []string{"DejaVu Sans"}, Weight: 400}, 'H')
	if !ok {
		t.Fatal("no DejaVu Sans")
	}
	f := fs.load(k)
	id := f.GlyphIndex('H')
	n := len(c.glyphOutline(f, id))
	c.textCache().glyphSegsLeft = 2*n + 1
	p := gfx.NewPath()
	for i := 0; i < 5; i++ {
		c.appendGlyph(p, placedGlyph{face: f, id: id, scale: 0.01}, gfx.Identity)
	}
	moves := 0
	p.Walk(func(op gfx.PathOp, _ []gfx.Point) {
		if op == gfx.PathMoveTo {
			moves++
		}
	})
	if one := countMoves(f, id); moves != 2*one {
		t.Errorf("glyphs drawn: %d moves, want %d", moves, 2*one)
	}
}

func countMoves(f *sfnt.Font, id sfnt.GlyphID) int {
	var o sfnt.Outline
	if f.LoadGlyph(id, &o) != nil {
		return 0
	}
	n := 0
	for _, s := range o.Segments {
		if s.Op == sfnt.MoveTo {
			n++
		}
	}
	return n
}

func mustPath(t *testing.T, d string) *gfx.Path {
	t.Helper()
	p, ok := ParsePathData(d)
	if !ok {
		t.Fatalf("path %q", d)
	}
	return p
}

// TestTextAfterPath: text after a <textPath> goes on at the path's end,
// however far along it the characters got.
func TestTextAfterPath(t *testing.T) {
	for _, tc := range []struct {
		name, attrs string
		x           float64
	}{{"start", "", 200}, {"offset", `startOffset="50"`, 200}, {"other side", `side="right"`, 20}} {
		d := buildText(t, `<defs><path id="p" d="M20 60H200"/></defs><text><textPath href="#p" `+tc.attrs+`>H</textPath><tspan fill="red">H</tspan></text>`, nil)
		gs := textGroups(d)
		if len(gs) != 1 || len(gs[0].Children) != 2 {
			t.Fatalf("%s: %d groups", tc.name, len(gs))
		}
		b := gs[0].Children[1].(*Path).Data.Bounds()
		if b.X < tc.x || b.X > tc.x+4 || math.Abs(b.Y+b.H-60) > 0.5 {
			t.Errorf("%s: the text after the path is at %+v, want it at %v, 60", tc.name, b, tc.x)
		}
	}
}
