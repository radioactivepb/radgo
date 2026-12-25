package svg

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestParsePathData(t *testing.T) {
	ops := func(d string) string {
		p, ok := ParsePathData(d)
		var b strings.Builder
		p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
			fmt.Fprint(&b, "MLQCZ"[op:op+1])
			for _, q := range pts {
				fmt.Fprintf(&b, " %g,%g", q.X, q.Y)
			}
			b.WriteByte(';')
		})
		if !ok {
			b.WriteString("!")
		}
		return b.String()
	}
	for _, c := range []struct{ d, want string }{
		{"M10 20L30 40", "M 10,20;L 30,40;"},
		{"m10,20 l5-5h10v10z", "M 10,20;L 15,15;L 25,15;L 25,25;Z;"},
		{"M1.5.5.5.5", "M 1.5,0.5;L 0.5,0.5;"},
		{"M0 0 1e1 0", "M 0,0;L 10,0;"},
		{"M0 0Q10 0 10 10T20 20", "M 0,0;Q 10,0 10,10;Q 10,20 20,20;"},
		// A comma may stand between the numbers of a command and those of
		// the same command again.
		{"m1,2c1,0,2,0,3,1,1,0,2,0,3,1", "M 1,2;C 2,2 3,2 4,3;C 5,3 6,3 7,4;"},
		{"M0,0,1,1,2,2 , 3,3", "M 0,0;L 1,1;L 2,2;L 3,3;"},
		{"M0 0A0 1 0 0 1 2,0,0,1,0,0,1,4,0z", "M 0,0;L 2,0;L 4,0;Z;"},
		{"M0 0H1,2V3,4,L5 6,z", "M 0,0;L 1,0;L 2,0;L 2,3;L 2,4;L 5,6;Z;"},
		{"M0 0L1 1,,2 2", "M 0,0;L 1,1;!"},
		{"M,0 0", "!"},
		// An error keeps what came before it.
		{"M0 0L10 0L", "M 0,0;L 10,0;!"},
		{"L10 0", "!"},
		// A command after Z starts at the subpath's start.
		{"M5 5L9 9Zl1 0", "M 5,5;L 9,9;Z;M 5,5;L 6,5;"},
	} {
		if got := ops(c.d); got != c.want {
			t.Errorf("%q: got %q, want %q", c.d, got, c.want)
		}
	}
}

func TestParseTransform(t *testing.T) {
	for _, c := range []struct {
		v    string
		want gfx.Affine
		ok   bool
	}{
		{"translate(10)", gfx.Affine{A: 1, B: 0, C: 0, D: 1, E: 10, F: 0}, true},
		{"scale(2 3)", gfx.Affine{A: 2, B: 0, C: 0, D: 3, E: 0, F: 0}, true},
		{"translate(10,0) scale(2)", gfx.Affine{A: 2, B: 0, C: 0, D: 2, E: 10, F: 0}, true},
		{"matrix(1 2 3 4 5 6)", gfx.Affine{A: 1, B: 2, C: 3, D: 4, E: 5, F: 6}, true},
		{"scale(2", gfx.Affine{}, false},
		{"skewX()", gfx.Affine{}, false},
	} {
		got, ok := ParseTransform(c.v)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%q: got %v %v, want %v %v", c.v, got, ok, c.want, c.ok)
		}
	}
}

