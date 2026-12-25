package svg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	imgcolor "image/color"
	"image/png"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/html"
)

const cvHead = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="20" height="20">`

// cvPixel renders body inside a 20x20 svg and returns pixel (x, y).
func cvPixel(t *testing.T, opts *Options, body string, x, y int) gfx.Color {
	t.Helper()
	doc, err := ParseString(cvHead+body+`</svg>`, opts)
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, a := doc.Rasterize(20, 20).At(x, y).RGBA()
	return gfx.RGBA(uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(a>>8))
}

var (
	cvGreen = gfx.RGB(0, 128, 0)
	cvClear = gfx.RGBA(0, 0, 0, 0)
)

func cvWant(t *testing.T, name string, got, want gfx.Color) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", name, got, want)
	}
}

func TestSymbolUseAndSwitch(t *testing.T) {
	sym := `<symbol id="s" viewBox="0 0 2 2"><rect width="2" height="2" fill="green"/></symbol>`
	cvWant(t, "symbol scaled into use", cvPixel(t, nil, sym+`<use xlink:href="#s" width="10" height="10"/>`, 5, 5), cvGreen)
	cvWant(t, "outside the use box", cvPixel(t, nil, sym+`<use xlink:href="#s" width="10" height="10"/>`, 15, 15), cvClear)
	cvWant(t, "symbol alone is not drawn", cvPixel(t, nil, sym, 5, 5), cvClear)

	sw := `<switch><rect systemLanguage="fr" width="20" height="20" fill="red"/>` +
		`<rect requiredExtensions="x" width="20" height="20" fill="blue"/>` +
		`<rect width="20" height="20" fill="green"/></switch>`
	cvWant(t, "switch, English", cvPixel(t, nil, sw, 10, 10), cvGreen)
	cvWant(t, "switch, French", cvPixel(t, &Options{Languages: []string{"fr-FR"}}, sw, 10, 10), gfx.RGB(255, 0, 0))
	cvWant(t, "switch, no child fits", cvPixel(t, nil, `<switch><rect systemLanguage="de" width="20" height="20"/></switch>`, 10, 10), cvClear)
	cvWant(t, "empty conditions fail", cvPixel(t, nil, `<rect requiredFeatures="" width="20" height="20"/>`, 10, 10), cvClear)
}

func TestMarkers(t *testing.T) {
	m := `<marker id="m" markerWidth="4" markerHeight="4" refX="2" refY="2" markerUnits="userSpaceOnUse"><rect width="4" height="4" fill="green"/></marker>`
	line := func(attr string) string {
		return m + `<polyline points="3,10 10,10 17,10" fill="none" ` + attr + `/>`
	}
	for _, c := range []struct {
		attr            string
		start, mid, end gfx.Color
	}{
		{`marker-start="url(#m)"`, cvGreen, cvClear, cvClear},
		{`marker-mid="url(#m)"`, cvClear, cvGreen, cvClear},
		{`marker-end="url(#m)"`, cvClear, cvClear, cvGreen},
		{`marker="url(#m)"`, cvClear, cvClear, cvClear}, // the shorthand is a presentation property only
	} {
		body := line(c.attr)
		cvWant(t, c.attr+" start", cvPixel(t, nil, body, 3, 10), c.start)
		cvWant(t, c.attr+" mid", cvPixel(t, nil, body, 10, 10), c.mid)
		cvWant(t, c.attr+" end", cvPixel(t, nil, body, 17, 10), c.end)
	}
	// A path's own vertices, with an auto-oriented marker.
	auto := `<marker id="a" markerWidth="4" markerHeight="4" refX="2" refY="2" orient="auto" markerUnits="userSpaceOnUse"><rect width="4" height="4" fill="green"/></marker>` +
		`<path d="M4 4 L16 4 L16 16" fill="none" marker-mid="url(#a)" marker-end="url(#a)"/>`
	cvWant(t, "path mid vertex", cvPixel(t, nil, auto, 16, 4), cvGreen)
	cvWant(t, "path end vertex", cvPixel(t, nil, auto, 16, 16), cvGreen)
	cvWant(t, "away from vertices", cvPixel(t, nil, auto, 10, 10), cvClear)
	// A missing marker draws nothing and does not fail.
	cvWant(t, "missing marker", cvPixel(t, nil, `<path d="M4 4L16 4" fill="none" marker-start="url(#nope)"/>`, 4, 4), cvClear)
}

func cvPNG(t *testing.T, c imgcolor.Color) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			im.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImages(t *testing.T) {
	g := imgcolor.NRGBA{0, 128, 0, 255}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(cvPNG(t, g))
	img := func(href, extra string) string {
		return fmt.Sprintf(`<image xlink:href="%s" width="10" height="10" %s/>`, href, extra)
	}
	cvWant(t, "data URL", cvPixel(t, nil, img(dataURL, ""), 5, 5), cvGreen)
	cvWant(t, "outside the image", cvPixel(t, nil, img(dataURL, ""), 15, 15), cvClear)
	cvWant(t, "pixelated", cvPixel(t, nil, img(dataURL, `image-rendering="pixelated"`), 5, 5), cvGreen)
	cvWant(t, "slice", cvPixel(t, nil, img(dataURL, `preserveAspectRatio="xMidYMid slice"`), 5, 5), cvGreen)
	cvWant(t, "hidden", cvPixel(t, nil, img(dataURL, `visibility="hidden"`), 5, 5), cvClear)
	cvWant(t, "natural size without width and height", cvPixel(t, nil, fmt.Sprintf(`<image xlink:href="%s"/>`, dataURL), 1, 1), cvGreen)
	cvWant(t, "garbage data URL", cvPixel(t, nil, img("data:image/png;base64,AAAA", ""), 5, 5), cvClear)
	cvWant(t, "no loader, plain URL", cvPixel(t, nil, img("pic.png", ""), 5, 5), cvClear)

	// Load receives the URL resolved against BaseURL.
	var asked []string
	opts := &Options{BaseURL: "https://example.test/dir/doc.svg", Load: func(u string) ([]byte, error) {
		asked = append(asked, u)
		switch {
		case strings.HasSuffix(u, "pic.png"):
			return cvPNG(t, g), nil
		case strings.HasSuffix(u, "inner.svg"):
			return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><rect width="4" height="4" fill="green"/></svg>`), nil
		}
		return nil, fmt.Errorf("no such file %s", u)
	}}
	cvWant(t, "loaded PNG", cvPixel(t, opts, img("pic.png", ""), 5, 5), cvGreen)
	cvWant(t, "nested SVG image", cvPixel(t, opts, img("inner.svg", ""), 5, 5), cvGreen)
	cvWant(t, "loader error", cvPixel(t, opts, img("missing.png", ""), 5, 5), cvClear)
	if len(asked) < 3 || asked[0] != "https://example.test/dir/pic.png" {
		t.Errorf("Load was asked for %q", asked)
	}
}

