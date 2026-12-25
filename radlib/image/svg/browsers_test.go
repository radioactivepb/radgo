package svg

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// at is a pixel that a test looks at, and the colour that it has: g for
// green, r for red, b for blue, k for black, - for nothing.
type at struct {
	x, y int
	c    byte
}

func checkPixels(t *testing.T, name, src string, opts *Options, pixels []at) {
	t.Helper()
	d, err := ParseString(src, opts)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	s := d.Rasterize(int(d.Width), int(d.Height))
	colors := map[byte]color.RGBA{'g': {0, 128, 0, 255}, 'r': {255, 0, 0, 255}, 'b': {0, 0, 255, 255}, 'k': {0, 0, 0, 255}, '-': {}}
	for _, p := range pixels {
		if got := s.At(p.x, p.y).(color.RGBA); got != colors[p.c] {
			t.Errorf("%s: pixel %d,%d is %v, want %c", name, p.x, p.y, got, p.c)
		}
	}
}

// TestLikeBrowsers has what the W3C's and librsvg's suites found, each
// checked against Chrome.
func TestLikeBrowsers(t *testing.T) {
	const doc = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="100" height="100">`
	for _, c := range []struct {
		name, src string
		pixels    []at
	}{
		// Geometry properties.
		{"rect from a style sheet", `<style>rect{x:10px;y:20px;width:30px;height:50%;fill:green}</style><rect x="1" width="99" height="99"/>`,
			[]at{{11, 21, 'g'}, {39, 69, 'g'}, {5, 21, '-'}, {41, 21, '-'}, {11, 71, '-'}}},
		{"nothing outside an SVG image shows", `<image x="20" y="20" width="40" height="40" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='40' height='40' overflow='visible'%3E%3Crect x='-40' y='-40' width='200' height='200' fill='green'/%3E%3C/svg%3E"/>`,
			[]at{{21, 21, 'g'}, {59, 59, 'g'}, {19, 40, '-'}, {61, 40, '-'}, {40, 61, '-'}}},
		{"a number without a unit is no length", `<style>rect{width:50}</style><rect width="20" height="20" fill="green"/>`, []at{{10, 10, 'g'}, {30, 10, '-'}}},
		{"but it is one in an attribute", `<rect style="width:50;x:10!important;transform:translate(20)" width="20" height="20" fill="green"/>`, []at{{10, 10, 'g'}, {59, 10, 'g'}, {9, 10, '-'}, {61, 10, '-'}}},
		{"circle from a style", `<circle style="cx:50px;cy:50px;r:20px" r="50" fill="green"/>`, []at{{50, 50, 'g'}, {50, 32, 'g'}, {50, 28, '-'}}},
		{"ellipse, one radius", `<ellipse cx="50" cy="50" style="rx:20px" fill="green"/>`, []at{{50, 32, 'g'}, {32, 50, 'g'}, {50, 28, '-'}}},
		{"rx from a style", `<rect width="40" height="40" style="rx:20px" fill="green"/>`, []at{{20, 20, 'g'}, {1, 1, '-'}}},
		{"var() in an attribute", `<rect width="var(--w, 30px)" height="calc(10px + 20px)" fill="green"/>`, []at{{29, 29, 'g'}, {31, 5, '-'}, {5, 31, '-'}}},
		{"vw and vh", `<g transform="scale(1)"><svg viewBox="0 0 10 10"><rect style="width:5vw;height:2vh" fill="green"/></svg></g>`, []at{{49, 19, 'g'}, {51, 5, '-'}, {5, 21, '-'}}},
		{"d from a style", `<path d="M0 0h90v90h-90z" style="d:path('M10 10h20v20h-20z')" fill="green"/>`, []at{{20, 20, 'g'}, {50, 50, '-'}}},
		{"d: none", `<path d="M0 0h90v90h-90z" style="d:none" fill="red"/>`, []at{{50, 50, '-'}}},
		{"x of use", `<use href="#a" style="x:50px"/><defs><rect id="a" width="20" height="20" fill="green"/></defs>`, []at{{60, 10, 'g'}, {10, 10, '-'}}},
		{"not for an inner svg", `<svg style="width:10px;height:10px"><rect width="50" height="50" fill="green"/></svg>`, []at{{40, 40, 'g'}}},

		// Sizes.
		{"viewBox without a width", `<svg viewBox="0 0 0 10"><rect width="50" height="50" fill="red"/></svg>`, []at{{10, 10, '-'}}},
		{"viewBox that is negative", `<svg viewBox="0 0 -1 10"><rect width="50" height="50" fill="green"/></svg>`, []at{{10, 10, 'g'}}},

		// Clip paths that are shapes.
		{"circle()", `<rect width="80" height="80" fill="green" clip-path="circle(20px at 40px 50%)"/>`, []at{{40, 40, 'g'}, {40, 21, 'g'}, {40, 18, '-'}}},
		{"circle(), to the closest side", `<rect width="80" height="40" fill="green" style="clip-path:circle()"/>`, []at{{40, 2, 'g'}, {58, 20, 'g'}, {62, 20, '-'}}},
		{"circle(), farthest-corner", `<rect width="60" height="80" fill="green" style="clip-path:circle(farthest-corner)"/>`, []at{{0, 0, 'g'}, {59, 79, 'g'}}},
		{"ellipse()", `<rect width="80" height="40" fill="green" style="clip-path:ellipse(closest-side farthest-side at right 20px top 10px)"/>`,
			[]at{{60, 2, 'g'}, {60, 38, 'g'}, {38, 10, '-'}, {42, 10, 'g'}}},
		{"inset()", `<rect width="80" height="80" fill="green" style="clip-path:inset(10px 20px 30% 0 round 10px)"/>`, []at{{30, 30, 'g'}, {0, 10, '-'}, {59, 40, 'g'}, {61, 40, '-'}, {30, 9, '-'}, {30, 57, '-'}}},
		{"rect()", `<rect width="80" height="80" fill="green" style="clip-path:rect(10px auto 50px 20px)"/>`, []at{{79, 49, 'g'}, {19, 30, '-'}, {40, 51, '-'}, {40, 9, '-'}}},
		{"xywh()", `<rect width="80" height="80" fill="green" style="clip-path:xywh(10px 20px 30px 25%)"/>`, []at{{39, 39, 'g'}, {41, 30, '-'}, {20, 41, '-'}}},
		{"polygon()", `<rect width="80" height="80" fill="green" style="clip-path:polygon(evenodd, 0 0, 100% 0, 100% 100%, 0 100%, 0 0, 20px 20px, 60px 20px, 60px 60px, 20px 60px, 20px 20px)"/>`, []at{{10, 40, 'g'}, {40, 40, '-'}}},
		{"-webkit-clip-path", `<rect width="80" height="80" fill="green" style="-webkit-clip-path:inset(20px)"/>`, []at{{40, 40, 'g'}, {10, 40, '-'}}},
		{"path()", `<rect x="10" y="10" width="80" height="80" fill="green" style="clip-path:path('M0 0h20v20h-20z')"/>`, []at{{11, 11, 'g'}, {29, 29, 'g'}, {31, 11, '-'}}},
		{"a box alone", `<rect x="10" y="10" width="20" height="20" stroke-width="10" stroke="green" fill="green" style="clip-path:fill-box"/>`, []at{{11, 11, 'g'}, {8, 20, '-'}}},
		{"the box is the stroke's", `<rect x="20" y="20" width="40" height="40" stroke-width="20" stroke="green" fill="green" style="clip-path:inset(0)"/>`, []at{{11, 11, 'g'}, {69, 69, 'g'}}},
		{"view-box", `<rect width="100" height="100" fill="green" style="clip-path:inset(20px) view-box"/>`, []at{{21, 21, 'g'}, {19, 50, '-'}}},

		// Transforms.
		{"transform-box", `<rect x="40" y="40" width="20" height="20" fill="green" style="transform-box:fill-box;transform-origin:100% 100%;transform:scale(2)"/>`, []at{{21, 21, 'g'}, {59, 59, 'g'}, {61, 61, '-'}, {19, 40, '-'}}},
		{"transform-box, stroke-box", `<rect x="40" y="40" width="20" height="20" fill="green" stroke="green" stroke-width="10" style="transform-box:stroke-box;transform:translate(100%, 0)"/>`, []at{{66, 50, 'g'}, {64, 50, '-'}, {94, 50, 'g'}, {96, 50, '-'}}},
		{"transform-box of a use", `<use href="#a" x="20" y="20" style="transform-box:fill-box;transform-origin:center;transform:scale(2)"/><defs><rect id="a" width="20" height="20" fill="green"/></defs>`, []at{{11, 11, 'g'}, {49, 49, 'g'}, {9, 30, '-'}, {51, 30, '-'}}},
		{"translate in percent", `<rect width="20" height="20" fill="green" style="transform:translate(50%, 20%)"/>`, []at{{51, 21, 'g'}, {69, 39, 'g'}, {45, 30, '-'}, {60, 45, '-'}}},
		{"translate, rotate and scale", `<rect width="20" height="20" fill="green" style="scale:2 1;rotate:90deg;translate:60px 10%;transform:translate(10px)"/>`, []at{{41, 31, 'g'}, {59, 69, 'g'}, {39, 50, '-'}, {61, 50, '-'}, {50, 29, '-'}, {50, 71, '-'}}},
		{"scale in percent, origin", `<rect x="40" y="40" width="20" height="20" fill="green" style="scale:200%;transform-origin:50px 50px;transform-box:view-box"/>`, []at{{31, 31, 'g'}, {69, 69, 'g'}, {29, 50, '-'}}},
		{"rotate around an axis", `<rect width="40" height="40" fill="green" style="rotate:y 60deg"/><rect y="50" width="40" height="40" fill="green" style="rotate:180deg 0 0 -1;transform-origin:20px 70px"/>`, []at{{19, 20, 'g'}, {21, 20, '-'}, {39, 89, 'g'}}},
		{"functions in space", `<rect width="40" height="40" fill="green" style="transform:translate3d(10px,20px,30px) rotateX(30deg) rotateX(30deg) scale3d(1,1,2)"/>`, []at{{11, 21, 'g'}, {49, 39, 'g'}, {30, 41, '-'}, {9, 30, '-'}}},
		{"matrix3d", `<rect width="20" height="20" fill="green" style="transform:perspective(100px) matrix3d(2,0,0,0,0,1,0,0,0,0,1,0,10,20,30,1)"/>`, []at{{11, 21, 'g'}, {49, 39, 'g'}, {30, 41, '-'}}},
		{"math in functions", `<rect width="10" height="10" fill="green" style="transform:scale(calc(1 + 1)) rotate(calc(45deg * 2)) translate(calc(5px + 5%), 0)"/>`, []at{{0, 21, '-'}}},
		{"a bad function spoils the list", `<rect width="10" height="10" fill="green" style="transform:translate(50px) translate()"/>`, []at{{5, 5, 'g'}}},
		{"transform of a gradient", `<linearGradient id="g" style="transform:translate(-0.5px)"><stop offset="0.5" stop-color="green"/><stop offset="0.5" stop-color="red"/></linearGradient><rect width="50" height="50" x="-50" fill="url(#g)" transform="translate(50)"/>`, []at{{40, 10, 'r'}}},
		{"a flat gradient", `<linearGradient id="g" gradientTransform="scale(0)"><stop stop-color="red"/><stop offset="1" stop-color="red"/></linearGradient><rect width="50" height="50" fill="url(#g) green"/>`, []at{{10, 10, 'g'}}},
		{"a flat pattern", `<pattern id="p" width="10" height="10" patternTransform="scale(0)"><rect width="10" height="10" fill="red"/></pattern><rect width="50" height="50" fill="url(#p) green"/>`, []at{{10, 10, 'g'}}},

		// use.
		{"rules inside of use", `<style>.outside rect{fill:red}use rect{fill:red}rect:root{fill:red}rect:first-child{stroke:none}</style><defs><g class="outside"><rect id="a" width="20" height="20"/></g></defs><g><use href="#a" fill="green"/></g>`, []at{{10, 10, 'g'}}},
		{"rules in the tree of use", `<style>.in rect + rect{fill:green}</style><defs><g id="a" class="in"><rect width="5" height="5" fill="red"/><rect x="10" width="20" height="20"/></g></defs><use href="#a"/>`, []at{{20, 10, 'g'}}},
		{"an escaped id", `<use href="#a%20b"/><defs><rect id="a b" width="20" height="20" fill="green"/></defs>`, []at{{10, 10, 'g'}}},
		{"a hidden symbol", `<symbol id="a" display="none"><rect width="20" height="20" fill="red"/></symbol><use href="#a"/>`, []at{{10, 10, '-'}}},
		{"switch without foreignObject", `<switch><foreignObject width="50" height="50"/><rect width="20" height="20" fill="green"/></switch>`, []at{{10, 10, 'g'}}},

		// Strokes and markers.
		{"non-scaling-stroke", `<path transform="scale(10)" d="M2 0V10" stroke="green" stroke-width="4" vector-effect="non-scaling-stroke"/>`, []at{{19, 50, 'g'}, {21, 50, 'g'}, {17, 50, '-'}, {23, 50, '-'}}},
		{"non-scaling-stroke, dashed", `<path transform="scale(10)" d="M2 0V10" stroke="green" stroke-width="4" stroke-dasharray="30 20" vector-effect="non-scaling-stroke"/>`, []at{{20, 28, 'g'}, {20, 32, '-'}, {20, 52, 'g'}}},
		{"non-scaling-stroke, dashed by pathLength", `<path transform="scale(10)" d="M2 0V10" stroke="green" stroke-width="4" stroke-dasharray="1 1" pathLength="4" vector-effect="non-scaling-stroke"/>`, []at{{20, 23, 'g'}, {20, 27, '-'}, {20, 52, 'g'}}},
		{"non-scaling-stroke, its fill", `<rect transform="scale(10)" x="1" y="1" width="5" height="5" fill="green" stroke="blue" stroke-width="4" vector-effect="non-scaling-stroke"/>`, []at{{30, 30, 'g'}, {13, 30, 'g'}, {9, 30, 'b'}, {11, 30, 'b'}, {7, 30, '-'}}},
		{"markers of a non-scaling-stroke", `<marker id="m" markerWidth="2" markerHeight="2" refX="1" refY="1"><rect width="2" height="2" fill="green"/></marker><path transform="scale(10)" d="M5 5V10" stroke="none" stroke-width="10" marker-start="url(#m)" vector-effect="non-scaling-stroke"/>`,
			[]at{{50, 50, 'g'}, {59, 41, 'g'}, {62, 50, '-'}, {50, 38, '-'}}},
		{"a marker where the path turns back", `<marker id="m" orient="auto" markerWidth="20" markerHeight="20" refX="0" refY="10" markerUnits="userSpaceOnUse"><rect width="20" height="20" fill="green"/></marker><path d="M50 40V60Z" marker-start="url(#m)"/>`, []at{{40, 40, 'g'}, {60, 40, '-'}}},

		// Context paints.
		{"currentcolor of the context", `<g color="red"><use href="#a" fill="currentcolor"/></g><defs><g id="a" color="green"><rect width="20" height="20" fill="context-fill"/></g></defs>`, []at{{10, 10, 'g'}}},
		{"a context in a context", `<marker id="m" markerUnits="userSpaceOnUse" markerWidth="20" markerHeight="20"><use href="#a" fill="context-stroke"/></marker><path d="M10 10H90" stroke="green" marker-start="url(#m)"/><defs><rect id="a" width="20" height="20" fill="context-fill"/></defs>`, []at{{15, 20, 'g'}}},
		{"a gradient of the context", `<linearGradient id="g"><stop offset="0.5" stop-color="green"/><stop offset="0.5" stop-color="blue"/></linearGradient><use href="#a" fill="url(#g)"/><defs><g id="a"><rect width="20" height="20" fill="context-fill"/><rect width="20" height="20" transform="translate(60)" fill="context-fill"/><rect width="20" height="20" transform="translate(60 40) scale(-1 1)" fill="context-fill"/></g></defs>`,
			[]at{{10, 10, 'g'}, {70, 10, 'b'}, {42, 50, 'b'}, {38, 50, '-'}}},

		// Masks and blending.
		{"mask-mode", `<mask id="m"><rect width="50" height="50" fill="black"/></mask><rect width="50" height="50" fill="green" mask="url(#m)" style="mask-mode:alpha"/>`, []at{{10, 10, 'g'}}},
		{"plus-lighter", `<rect width="50" height="50" fill="#008000"/><rect width="50" height="50" fill="#f00" style="mix-blend-mode:plus-lighter"/><rect width="50" height="50" fill="#0000ff" style="mix-blend-mode:difference"/><rect width="50" height="50" fill="#ff80ff" style="mix-blend-mode:difference"/>`, []at{{10, 10, 'k'}}},

		// Images.
		{"an image without a size", `<image width="60" height="40" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg'%3E%3Crect width='100%25' height='50%25' fill='green'/%3E%3Crect x='50' width='5' height='20' fill='blue'/%3E%3C/svg%3E"/>`, []at{{1, 1, 'g'}, {59, 19, 'g'}, {30, 21, '-'}, {52, 10, 'b'}}},
		{"a view of an image", `<image width="40" height="40" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 10 10'%3E%3Cview id='v' viewBox='10 10 10 10'/%3E%3Crect width='10' height='10' fill='red'/%3E%3Crect x='10' y='10' width='10' height='10' fill='green'/%3E%3C/svg%3E#v"/>`, []at{{20, 20, 'g'}}},
		{"an svgView of an image", `<image width="40" height="40" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 10 10'%3E%3Crect width='10' height='10' fill='red'/%3E%3Crect x='10' y='10' width='10' height='10' fill='green'/%3E%3C/svg%3E#svgView(viewBox(10,10,10,10))"/>`, []at{{20, 20, 'g'}}},

		// Style sheets.
		{"media of a style element", `<style media="screen">rect{fill:green}</style><style media="print">rect{fill:red}</style><rect width="20" height="20"/>`, []at{{10, 10, 'g'}}},
		{"media queries know the size", `<style>rect{fill:red}@media (width: 100px){rect{fill:green}}</style><rect width="20" height="20"/>`, []at{{10, 10, 'g'}}},
	} {
		checkPixels(t, c.name, doc+c.src+"</svg>", nil, c.pixels)
	}
}