func pixel(t *testing.T, src string, w, h, x, y int) gfx.Color {
	t.Helper()
	doc, err := ParseString(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, a := doc.Rasterize(w, h).At(x, y).RGBA()
	return gfx.RGBA(uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(a>>8))
}

func TestRender(t *testing.T) {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="20" height="20">`
	red, green := gfx.RGB(255, 0, 0), gfx.RGB(0, 128, 0)
	for _, c := range []struct {
		name, body string
		x, y       int
		want       gfx.Color
	}{
		{"css beats attribute", `<style>rect{fill:green}</style><rect width="20" height="20" fill="red"/>`, 10, 10, green},
		{"inherit fill", `<g fill="green"><rect width="20" height="20"/></g>`, 10, 10, green},
		{"use", `<defs><rect id="r" width="10" height="10" fill="green"/></defs><use xlink:href="#r" x="10" y="10"/>`, 15, 15, green},
		{"gradient", `<linearGradient id="g"><stop stop-color="green"/></linearGradient><rect width="20" height="20" fill="url(#g) red"/>`, 10, 10, green},
		{"fallback paint", `<rect width="20" height="20" fill="url(#missing) green"/>`, 10, 10, green},
		{"clip", `<clipPath id="c"><rect width="10" height="20"/></clipPath><rect width="20" height="20" fill="green"/><rect width="20" height="20" fill="red" clip-path="url(#c)" transform="translate(10)"/>`, 5, 10, green},
		{"display none", `<rect width="20" height="20" fill="green"/><rect width="20" height="20" fill="red" display="none"/>`, 10, 10, green},
		{"percent", `<rect width="20" height="20" fill="red"/><rect width="100%" height="50%" y="50%" fill="green"/>`, 10, 15, green},
		{"viewBox", `<svg viewBox="0 0 2 2"><rect width="2" height="2" fill="green"/></svg>`, 19, 19, green},
	} {
		if got := pixel(t, head+c.body+`</svg>`, 20, 20, c.x, c.y); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	_ = red
}

func TestLimits(t *testing.T) {
	// A <use> fan-out that would make 10^9 nodes stops at MaxNodes.
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><defs><rect id="l0" width="1" height="1"/>`)
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&b, `<g id="l%d">`, i)
		for j := 0; j < 10; j++ {
			fmt.Fprintf(&b, `<use xlink:href="#l%d"/>`, i-1)
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</defs><use xlink:href="#l9"/></svg>`)
	if _, err := ParseString(b.String(), &Options{MaxNodes: 10000}); err != nil {
		t.Fatal(err)
	}

	// use cycles are broken.
	cyc := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><g id="a"><use xlink:href="#b"/></g><g id="b"><use xlink:href="#a"/></g></svg>`
	if _, err := ParseString(cyc, nil); err != nil {
		t.Fatal(err)
	}

	// Billion laughs stops at the expansion limit.
	var e strings.Builder
	e.WriteString(`<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY a0 "lollollollol">`)
	for i := 1; i < 10; i++ {
		fmt.Fprintf(&e, `<!ENTITY a%d "%s">`, i, strings.Repeat(fmt.Sprintf("&a%d;", i-1), 10))
	}
	e.WriteString(`]><svg xmlns="http://www.w3.org/2000/svg"><text>&a9;</text></svg>`)
	_, err := ParseString(e.String(), nil)
	if err == nil {
		t.Fatal("entity bomb parsed")
	}

	if _, err := ParseString(`<html/>`, nil); !errors.Is(err, ErrNotSVG) {
		t.Errorf("non-SVG root: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><path d="M0 0L10 10A5 5 0 1 1 3 3z" stroke="red" stroke-dasharray="1 2"/></svg>`))
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><defs><pattern id="p" width="2" height="2"><circle r="1"/></pattern><mask id="m"><rect width="5" height="5" fill="white"/></mask></defs><rect width="10" height="10" fill="url(#p)" mask="url(#m)" transform="rotate(30)"/></svg>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := Parse(bytes.NewReader(data), &Options{MaxNodes: 2000})
		if err != nil {
			return
		}
		doc.Rasterize(16, 16)
	})
}

// rasterSurface returns a size by size surface scaled as Rasterize
// scales it for doc.
func rasterSurface(doc *Document, size int) *gfx.Surface {
	s := gfx.NewSurface(size, size)
	if doc.Width > 0 && doc.Height > 0 {
		s.Scale(float64(size)/doc.Width, float64(size)/doc.Height)
	}
	return s
}

func FuzzPathData(f *testing.F) {
	f.Add("M0 0L10 10A5 5 0 1 1 3 3zq1 2 3 4t5 6s1 2 3 4")
	f.Fuzz(func(t *testing.T, d string) {
		p, _ := ParsePathData(d)
		s := gfx.NewSurface(8, 8)
		s.Fill(p, gfx.RGB(0, 0, 0))
	})
}

// A bombCase builds a document of nested references at a given depth.
type bombCase struct {
	name  string
	depth int // the smaller depth tested; the larger is 8 times it
	build func(depth int) string
}