func TestPaintServers(t *testing.T) {
	lin := `<linearGradient id="g"><stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>` +
		`<rect width="20" height="20" fill="url(#g)"/>`
	left, right := cvPixel(t, nil, lin, 1, 10), cvPixel(t, nil, lin, 18, 10)
	if !(left.R > 200 && left.B < 60 && right.B > 200 && right.R < 60) {
		t.Errorf("linear gradient ends: %v %v", left, right)
	}
	// Stops inherited through href, with gradientTransform and spreadMethod.
	inh := `<linearGradient id="base"><stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>` +
		`<linearGradient id="g" xlink:href="#base" x2="0.5" spreadMethod="reflect"/>` +
		`<rect width="20" height="20" fill="url(#g)"/>`
	if p := cvPixel(t, nil, inh, 1, 10); p.R < 150 {
		t.Errorf("inherited stops: %v", p)
	}
	rad := `<radialGradient id="r" cx="0.5" cy="0.5" r="0.5"><stop offset="0" stop-color="green"/><stop offset="1" stop-color="red"/></radialGradient>` +
		`<rect width="20" height="20" fill="url(#r)"/>`
	if c, e := cvPixel(t, nil, rad, 10, 10), cvPixel(t, nil, rad, 1, 10); c.G < 100 || e.R < 150 {
		t.Errorf("radial gradient: centre %v edge %v", c, e)
	}
	// A pattern tiles its content.
	pat := `<pattern id="p" width="10" height="10" patternUnits="userSpaceOnUse"><rect width="5" height="5" fill="green"/></pattern>` +
		`<rect width="20" height="20" fill="url(#p)"/>`
	cvWant(t, "pattern tile", cvPixel(t, nil, pat, 2, 2), cvGreen)
	cvWant(t, "pattern repeat", cvPixel(t, nil, pat, 12, 12), cvGreen)
	cvWant(t, "pattern gap", cvPixel(t, nil, pat, 7, 2), cvClear)
}