func TestRootSize(t *testing.T) {
	for _, c := range []struct {
		attrs string
		w, h  float64
	}{
		{`width="50" height="30"`, 50, 30},
		{`style="width:50px;height:20px" width="10"`, 50, 20},
		{`width="50" viewBox="0 0 10 20"`, 50, 100},
		{`height="50" viewBox="0 0 10 20"`, 25, 50},
		{`viewBox="0 0 10 20"`, 10, 20},
		{`width="100%" height="100%" viewBox="0 0 10 20"`, 10, 20},
		{`width="-5" height="-5"`, 300, 150},
		{`width="50"`, 50, 150},
		{`width="50%"`, 150, 150},
	} {
		d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" `+c.attrs+`><rect width="5" height="5"/></svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if d.Width != c.w || d.Height != c.h {
			t.Errorf("%s: %g by %g, want %g by %g", c.attrs, d.Width, d.Height, c.w, c.h)
		}
		if len(d.Root.Children) == 0 {
			t.Errorf("%s: nothing drawn", c.attrs)
		}
	}
}

// TestLinkedStyleSheets checks the three ways to a style sheet elsewhere,
// and that a document that is only an image has none of them.
func TestLinkedStyleSheets(t *testing.T) {
	files := map[string]string{
		"http://a.test/dir/a.css":      `@import "more/b.css"; .a { fill: green }`,
		"http://a.test/dir/more/b.css": `.b { fill: green }`,
		"http://a.test/dir/print.css":  `rect { fill: red !important }`,
		"http://a.test/dir/c.svg":      `<?xml-stylesheet href="a.css"?><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect class="a" width="10" height="10" fill="blue"/></svg>`,
	}
	asked := map[string]int{}
	opts := &Options{BaseURL: "http://a.test/dir/x.svg", Load: func(u string) ([]byte, error) {
		asked[u]++
		if f, ok := files[u]; ok {
			return []byte(f), nil
		}
		return nil, errors.New("no " + u)
	}}
	const rects = `<rect class="a" width="10" height="10"/><rect class="b" x="20" width="10" height="10"/>`
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="50" height="50">`
	both := []at{{5, 5, 'g'}, {25, 5, 'g'}}
	checkPixels(t, "xml-stylesheet", `<?xml version="1.0"?><?xml-stylesheet type="text/css" href="a.css"?><?xml-stylesheet href="print.css" media="print"?><?xml-stylesheet href='print.css' alternate='yes'?>`+svg+rects+`</svg>`, opts, both)
	if n := asked["http://a.test/dir/a.css"]; n != 1 {
		t.Errorf("the style sheet was loaded %d times", n)
	}
	checkPixels(t, "@import", svg+`<style>@import url(a.css);</style>`+rects+`</svg>`, opts, both)
	checkPixels(t, "link", svg+`<link xmlns="http://www.w3.org/1999/xhtml" rel="stylesheet" href="a.css"/>`+rects+`</svg>`, opts, both)
	checkPixels(t, "a data: URL", svg+`<style>@import "data:text/css,rect{fill:green}";</style>`+rects+`</svg>`, nil, both)
	checkPixels(t, "without Load", svg+`<style>@import url(a.css);</style>`+rects+`</svg>`, &Options{BaseURL: opts.BaseURL}, []at{{5, 5, 'k'}})
	checkPixels(t, "in an image", svg+`<image width="10" height="10" href="c.svg"/></svg>`, opts, []at{{5, 5, 'b'}})
}

// TestContextLeavesNothing checks that no stand-in for a context's paint is
// left in a tree, wherever it is used.
func TestContextLeavesNothing(t *testing.T) {
	d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">
<mask id="k"><rect width="100" height="100" fill="context-fill"/></mask>
<pattern id="p" width="1" height="1"><rect width="100" height="100" fill="context-stroke"/></pattern>
<clipPath id="c"><rect width="100" height="100" fill="context-fill"/></clipPath>
<marker id="m"><rect width="3" height="3" fill="context-fill" stroke="context-stroke" mask="url(#k)" clip-path="url(#c)"/><path d="M0 0h1v1" marker-start="url(#n)" fill="context-stroke"/></marker>
<marker id="n"><rect width="3" height="3" fill="context-fill"/></marker>
<g id="a"><rect width="9" height="9" fill="url(#p)" stroke="context-fill"/><path d="M0 0h9v9" fill="context-fill" marker-mid="url(#m)"/></g>
<use href="#a" fill="url(#p)" stroke="blue"/><use href="#a"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var group func(g *Group)
	paint := func(p Paint) {
		switch p := p.(type) {
		case *contextPaint:
			t.Error("a stand-in is left")
		case *Pattern:
			group(p.Root)
		}
	}
	group = func(g *Group) {
		if g.Mask != nil {
			group(g.Mask.Root)
		}
		if g.ClipPath != nil {
			group(g.ClipPath.Root)
		}
		for _, n := range g.Children {
			switch n := n.(type) {
			case *Group:
				group(n)
			case *Path:
				if n.Fill != nil {
					paint(n.Fill.Paint)
				}
				if n.Stroke != nil {
					paint(n.Stroke.Paint)
				}
				if n.Markers != nil {
					group(n.Markers)
				}
			}
		}
	}
	group(d.Root)
}

// TestStrokeBounds checks the box of a stroke against the pixels it draws.
func TestStrokeBounds(t *testing.T) {
	for _, d := range []string{"M30 30H70V60", "M30 30L70 40L30 50", "M40 40h20v20h-20z", "M30 50C30 20 70 20 70 50S90 80 60 80", "M30 30Q80 30 50 70Z", "M50 50L70 50.1"} {
		for _, st := range []gfx.StrokeStyle{{Width: 8, MiterLimit: 4}, {Width: 8, MiterLimit: 20}, {Width: 8, Cap: gfx.SquareCap, Join: gfx.BevelJoin}, {Width: 8, Cap: gfx.RoundCap, Join: gfx.RoundJoin}} {
			p, _ := ParsePathData(d)
			s := gfx.NewSurface(1200, 1200)
			s.SetTransform(gfx.Scale(10, 10))
			s.Stroke(p, st, gfx.RGB(0, 0, 0))
			r := image.Rectangle{}
			for y := range s.H {
				for x := range s.W {
					if s.Pix[y*s.Stride+x*4+3] > 0 {
						r = r.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			b := strokeBounds(p, st)
			for _, v := range [][2]float64{{b.X, float64(r.Min.X) / 10}, {b.Y, float64(r.Min.Y) / 10}, {b.X + b.W, float64(r.Max.X) / 10}, {b.Y + b.H, float64(r.Max.Y) / 10}} {
				if math.Abs(v[0]-v[1]) > 0.15 {
					t.Errorf("%s %+v: %v, drawn %v", d, st, b, r)
					break
				}
			}
		}
	}
}

func notoFonts() *FontSet {
	return NewFontSet(sysfont.Scan(filepath.Join("testdata", "resvg", "fonts")), &FontSetOptions{Generic: map[string][]string{"serif": {"Noto Sans"}}})
}

// TestTextLikeBrowsers has the text of TestLikeBrowsers.
func TestTextLikeBrowsers(t *testing.T) {
	fonts := notoFonts()
	// box returns the box of the pixels drawn.
	box := func(src string) image.Rectangle {
		t.Helper()
		d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="100" font-family="Noto Sans" font-size="20">`+src+`</svg>`, &Options{Fonts: fonts})
		if err != nil {
			t.Fatal(err)
		}
		s := d.Rasterize(300, 100)
		r := image.Rectangle{}
		for y := range s.H {
			for x := range s.W {
				if s.Pix[y*s.Stride+x*4+3] > 0 {
					r = r.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if r.Empty() {
			t.Fatalf("%s: nothing drawn", src)
		}
		return r
	}
	alpha := func(src string) uint8 {
		t.Helper()
		d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" font-family="Noto Sans" font-size="100">`+src+`</svg>`, &Options{Fonts: fonts})
		if err != nil {
			t.Fatal(err)
		}
		s := d.Rasterize(100, 100)
		most := uint8(0)
		for i := 3; i < len(s.Pix); i += 4 {
			most = max(most, s.Pix[i])
		}
		return most
	}

	// Right-to-left text starts on the right.
	if r := box(`<text x="150" y="50" direction="rtl">HHH</text>`); r.Max.X > 151 {
		t.Errorf("rtl start: %v", r)
	}
	if r := box(`<text x="150" y="50" direction="rtl" text-anchor="end">HHH</text>`); r.Min.X < 149 {
		t.Errorf("rtl end: %v", r)
	}
	// The other side of a path is below it, from its end.
	if r := box(`<text><textPath path="M50 50H250">HHH</textPath></text>`); r.Max.Y > 51 || r.Max.X > 150 {
		t.Errorf("left side: %v", r)
	}
	if r := box(`<text><textPath path="M50 50H250" side="right">HHH</textPath></text>`); r.Min.Y < 49 || r.Min.X < 150 {
		t.Errorf("right side: %v", r)
	}
	// opacity of what is inside a text.
	if a := alpha(`<text y="90"><tspan opacity="0.5">H<tspan opacity="0.5">H</tspan></tspan></text>`); a < 126 || a > 129 {
		t.Errorf("opacity: %d", a)
	}
	if a := alpha(`<text y="90" opacity="0.5"><tspan opacity="0.5">H</tspan></text>`); a < 62 || a > 66 {
		t.Errorf("opacity twice: %d", a)
	}
	// font-size-adjust, from style sheets.
	h, half := box(`<text x="10" y="50">HHH</text>`).Dy(), box(`<text x="10" y="50" style="font-size-adjust:0.268">HHH</text>`).Dy()
	if half < h/2-1 || half > h/2+1 {
		t.Errorf("font-size-adjust: %d and %d", h, half)
	}

	// textLength: elements with one of their own inside, over chunks, at a
	// middle anchor.
	for _, c := range []struct {
		src         string
		left, right int
	}{
		{`<text x="10" y="50" textLength="200">HH<tspan>HH</tspan>H</text>`, 10, 210},
		{`<text x="10" y="50" textLength="200" lengthAdjust="spacingAndGlyphs">HH<tspan>HH</tspan>H</text>`, 10, 210},
		{`<text x="10" y="50" textLength="200">HH<tspan textLength="100">HH</tspan>H</text>`, 10, 210},
		{`<text x="10" y="50">HH<tspan textLength="100" lengthAdjust="spacingAndGlyphs">HH</tspan></text>`, 10, 140},
		{`<text x="150" y="50" text-anchor="middle" textLength="200" lengthAdjust="spacingAndGlyphs">H<tspan dx="10">H</tspan></text>`, 50, 250},
		{`<text x="250" y="50" text-anchor="end" textLength="200">H<tspan dx="10">H</tspan></text>`, 50, 250},
		{`<text x="10" y="50" textLength="59.28">H<tspan x="200">H</tspan></text>`, 10, 215},
	} {
		if r := box(c.src); r.Min.X < c.left || r.Min.X > c.left+10 || r.Max.X > c.right+1 || r.Max.X < c.right-10 {
			t.Errorf("%s: %v, want %d to %d", c.src, r, c.left, c.right)
		}
	}
	// baseline-shift on the text itself.
	if a, b := box(`<text x="10" y="50">H</text>`), box(`<text x="10" y="50" baseline-shift="10">H</text>`); a.Min.Y-b.Min.Y != 10 {
		t.Errorf("baseline-shift: %v and %v", a, b)
	}
	// ch and ex are the font's.
	wide, plain := box(`<text x="10" y="50" letter-spacing="1ch">HH</text>`).Dx(), box(`<text x="10" y="50">HH</text>`).Dx()
	if zero := box(`<text x="10" y="50">00</text>`).Dx() - box(`<text x="10" y="50">0</text>`).Dx(); wide < plain+zero-1 || wide > plain+zero+1 {
		t.Errorf("1ch: %d and %d, a zero is %d", wide, plain, zero)
	}

	// The characters in the order they are in on the line.
	order := func(src string) string {
		t.Helper()
		root, err := ParseElement(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" font-family="Noto Sans">` + src + `</svg>`))
		if err != nil {
			t.Fatal(err)
		}
		n := 1 << 20
		c := &conv{opts: &Options{Fonts: fonts}, st: newStyler(root, &Options{}, &imageBudget{}), textChars: &n, budget: &n, img: &imageBudget{}}
		e := kid(root, 0)
		d := c.collectText(e, c.st.style(e, c.st.style(root, nil)))
		c.positions(d)
		c.rotations(d)
		c.inherit(d)
		styles := make([]*spanStyle, len(d.els))
		for i := range d.els {
			styles[i] = c.spanStyle(d, i)
		}
		out := ""
		for _, ch := range c.chunks(d, styles) {
			for _, k := range c.shapeChunk(d, ch) {
				out += string(k.r)
			}
		}
		return out
	}
	for src, want := range map[string]string{
		`<text>  a  b  </text>`:                                                                             "a b",
		`<text xml:space="preserve">  a  b </text>`:                                                         "  a  b ",
		`<text style="white-space:pre"> a  b</text>`:                                                        " a  b",
		`<text style="white-space:pre" xml:space="default"> a  b</text>`:                                    " a  b",
		`<text style="white-space:pre-line"> a  b</text>`:                                                   "a b",
		`<text xml:space="preserve" style="white-space:normal"> a  b</text>`:                                "a b",
		`<text style="white-space:pre">a  b<tspan xml:space="default">c  d</tspan></text>`:                  "a  bc d",
		`<text style="text-transform:uppercase">straße <tspan style="text-transform:none">a</tspan></text>`: "STRASSE a",
		`<text style="text-transform:lowercase">ABC</text>`:                                                 "abc",
		`<text style="text-transform:capitalize">it's a<tspan>b two</tspan>-three</text>`:                   "It's Ab Two-Three",
		`<text>abc</text>`: "abc",
		`<text direction="rtl" unicode-bidi="bidi-override">abc</text>`:                                 "cba",
		`<text>a<tspan direction="rtl" unicode-bidi="bidi-override">bcd</tspan>e</text>`:                "adcbe",
		`<text>a<tspan direction="rtl" unicode-bidi="bidi-override">b<tspan>c</tspan>d</tspan>e</text>`: "adcbe",
		`<text>a<tspan direction="rtl" unicode-bidi="isolate-override">bc</tspan>.</text>`:              "acb.",
		`<text>a<tspan direction="rtl" unicode-bidi="embed">b1 c</tspan>d</text>`:                       "ab1 cd",
		`<text>a<tspan direction="rtl" unicode-bidi="embed">b.</tspan>d</text>`:                         "a.bd",
		`<text>a<tspan direction="rtl">b.</tspan>d</text>`:                                              "ab.d",
		`<text direction="rtl">b<tspan direction="ltr" unicode-bidi="isolate">c.</tspan></text>`:        "c.b",
		`<text direction="rtl">b<tspan unicode-bidi="plaintext">c.</tspan></text>`:                      "c.b",
	} {
		if got := order(src); got != want {
			t.Errorf("%s: %q, want %q", src, got, want)
		}
	}
}

// TestSameMetrics checks that a family that isn't installed has the one with
// its metrics take its place, before the next in the list.
func TestSameMetrics(t *testing.T) {
	list := []sysfont.Font{
		{Path: "dejavu", Info: sfnt.Info{Family: "DejaVu Sans", Style: sfnt.Style{Weight: 400}}},
		{Path: "sans", Info: sfnt.Info{Family: "Liberation Sans", Style: sfnt.Style{Weight: 400}}},
		{Path: "serif", Info: sfnt.Info{Family: "Liberation Serif", Style: sfnt.Style{Weight: 400}}},
	}
	s := NewFontSet(list, &FontSetOptions{Generic: map[string][]string{"sans-serif": {"DejaVu Sans"}}})
	for family, want := range map[string]string{"Arial": "sans", "HELVETICA": "sans", "Times New Roman": "serif", "sans-serif": "dejavu"} {
		if k, ok := s.match(FontRequest{Families: []string{family, "sans-serif"}}, 0); !ok || k.path != want {
			t.Errorf("%s: %v, want %s", family, k.path, want)
		}
	}
	list = append(list, sysfont.Font{Path: "arial", Info: sfnt.Info{Family: "Arial", Style: sfnt.Style{Weight: 400}}})
	if k, _ := NewFontSet(list, nil).match(FontRequest{Families: []string{"Arial"}}, 0); k.path != "arial" {
		t.Errorf("Arial itself: %v", k.path)
	}
}

// TestImageViewsCost checks that many sizes of one image take from the
// limits, since each makes a tree of its own.
func TestImageViewsCost(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg">`)
	inner := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg">`+strings.Repeat(`<rect width="1" height="1"/>`, 1000)+`</svg>`))
	b.WriteString(`<defs><image id="i" href="` + inner + `"/></defs>`)
	for i := range 50 {
		b.WriteString(`<image width="` + strings.Repeat("1", 1+i%3) + `" height="` + string(rune('1'+i%9)) + `" href="` + inner + `"/>`)
	}
	b.WriteString(`</svg>`)
	d, err := ParseString(b.String(), &Options{MaxNodes: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if n := treeCost(d.Root); n > 6000 {
		t.Errorf("the tree has %d nodes", n)
	}
}

// TestRasterSharedByViews checks that a fragment doesn't have a picture
// decoded again.
func TestRasterSharedByViews(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 5000, 5000))); err != nil {
		t.Fatal(err)
	}
	u := "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
	src := `<svg xmlns="http://www.w3.org/2000/svg">`
	for _, f := range []string{"", "#a", "#b", "#c"} {
		src += `<image width="10" height="10" href="` + u + f + `"/>`
	}
	d, err := ParseString(src+`</svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(d.Root.Children[0].(*Group).Children); n != 4 {
		t.Errorf("%d of 4 images", n)
	}
}
