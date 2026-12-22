package svg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// The position lists of a <text> are read only as far as it has
// characters, and reading a big element again costs nodes, so that <use>
// cannot multiply either.
func TestRepeatedElementCost(t *testing.T) {
	const entries = 50000
	src := func(n int) string {
		return textHead + `<defs><text id="t" x="` + strings.Repeat("1 ", entries) + `" rotate="` + strings.Repeat("1 ", entries) + `">ab</text></defs>` +
			strings.Repeat(`<use href="#t"/>`, n) + `</svg>`
	}
	fonts := testFonts(t)
	c := &conv{opts: &Options{Fonts: fonts}}
	root, err := ParseElement(strings.NewReader(src(1)))
	if err != nil {
		t.Fatal(err)
	}
	e := root.Children[0].Children[0]
	c.vp = []gfx.Rect{{W: 1, H: 1}}
	if l := c.lengthList(e, "x", nil, axisX, 2); len(l) != 2 || c.listEntries != 2 {
		t.Errorf("%d values from %d entries read, want 2", len(l), c.listEntries)
	}
	if l, ok := parseNumbersN("1 2 3 x", 3); !ok || len(l) != 3 {
		t.Errorf("rotate list: %v %v", l, ok)
	}
	// 200 KB of attributes count about 800 nodes, so 100,000 nodes
	// allow about 125 readings however many uses there are.
	doc, err := ParseString(src(1000), &Options{Fonts: fonts})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(textGroups(doc)); n < 50 || n > 200 {
		t.Errorf("%d texts drawn", n)
	}
	// The same goes for path data, also in what references resolve
	// themselves: patterns, masks, clip paths and markers.
	big := strings.Repeat("h1", 2*entries)
	for name, body := range map[string]string{
		"use":    `<defs><path id="t" d="M0 0` + big + `"/></defs>` + strings.Repeat(`<use href="#t"/>`, 1000),
		"symbol": `<defs><symbol id="t" data-x="` + big + `"><path d="M0 0h1v1z"/></symbol></defs>` + strings.Repeat(`<use href="#t"/>`, 1000),
	} {
		doc, err := ParseString(cvHead+body+`</svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if n := countNodes(doc.Root); n < 50 || n > 1000 {
			t.Errorf("%s: %d nodes", name, n)
		}
	}
	// Small elements are not charged.
	if doc, err = ParseString(cvHead+`<defs><path id="t" d="M0 0h5v5z"/></defs>`+strings.Repeat(`<use href="#t"/>`, 30000)+`</svg>`, nil); err != nil {
		t.Fatal(err)
	}
	if n := countNodes(doc.Root); n < 30000 {
		t.Errorf("small path used 30,000 times: %d nodes", n)
	}
}

// Every way of making offscreen work stays inside one budget that is
// proportional to the output with its margin.
func TestRenderWorkBudget(t *testing.T) {
	filtered := func(prims, attr string, n int) string {
		return `<filter id="f" filterUnits="userSpaceOnUse" x="-1000" y="-1000" width="3000" height="3000">` + prims + `</filter>` +
			strings.Repeat(`<rect width="20" height="20" fill="red" filter="url(#f)"`+attr+`/>`, n)
	}
	// turned draws n squares, each at an angle of its own, so that what
	// they share is rendered again for each.
	turned := func(attr string, n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, `<g transform="rotate(%d.5)"><rect width="20" height="20" fill="red" %s/></g>`, i, attr)
		}
		return b.String()
	}
	full := `<rect x="-900" y="-900" width="2000" height="2000" fill="red" fill-opacity=".5"/>`
	cases := []struct {
		name, body string
		over       bool // passes the budget, so that something is left out
	}{
		{"tiles", filtered(strings.Repeat(`<feTile/>`, 255), "", 60), true},
		{"colour spaces", filtered(strings.Repeat(`<feOffset/><feOffset color-interpolation-filters="sRGB"/>`, 127), "", 60), true},
		{"lighting", filtered(strings.Repeat(`<feSpecularLighting><fePointLight z="5"/></feSpecularLighting>`, 255), "", 60), true},
		{"big path in a tile", `<pattern id="p" patternUnits="userSpaceOnUse" width="1" height="1"><path d="M0 0` + strings.Repeat("h1", 20000) + `"/></pattern>` + turned(`fill="url(#p)"`, 500), true},
		{"dashes in a tile", `<pattern id="p" patternUnits="userSpaceOnUse" width="1" height="1"><path d="M0 0H20000" stroke="red" stroke-dasharray=".5"/></pattern>` + turned(`fill="url(#p)"`, 500), true},
		{"round joins in a tile", `<pattern id="p" patternUnits="userSpaceOnUse" width="1" height="1"><path d="M0 0` + strings.Repeat("C1e5 0 0 1e5 0 0", 20) + `" fill="none" stroke="red" stroke-width="1000" stroke-linejoin="round"/></pattern>` + turned(`fill="url(#p)"`, 500), true},
		{"rotated", filtered(`<feOffset/>`, ` transform="rotate(3)"`, 3000), false},
		{"shapes in a filter", `<filter id="f" filterUnits="userSpaceOnUse" x="-1000" y="-1000" width="3000" height="3000"><feTile/></filter><g filter="url(#f)">` + strings.Repeat(full, 2000) + `</g>`, true},
		{"shapes in a pattern", `<pattern id="p" patternUnits="userSpaceOnUse" width="3000" height="3000">` + strings.Repeat(full, 2000) + `</pattern><rect width="20" height="20" fill="url(#p)"/>`, true},
	}
	for i, tc := range cases {
		if testutil.RaceEnabled && i > 0 && i < len(cases)-1 {
			continue // each uses up the budget, slowly
		}
		r := renderBody(t, tc.body, 20) // checks the work against the budget
		if want := int64(workPerPixel * (20 + 2*workMargin) * (20 + 2*workMargin)); r.maxWork != want {
			t.Fatalf("budget %d, want %d", r.maxWork, want)
		}
		if tc.over != (r.dropped > 0) {
			t.Errorf("%s: %d dropped, work %d of %d", tc.name, r.dropped, r.work, r.maxWork)
		}
	}
	// What a document may do does not depend on the output size: ten
	// shadows as large as the canvas are drawn at each.
	body := `<filter id="f"><feDropShadow dx="1" dy="1" stdDeviation="1"/></filter>` + strings.Repeat(`<rect width="20" height="20" filter="url(#f)"/>`, 10)
	for _, size := range []int{16, 200, 1500} {
		if (testing.Short() || testutil.RaceEnabled) && size > 1000 {
			continue
		}
		if r := renderBody(t, body, size); r.dropped > 0 {
			t.Errorf("%d px: %d shadows left out", size, r.dropped)
		}
	}
}

// A clip path or mask whose content does not fit the budget hides what
// it applies to rather than showing it.
func TestIncompleteMaskHides(t *testing.T) {
	body := `<mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="20" height="20"><rect width="20" height="20" fill="white"/><rect width="20" height="20"/></mask><rect width="20" height="20" fill="red" mask="url(#m)"/>`
	doc, err := ParseString(cvHead+body+`</svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	for limit := int64(0); limit < 20000; limit += 100 {
		s := gfx.NewSurface(20, 20)
		r := newRenderer(20, 20)
		r.maxWork = limit
		r.renderGroup(s, doc.Root)
		if c := s.Pixel(10, 10); c.A != 0 {
			t.Fatalf("budget %d: masked content shows: %v", limit, c)
		}
	}
}

// The same holds when another limit is what stops the mask.
func TestMaskOverLayerLimitHides(t *testing.T) {
	doc, err := ParseString(cvHead+`<mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="20" height="20"><rect width="20" height="20" fill="white"/><g opacity=".999"><rect width="20" height="20"/><rect width="20" height="20"/></g></mask><rect width="20" height="20" fill="red" mask="url(#m)"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int64{0, minLive} {
		s := gfx.NewSurface(20, 20)
		r := newRenderer(20, 20)
		r.liveMax = limit
		r.renderGroup(s, doc.Root)
		if c := s.Pixel(10, 10); c.A > 2 {
			t.Errorf("live limit %d: masked content shows: %v", limit, c)
		}
	}
}

// A tile left out because too many layers were open is drawn once they
// are not.
func TestCrowdedTileRetried(t *testing.T) {
	doc, err := ParseString(cvHead+`<pattern id="p" patternUnits="userSpaceOnUse" width="20" height="20"><g opacity=".999"><rect width="20" height="20" fill="red"/><rect width="20" height="20" fill="red"/></g></pattern><rect width="20" height="20" fill="url(#p)"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := gfx.NewSurface(20, 20)
	r := newRenderer(20, 20)
	limit := r.liveMax
	r.liveMax = 0
	r.renderGroup(s, doc.Root)
	if c := s.Pixel(10, 10); c.A != 0 {
		t.Fatalf("drawn over the limit: %v", c)
	}
	r.liveMax = limit
	r.renderGroup(s, doc.Root)
	if c := s.Pixel(10, 10); c.R < 250 {
		t.Errorf("not drawn once there was room: %v", c)
	}
}

func TestRepeatedClipAndDashCost(t *testing.T) {
	// A shared clip path costs nodes by its segments, but an ordinary
	// one can be used by thousands of groups.
	clipped := func(segs, n int) int {
		doc, err := ParseString(cvHead+`<clipPath id="c"><path d="M0 0`+strings.Repeat("h1", segs)+`V20z"/></clipPath>`+
			strings.Repeat(`<rect width="20" height="20" clip-path="url(#c)"/>`, n)+`</svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := doc.render(gfx.NewSurface(20, 20))
		checkWork(t, r)
		return r.nodes
	}
	if n := clipped(1000, 3000); n < 6000 {
		t.Errorf("ordinary clip path: %d nodes drawn", n)
	}
	if n := clipped(64000, 3000); n > 500 {
		t.Errorf("big clip path: %d nodes drawn", n)
	}
	// So does one in an SVG image, each time the image is drawn.
	inner, err := ParseString(cvHead+`<clipPath id="c"><path d="M0 0`+strings.Repeat("h1", 64000)+`V20z"/></clipPath>`+
		strings.Repeat(`<rect width="20" height="20" clip-path="url(#c)"/>`, 50)+`</svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c := treeCost(inner.Root); c < 50*1000 {
		t.Errorf("50 uses of a clip path of 64000 segments cost %d nodes", c)
	}
	// 200,000 dashes a line.
	doc, err := ParseString(cvHead+strings.Repeat(`<path d="M0 0H1e5" stroke="red" stroke-dasharray=".5"/>`, 1000)+`</svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := countNodes(doc.Root); n > 100 {
		t.Errorf("%d finely dashed lines", n)
	}
	// Past gfx's limit a stroke is solid, and costs no dashes.
	st := &Stroke{StrokeStyle: gfx.StrokeStyle{Dash: []float64{1e-9}}}
	if n := measure(gfx.NewPath().Rect(gfx.Rect{W: 9, H: 9})).dashes(st); n != 0 {
		t.Errorf("solid stroke counts %v dashes", n)
	}
}

func TestImageReuseCost(t *testing.T) {
	// A big raster is decoded once, so using it again costs little.
	img := `data:image/png;base64,` + pngBase64(t) + strings.Repeat(" ", 500000)
	doc, err := ParseString(cvHead+`<defs><image id="i" width="4" height="4" href="`+img+`"/></defs>`+strings.Repeat(`<use href="#i"/>`, 100)+`<rect id="last" width="1" height="1"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	last := doc.Root.Children[len(doc.Root.Children)-1].(*Group).Children
	if p, ok := last[len(last)-1].(*Path); !ok || p.ID != "last" {
		t.Errorf("content after 100 uses of an image is left out")
	}
	// An SVG image costs its nodes each time it is drawn.
	inner := `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20">` + strings.Repeat(`<rect width="20" height="20"/>`, 1000) + `</svg>`
	url := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(inner))
	doc, err = ParseString(cvHead+strings.Repeat(`<image width="20" height="20" href="`+url+`"/>`, 300)+`</svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := doc.render(gfx.NewSurface(20, 20)); r.nodes > 110_000 || r.nodes < 50_000 {
		t.Errorf("%d nodes drawn", r.nodes)
	}
}

// pngBase64 is a small PNG.
func pngBase64(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestFilterFunctionsDoNotClip(t *testing.T) {
	bar := `<rect x="20" y="50" width="160" height="4" fill="#00f" style="filter: %s"/>`
	pixel := func(body string, x, y int) gfx.Color {
		t.Helper()
		doc, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100">`+body+`</svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		return doc.Rasterize(200, 100).Pixel(x, y)
	}
	redC := gfx.RGB(255, 0, 0)
	for _, tc := range []struct {
		name, body string
		x, y       int
	}{
		{"shadow under a thin bar", fmt.Sprintf(bar, "drop-shadow(0 10px 0 red)"), 100, 62},
		{"shadow beside a small circle", `<circle cx="50" cy="50" r="5" fill="#00f" style="filter: drop-shadow(30px 0 0 red)"/>`, 80, 50},
		{"stroke wider than the box", `<rect x="20" y="45" width="160" height="10" fill="#00f" stroke="red" stroke-width="20" style="filter: opacity(1)"/>`, 100, 38},
		{"line with no height", `<line x1="20" y1="50" x2="180" y2="50" stroke="red" stroke-width="10" style="filter: opacity(1)"/>`, 100, 47},
		{"square cap", `<line x1="50" y1="50" x2="100" y2="50" stroke="red" stroke-width="20" stroke-linecap="square" style="filter: opacity(1)"/>`, 42, 42},
		{"miter", `<path d="M20 60 L100 40 L180 60" fill="none" stroke="red" stroke-width="10" stroke-miterlimit="10" style="filter: opacity(1)"/>`, 100, 36},
		{"shadow of a shadow", fmt.Sprintf(bar, "drop-shadow(0 10px 0 lime) drop-shadow(0 20px 0 red)"), 100, 82},
		{"nested shadow", `<g style="filter: drop-shadow(0 20px 0 red)">` + fmt.Sprintf(bar, "drop-shadow(0 10px 0 lime)") + `</g>`, 100, 82},
		{"marker", `<marker id="m" markerUnits="userSpaceOnUse" markerWidth="30" markerHeight="30" refX="15" refY="15"><rect width="30" height="30" fill="red"/></marker><path d="M100 50h1" marker-start="url(#m)" style="filter: opacity(1)"/>`, 90, 40},
		{"moved child", `<g style="filter: opacity(1)"><rect width="5" height="5"/><g transform="translate(100 50)"><rect width="9" height="9" fill="red"/></g></g>`, 105, 55},
	} {
		if c := pixel(tc.body, tc.x, tc.y); c != redC {
			t.Errorf("%s: %v at (%d,%d), want red", tc.name, c, tc.x, tc.y)
		}
	}
	// blur(8px) of a 4 px bar, 8 px from its middle.
	want := 255 * (math.Erf((54-44.5)/(8*math.Sqrt2)) - math.Erf((50-44.5)/(8*math.Sqrt2))) / 2
	if c := pixel(fmt.Sprintf(bar, "blur(8px)"), 100, 44); math.Abs(float64(c.A)-want) > 4 {
		t.Errorf("blur of a thin bar: %v, want alpha %.0f", c, want)
	}
}

// A blur is the same picture at every output size.
func TestBlurIndependentOfSize(t *testing.T) {
	sizes := []int{40, 100, 300, 900}
	big := []int{3000}
	if testing.Short() || testutil.RaceEnabled {
		sizes, big = sizes[:3], nil
	}
	at := func(src string, size int, x, y float64) float64 {
		t.Helper()
		doc, err := ParseString(src, nil)
		if err != nil {
			t.Fatal(err)
		}
		s := gfx.NewSurface(size, size)
		s.Scale(float64(size)/doc.Width, float64(size)/doc.Height)
		r := doc.render(s)
		checkWork(t, r)
		return float64(s.Pixel(int(x*float64(size-1)), int(y*float64(size-1))).A)
	}
	head := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">`
	square := head + `<filter id="f" x="-2" y="-2" width="5" height="5"><feGaussianBlur stdDeviation="15"/></filter><rect x="40" y="40" width="20" height="20" fill="red" filter="url(#f)"/></svg>`
	// The square of the 1D value: both axes blur.
	want := 255 * math.Pow(math.Erf(10/(15*math.Sqrt2)), 2)
	for _, size := range append(big, sizes...) {
		if a := at(square, size, 0.5, 0.5); math.Abs(a-want) > 5 {
			t.Errorf("%d px: centre alpha %v, want %.0f", size, a, want)
		}
	}
	// Content that reaches far past the canvas has no dark edges.
	for _, sd := range []int{25, 60} {
		solid := head + fmt.Sprintf(`<filter id="f" filterUnits="userSpaceOnUse" x="-5000" y="-5000" width="10000" height="10000"><feGaussianBlur stdDeviation="%d"/></filter><rect x="-5000" y="-5000" width="10000" height="10000" fill="red" filter="url(#f)"/></svg>`, sd)
		for _, size := range sizes {
			for _, p := range [][2]float64{{0.5, 0.5}, {0, 0.5}, {0, 0}, {1, 1}} {
				if a := at(solid, size, p[0], p[1]); a < 254 {
					t.Errorf("deviation %d, %d px: alpha %v at %v, want solid", sd, size, a, p)
				}
			}
		}
	}
	// Two filters in a row, and an offset, bring content in from their
	// reach together.
	far := head + `<filter id="f" filterUnits="userSpaceOnUse" x="-5000" y="-5000" width="10000" height="10000"><feOffset dx="300"/></filter><rect x="-600" width="100" height="100" fill="red" style="filter: url(#f) url(#f)"/></svg>`
	for _, size := range sizes {
		if a := at(far, size, 0.5, 0.5); a != 255 {
			t.Errorf("%d px: content moved in from 6 canvases away: alpha %v", size, a)
		}
	}
}

// Nested filtered groups count against the live layer limit.
func TestNestedFilterLayers(t *testing.T) {
	src := cvHead + `<filter id="f" filterUnits="userSpaceOnUse" x="-100" y="-100" width="300" height="300"><feOffset/></filter>` +
		strings.Repeat(`<g filter="url(#f)">`, 40) + `<rect width="20" height="20" fill="red"/>` + strings.Repeat(`</g>`, 40) + `</svg>`
	doc, err := ParseString(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	const size = 200
	r := doc.render(rasterSurface(doc, size))
	checkWork(t, r)
	if r.livePeak < 40*size*size {
		t.Errorf("live peak %d pixels for 40 nested layers of %d", r.livePeak, size*size)
	}
	// Past the limit the inner groups are left out.
	r = newRenderer(size, size)
	r.liveMax = 5 * size * size
	s := rasterSurface(doc, size)
	r.renderGroup(s, doc.Root)
	checkWork(t, r)
	if c := s.Pixel(100, 100); c.A != 0 {
		t.Errorf("group past the limit drawn: %v", c)
	}
	if r.live != 0 {
		t.Errorf("%d pixels left counted", r.live)
	}
}