func TestStrokeAndPathLength(t *testing.T) {
	// pathLength 2 makes one dash unit 10 px long: the first half is
	// drawn and the second half is the gap.
	dash := `<path d="M0 10H20" stroke="green" stroke-width="10" stroke-dasharray="1 1" pathLength="2"/>`
	cvWant(t, "dash", cvPixel(t, nil, dash, 5, 10), cvGreen)
	cvWant(t, "gap", cvPixel(t, nil, dash, 15, 10), cvClear)
	cvWant(t, "transform-origin", cvPixel(t, nil, `<rect width="10" height="10" fill="green" style="transform:translate(10px,10px)"/>`, 15, 15), cvGreen)
	cvWant(t, "rotate about the centre", cvPixel(t, nil, `<rect x="5" y="5" width="10" height="10" fill="green" style="transform-origin:10px 10px;transform:rotate(90deg)"/>`, 10, 10), cvGreen)
	cvWant(t, "stroke only", cvPixel(t, nil, `<rect x="5" y="5" width="10" height="10" fill="none" stroke="green" stroke-width="4"/>`, 5, 10), cvGreen)
	cvWant(t, "stroke leaves the inside", cvPixel(t, nil, `<rect x="5" y="5" width="10" height="10" fill="none" stroke="green" stroke-width="2"/>`, 10, 10), cvClear)
}

func TestFiltersMasksOpacity(t *testing.T) {
	off := `<filter id="f" x="0" y="0" width="3" height="1"><feOffset dx="10" dy="0"/></filter>` +
		`<rect width="5" height="20" fill="green" filter="url(#f)"/>`
	cvWant(t, "filter moves the element away", cvPixel(t, nil, off, 2, 10), cvClear)
	cvWant(t, "filter moves the element here", cvPixel(t, nil, off, 12, 10), cvGreen)
	mask := `<mask id="m"><rect width="10" height="20" fill="white"/></mask>` +
		`<rect width="20" height="20" fill="green" mask="url(#m)"/>`
	cvWant(t, "mask keeps", cvPixel(t, nil, mask, 5, 10), cvGreen)
	cvWant(t, "mask removes", cvPixel(t, nil, mask, 15, 10), cvClear)
	half := cvPixel(t, nil, `<rect width="20" height="20" fill="green" opacity="0.5"/>`, 10, 10)
	if half.A < 120 || half.A > 135 {
		t.Errorf("opacity 0.5 gave alpha %d", half.A)
	}
	if got := cvPixel(t, nil, `<g opacity="0"><rect width="20" height="20"/></g>`, 10, 10); got != cvClear {
		t.Errorf("opacity 0 drew %v", got)
	}
}