func bombCases() []bombCase {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200">`
	masks := func(d int) string {
		var b strings.Builder
		b.WriteString(head + `<mask id="m0"><rect width="200" height="200" fill="white"/></mask>`)
		for i := 1; i <= d; i++ {
			fmt.Fprintf(&b, `<mask id="m%d"><rect width="100" height="200" fill="white" mask="url(#m%d)"/><rect x="100" width="100" height="200" fill="white" mask="url(#m%[2]d)"/></mask>`, i, i-1)
		}
		fmt.Fprintf(&b, `<rect width="200" height="200" fill="green" mask="url(#m%d)"/></svg>`, d)
		return b.String()
	}
	// Different transforms defeat the pixel cache; the budget stops it.
	masks2 := func(d int) string {
		var b strings.Builder
		b.WriteString(head + `<mask id="m0" maskUnits="userSpaceOnUse"><rect width="200" height="200" fill="white"/></mask>`)
		for i := 1; i <= d; i++ {
			fmt.Fprintf(&b, `<mask id="m%d" maskUnits="userSpaceOnUse"><rect width="200" height="200" fill="white" mask="url(#m%d)" transform="translate(0.%[1]d)"/><rect width="200" height="200" fill="white" mask="url(#m%[2]d)" transform="translate(0,0.%[1]d)"/></mask>`, i, i-1)
		}
		fmt.Fprintf(&b, `<rect width="200" height="200" fill="green" mask="url(#m%d)"/></svg>`, d)
		return b.String()
	}
	patterns := func(d int) string {
		var b strings.Builder
		b.WriteString(head + `<pattern id="p0" width="10" height="10" patternUnits="userSpaceOnUse"><rect width="5" height="5"/></pattern>`)
		for i := 1; i <= d; i++ {
			fmt.Fprintf(&b, `<pattern id="p%d" width="200" height="200" patternUnits="userSpaceOnUse"><rect width="200" height="100" fill="url(#p%d)" transform="rotate(%[1]d)"/><rect y="100" width="200" height="100" fill="url(#p%[2]d)" transform="rotate(-%[1]d)"/></pattern>`, i, i-1)
		}
		fmt.Fprintf(&b, `<rect width="200" height="200" fill="url(#p%d)"/></svg>`, d)
		return b.String()
	}
	uses := func(d int) string {
		var b strings.Builder
		b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="200" height="200"><rect id="u0" width="1" height="1"/>`)
		for i := 1; i <= d; i++ {
			fmt.Fprintf(&b, `<g id="u%d"><use xlink:href="#u%d"/><use xlink:href="#u%[2]d" x="1"/></g>`, i, i-1)
		}
		fmt.Fprintf(&b, `<use xlink:href="#u%d"/></svg>`, d)
		return b.String()
	}
	// Patterns and masks that use each other; nested opacity groups,
	// alone (collapsed into one layer) and with siblings (live layers
	// are bounded).
	mp := func(d int) string {
		var b strings.Builder
		b.WriteString(head + `<pattern id="p0" width="10" height="10" patternUnits="userSpaceOnUse"><rect width="5" height="5" fill="white"/></pattern><mask id="m0"><rect width="200" height="200" fill="white"/></mask>`)
		for i := 1; i <= d; i++ {
			fmt.Fprintf(&b, `<pattern id="p%d" width="200" height="200" patternUnits="userSpaceOnUse"><rect width="200" height="100" fill="url(#p%d)" mask="url(#m%[2]d)"/><rect y="100" width="200" height="100" fill="url(#p%[2]d)" mask="url(#m%[2]d)"/></pattern>`, i, i-1)
			fmt.Fprintf(&b, `<mask id="m%d"><rect width="200" height="100" fill="url(#p%d)" mask="url(#m%[2]d)"/><rect y="100" width="200" height="100" fill="url(#p%[2]d)" mask="url(#m%[2]d)"/></mask>`, i, i-1)
		}
		fmt.Fprintf(&b, `<rect width="200" height="200" fill="url(#p%d)" mask="url(#m%[1]d)"/></svg>`, d)
		return b.String()
	}
	opacity := func(group string) func(d int) string {
		return func(d int) string {
			return head + strings.Repeat(group, d) + `<rect width="200" height="200" fill="green"/>` + strings.Repeat(`</g>`, d) + `</svg>`
		}
	}
	return []bombCase{
		{"masks", 60, masks},
		{"masks2", 60, masks2},
		{"patterns", 60, patterns},
		{"uses", 30, uses},
		{"masks+patterns", 60, mp},
		{"opacity", 375, opacity(`<g opacity="0.999">`)},
		{"opacity+siblings", 375, opacity(`<g opacity="0.999"><rect width="1" height="1"/>`)},
	}
}

// Nested references must not multiply work: masks (or patterns) that
// each use the previous one twice, a <use> doubling chain and deep
// opacity groups. Each input is built at a depth and at 8 times it. The
// nodes rendered, counted, may grow at most as depth^1.6: the shared,
// cached and budgeted references grow about linearly or less, and
// doubling per level grows millions of times. Parsing, which resolves
// the references, may take at most depth^1.6 more time
// (testutil.CheckGrowth): growth, not time, so a slow or busy machine
// does not fail it.
func TestNestedReferenceBombs(t *testing.T) {
	for _, c := range bombCases() {
		t.Run(c.name, func(t *testing.T) {
			// Work: every group, path and image rendered, counting each
			// time a reference is rendered again. Deterministic, so it
			// does not depend on the machine.
			nodes := func(d, size int) int {
				doc, err := ParseString(c.build(d), &Options{MaxNodes: 20000})
				if err != nil {
					t.Fatal(err)
				}
				return doc.render(rasterSurface(doc, size)).nodes
			}
			for _, size := range []int{200, 1000} {
				ns, nl := nodes(c.depth, size), nodes(8*c.depth, size)
				exp := math.Log(float64(nl)/float64(ns)) / math.Log(8)
				t.Logf("%d px: depth %d -> %d: %d -> %d nodes rendered, exponent %.2f", size, c.depth, 8*c.depth, ns, nl, exp)
				if exp > 1.6 {
					t.Errorf("%d px: depth %d -> %d: %d -> %d nodes rendered, exponent %.2f, want at most 1.6", size, c.depth, 8*c.depth, ns, nl, exp)
				}
			}
			// Time: parsing, which resolves the references, is the part
			// whose cost grows with the depth; rasterizing a deep bomb
			// is dominated by the fixed offscreen pixel budget, which
			// would hide a quadratic term (TASKS L28).
			if testutil.RaceEnabled || testing.Short() {
				t.Log("growth timing skipped under -race and -short; counting checks ran")
				return
			}
			testutil.CheckGrowth(t, c.depth, 8*c.depth, 1.6, func(d int) func() {
				src := c.build(d)
				return func() {
					if _, err := ParseString(src, &Options{MaxNodes: 20000}); err != nil {
						panic(err)
					}
				}
			})
		})
	}
	masks30 := bombCases()[0].build(30)
	// The doubled masks are all white, so the green shows through.
	doc, _ := ParseString(masks30, nil)
	if r, g, b, a := doc.Rasterize(200, 200).At(50, 50).RGBA(); r>>8 != 0 || g>>8 != 128 || b>>8 != 0 || a>>8 != 255 {
		t.Errorf("masked pixel: %d %d %d %d", r>>8, g>>8, b>>8, a>>8)
	}
}

// SVG allows bare numbers for the stroke's lengths in style sheets and style
// attributes, where CSS otherwise wants a unit.
func TestStrokeNumbersInCSS(t *testing.T) {
	const want = "{3 [4 5 1.5 4 5 1.5] 2}"
	for _, src := range []string{
		`<path style="stroke-width:3;stroke-dasharray:4 5,1.5;stroke-dashoffset:2"`,
		`<path style="stroke-width:3px;stroke-dasharray:4px 5,1.5px;stroke-dashoffset:2px"`,
		`<style>.st0{stroke-width:3;stroke-dasharray:4,5 1.5;stroke-dashoffset:2}</style><path class="st0"`,
		`<path stroke-width="3" stroke-dasharray="4 5 1.5" stroke-dashoffset="2"`,
	} {
		d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg">`+src+` stroke="red" d="M0 0H9"/></svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		s := d.Root.Children[0].(*Group).Children[0].(*Path).Stroke.StrokeStyle
		if got := fmt.Sprint(struct {
			w    float64
			dash []float64
			off  float64
		}{s.Width, s.Dash, s.DashOffset}); got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
}