func TestRenderTargets(t *testing.T) {
	doc, err := ParseString(cvHead+`<rect width="20" height="20" fill="green"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := gfx.NewSurface(20, 20)
	doc.Render(s)
	r, g, b, a := s.At(10, 10).RGBA()
	if got := gfx.RGBA(uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(a>>8)); got != cvGreen {
		t.Errorf("Render: %v", got)
	}
	s2 := gfx.NewSurface(20, 20)
	RenderNode(s2, doc.Root)
	r, g, b, a = s2.At(10, 10).RGBA()
	if got := gfx.RGBA(uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(a>>8)); got != cvGreen {
		t.Errorf("RenderNode: %v", got)
	}
	if doc.Width != 20 || doc.Height != 20 {
		t.Errorf("size %vx%v", doc.Width, doc.Height)
	}
}

func TestDOM(t *testing.T) {
	root, err := ParseElement(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" id="top"><g id="a"><title>hi <b>there</b></title></g><g id="b"/><g id="c"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if root.ID() != "top" || root.Name != "svg" || root.Namespace() != NS || root.LocalName() != "svg" {
		t.Errorf("root: %q %q %q", root.ID(), root.Name, root.Namespace())
	}
	if v, ok := root.Attrib("", "id"); !ok || v != "top" {
		t.Errorf("Attrib: %q %v", v, ok)
	}
	if _, ok := root.Attrib("", "nope"); ok {
		t.Error("missing attribute found")
	}
	a, b, c := root.children[0], root.children[1], root.children[2]
	if a.ParentElement() != root || root.ParentElement() != nil {
		t.Error("ParentElement")
	}
	if root.FirstChild() == nil || root.FirstChild().(*Element) != a {
		t.Error("FirstChild")
	}
	if b.PrevSibling().(*Element) != a || b.NextSibling().(*Element) != c {
		t.Error("siblings")
	}
	if a.PrevSibling() != nil || c.NextSibling() != nil {
		t.Error("no sibling should be nil")
	}
	if !b.IsEmpty() || a.IsEmpty() || root.IsEmpty() {
		t.Errorf("IsEmpty: b %v a %v root %v", b.IsEmpty(), a.IsEmpty(), root.IsEmpty())
	}
	if got := a.TextContent(); !strings.Contains(got, "hi") || !strings.Contains(got, "there") {
		t.Errorf("TextContent %q", got)
	}
	n := 0
	root.EachAttr(func(space, name, value string) bool { n++; return true })
	if n == 0 {
		t.Error("EachAttr visited nothing")
	}
	for _, bad := range []string{"", "not xml", "<svg"} {
		if _, err := ParseElement(strings.NewReader(bad)); err == nil {
			t.Errorf("ParseElement(%q) succeeded", bad)
		}
	}
}

func TestFromHTML(t *testing.T) {
	page, err := html.Parse(strings.NewReader(`<!doctype html><body><svg width="20" height="20" xmlns="http://www.w3.org/2000/svg"><rect width="20" height="20" fill="green"></rect></svg><p>x</p></body>`))
	if err != nil {
		t.Fatal(err)
	}
	var find func(n *html.Node) *html.Node
	find = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && n.Data == "svg" {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if f := find(c); f != nil {
				return f
			}
		}
		return nil
	}
	n := find(page)
	if n == nil {
		t.Fatal("no svg in the page")
	}
	doc, err := FromHTML(n, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, a := doc.Rasterize(20, 20).At(10, 10).RGBA()
	if got := gfx.RGBA(uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(a>>8)); got != cvGreen {
		t.Errorf("inline svg: %v", got)
	}
	if _, err := FromHTML(nil, nil); err == nil {
		t.Error("nil node accepted")
	}
	if _, err := FromHTML(page, nil); err == nil {
		t.Error("document node accepted")
	}
}

// TestClipInForceOnLayer checks that a clip path in force on the canvas
// is applied again on a mask's surface and on a pattern's tile, where the
// same transform means another place.
func TestClipInForceOnLayer(t *testing.T) {
	const circle = `<clipPath id="c"><circle cx="8" cy="8" r="8"/></clipPath>`
	// The mask's surface covers (4,4) to (20,20), so on it the mask's
	// group has the transform the outer clip was set with. The mask's
	// circle is centred on (12,12): (4,6) is in the outer one only,
	// (10,10) in both.
	mask := circle + `<mask id="m" maskUnits="userSpaceOnUse" x="4" y="4" width="16" height="16"><g transform="translate(4 4)"><rect width="20" height="20" fill="white" clip-path="url(#c)"/></g></mask>` +
		`<g clip-path="url(#c)"><rect width="20" height="20" fill="green" mask="url(#m)"/></g>`
	if got := cvPixel(t, nil, mask, 4, 6); got != cvClear {
		t.Errorf("mask: outside its clip %v", got)
	}
	if got := cvPixel(t, nil, mask, 10, 10); got != cvGreen {
		t.Errorf("mask: inside both clips %v", got)
	}
	// The tile has the identity as its transform, as the canvas has, and
	// its patternTransform puts it at (4,4).
	tile := circle + `<pattern id="p" patternUnits="userSpaceOnUse" width="16" height="16" patternTransform="translate(4 4)"><g clip-path="url(#c)"><rect width="20" height="20" fill="green"/></g></pattern>` +
		`<g clip-path="url(#c)"><rect width="20" height="20" fill="url(#p)"/></g>`
	if got := cvPixel(t, nil, tile, 4, 6); got != cvClear {
		t.Errorf("tile: outside its clip %v", got)
	}
	if got := cvPixel(t, nil, tile, 10, 10); got != cvGreen {
		t.Errorf("tile: inside both clips %v", got)
	}
}
