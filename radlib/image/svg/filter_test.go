package svg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/gfx/filtergraph"
)

func TestFilterReferences(t *testing.T) {
	green := `<rect width="20" height="20" fill="green" filter="%s"/>`
	cases := []struct {
		name, body string
		want       gfx.Color
	}{
		{"missing filter draws unfiltered", fmt.Sprintf(green, "url(#nope)"), cvGreen},
		{"reference to a non-filter draws unfiltered", `<rect id="r"/>` + fmt.Sprintf(green, "url(#r)"), cvGreen},
		{"empty filter is not drawn", `<filter id="f"/>` + fmt.Sprintf(green, "url(#f)"), cvClear},
		{"zero-size region is not drawn", `<filter id="f" width="0"><feOffset/></filter>` + fmt.Sprintf(green, "url(#f)"), cvClear},
		{"negative subregion is not drawn", `<filter id="f"><feFlood width="-5"/></filter>` + fmt.Sprintf(green, "url(#f)"), cvClear},
		{"malformed function list is ignored", fmt.Sprintf(green, "blur(-1)"), cvGreen},
		{"none", fmt.Sprintf(green, "none"), cvGreen},
		{"unknown primitive is skipped", `<filter id="f"><feBogus/><feOffset/></filter>` + fmt.Sprintf(green, "url(#f)"), cvGreen},
	}
	for _, tc := range cases {
		cvWant(t, tc.name, cvPixel(t, nil, tc.body, 10, 10), tc.want)
	}
	// A horizontal line has an empty bounding box: an objectBoundingBox
	// filter on it is not drawn, a userSpaceOnUse one is.
	line := `<filter id="f"%s><feOffset/></filter><line x1="0" y1="10" x2="20" y2="10" stroke="green" stroke-width="4" filter="url(#f)"/>`
	cvWant(t, "objectBoundingBox on a line", cvPixel(t, nil, fmt.Sprintf(line, ""), 10, 10), cvClear)
	cvWant(t, "userSpaceOnUse on a line", cvPixel(t, nil, fmt.Sprintf(line, ` filterUnits="userSpaceOnUse"`), 10, 10), cvGreen)
	// A flood draws even on an empty group.
	cvWant(t, "flood on an empty group", cvPixel(t, nil, `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="20" height="20"><feFlood flood-color="green"/></filter><g filter="url(#f)"/>`, 10, 10), cvGreen)
}

func TestFilterFunctions(t *testing.T) {
	half := cvPixel(t, nil, `<rect width="20" height="20" fill="green" filter="opacity(50%)"/>`, 10, 10)
	if half.A < 120 || half.A > 135 {
		t.Errorf("opacity(50%%): %v", half)
	}
	grey := cvPixel(t, nil, `<rect width="20" height="20" fill="rgb(255,0,0)" filter="grayscale(1)"/>`, 10, 10)
	if grey.R != grey.G || grey.G != grey.B {
		t.Errorf("grayscale: %v", grey)
	}
	// Two filters chain: blur after flood.
	two := cvPixel(t, nil, `<filter id="a"><feFlood flood-color="green"/></filter><rect width="20" height="20" fill="red" filter="url(#a) invert(0)"/>`, 10, 10)
	cvWant(t, "two filters", two, cvGreen)
}

func TestFilterRotated(t *testing.T) {
	// The offset is in the element's user space: rotated by 90 degrees,
	// dx moves the shape down on the canvas.
	body := `<filter id="f" filterUnits="userSpaceOnUse" x="-20" y="-20" width="60" height="60"><feOffset dx="8"/></filter>` +
		`<g transform="rotate(90 10 10)"><rect x="8" y="0" width="4" height="4" fill="green" filter="url(#f)"/></g>`
	// rect at user (8..12, 0..4) maps to device (16..20, 8..12); moved
	// by 8 in user x, which is device y: (16..20, 16..20).
	cvWant(t, "rotated offset moves down", cvPixel(t, nil, body, 18, 18), cvGreen)
	cvWant(t, "rotated offset leaves the old place", cvPixel(t, nil, body, 18, 10), cvClear)
}

func TestFilterTree(t *testing.T) {
	doc, err := ParseString(cvHead+`<filter id="f"><feGaussianBlur stdDeviation="2" result="b"/><feOffset in="b" dx="1"/></filter><rect width="10" height="10" filter="url(#f)"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var found *Filter
	var walk func(g *Group)
	walk = func(g *Group) {
		if len(g.Filters) > 0 {
			found = g.Filters[0]
		}
		for _, ch := range g.Children {
			if cg, ok := ch.(*Group); ok {
				walk(cg)
			}
		}
	}
	walk(doc.Root)
	if found == nil || found.ID != "f" || found.Graph == nil || len(found.Graph.Nodes) != 2 {
		t.Fatalf("filter in tree: %+v", found)
	}
	if r := found.Rect; r.X != -1 || r.W != 12 {
		t.Errorf("region %+v", r)
	}
}

func TestFilterCycles(t *testing.T) {
	// feImage cycles end after a few nodes.
	bodies := []string{
		`<filter id="f"><feImage href="#r"/></filter><rect id="r" width="20" height="20" fill="green" filter="url(#f)"/>`,
		`<filter id="f"><feImage href="#a"/></filter><filter id="g"><feImage href="#b"/></filter>` +
			`<rect id="a" width="20" height="20" fill="green" filter="url(#g)"/><rect id="b" width="20" height="20" fill="green" filter="url(#f)"/>`,
		`<filter id="f"><feImage href="#g1"/></filter><g id="g1" filter="url(#f)"><rect width="20" height="20" fill="green"/></g>`,
	}
	for i, b := range bodies {
		if r := renderBody(t, b, 20); r.nodes > 100 {
			t.Errorf("cycle %d: %d nodes rendered", i, r.nodes)
		}
	}
}

func TestFilterBudgets(t *testing.T) {
	// More primitives than allowed: the filter is not used.
	many := strings.Repeat(`<feOffset dx="0"/>`, maxFilterPrimitives+1)
	cvWant(t, "too many primitives", cvPixel(t, nil, `<filter id="f">`+many+`</filter><rect width="20" height="20" fill="green" filter="url(#f)"/>`, 10, 10), cvClear)
	// A huge region and blur stay inside the work budget.
	renderBody(t, `<filter id="f" filterUnits="userSpaceOnUse" x="-1e9" y="-1e9" width="2e9" height="2e9"><feGaussianBlur stdDeviation="1e9"/><feMorphology radius="1e9"/><feTurbulence baseFrequency="0.1" numOctaves="1000000"/></filter><rect width="20" height="20" fill="green" filter="url(#f)"/>`, 20)
	// Many filtered elements share one work budget.
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200"><filter id="f"><feGaussianBlur stdDeviation="3"/><feMorphology radius="2"/></filter>`)
	for i := 0; i < 150; i++ {
		b.WriteString(`<rect width="200" height="200" filter="url(#f)"/>`)
	}
	b.WriteString(`</svg>`)
	doc, err := ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	checkWork(t, doc.render(gfx.NewSurface(200, 200)))
}

func FuzzFilterParse(f *testing.F) {
	f.Add([]byte("\x01\x02\x03\x04\x05"))
	f.Add([]byte("\x10\x22\x05\x07\x30\x11\x09"))
	prims := []string{
		`<feGaussianBlur stdDeviation="%d %d" in="%s" result="%s"/>`,
		`<feOffset dx="%d" dy="%d" in="%s" result="%s"/>`,
		`<feFlood flood-color="green" x="%d" width="%d" in="%s" result="%s"/>`,
		`<feMorphology radius="%d %d" in="%s" result="%s"/>`,
		`<feTurbulence baseFrequency="0.0%d" numOctaves="%d" in="%s" result="%s"/>`,
		`<feConvolveMatrix order="%d" targetX="%d" kernelMatrix="1 0 1 0 1 0 1 0 1" in="%s" result="%s"/>`,
		`<feComposite operator="arithmetic" k1="%d" k2="%d" in="%s" in2="%s"/>`,
		`<feDiffuseLighting surfaceScale="%d" diffuseConstant="%d" in="%s" result="%s"><fePointLight x="5" y="5" z="3"/></feDiffuseLighting>`,
		`<feImage href="#r%d" x="%d" in="%s" result="%s"/>`,
		`<feTile in="%s%d%d" result="%s"/>`,
		`<feMerge result="%[4]s"><feMergeNode in="%[3]s"/><feMergeNode/></feMerge>`,
	}
	names := []string{"a", "b", "SourceGraphic", "SourceAlpha", "BackgroundImage", ""}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64 {
			return
		}
		var b strings.Builder
		b.WriteString(cvHead + `<filter id="f0" primitiveUnits="`)
		if len(data) > 0 && data[0]%2 == 1 {
			b.WriteString("objectBoundingBox")
		} else {
			b.WriteString("userSpaceOnUse")
		}
		b.WriteString(`">`)
		for i := 1; i+3 < len(data); i += 4 {
			p := prims[int(data[i])%len(prims)]
			b.WriteString(fmt.Sprintf(p, int(int8(data[i+1])), int(int8(data[i+2])), names[int(data[i+3])%len(names)], names[int(data[i+3]/8)%len(names)]))
		}
		b.WriteString(`</filter><rect id="r0" width="12" height="9" fill="green" filter="url(#f0)"/><rect id="r1" x="5" width="5" height="5" filter="url(#f0) blur(1)"/></svg>`)
		doc, err := ParseString(b.String(), nil)
		if err != nil {
			return
		}
		r := doc.render(gfx.NewSurface(20, 20))
		checkWork(t, r)
		if r.nodes > 100_000 {
			t.Fatalf("%d nodes rendered:\n%s", r.nodes, b.String())
		}
	})
}

func TestFilterReviewFixes(t *testing.T) {
	// Each filter of a list uses its own region: the shadow reaches past
	// the region of grayscale().
	doc, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200"><rect width="100" height="100" fill="green" filter="grayscale(1) drop-shadow(60px 60px 0 red)"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c := doc.Rasterize(200, 200).Pixel(140, 140); c.A == 0 {
		t.Errorf("shadow cut by the first filter's region: %v", c)
	}
	// Big canvases filter at a lower resolution instead of dropping the
	// element.
	doc, err = ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200"><filter id="f"><feOffset dx="1"/></filter><rect width="200" height="200" fill="blue" filter="url(#f)"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c := doc.Rasterize(3800, 3800).Pixel(1900, 1900); c.A == 0 {
		t.Errorf("large canvas dropped the element: %v", c)
	}
	// A chain of feImages, each drawing an element filtered by the next,
	// shares one rendering's budgets and depth limit.
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">`)
	const n = 40
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<filter id="f%d" filterUnits="userSpaceOnUse" x="-1000" y="-1000" width="3000" height="3000"><feImage href="#r%d"/><feGaussianBlur stdDeviation="30"/></filter>`, i, i+1)
		fmt.Fprintf(&b, `<rect id="r%d" width="1000" height="1000" filter="url(#f%d)"/>`, i, i)
	}
	fmt.Fprintf(&b, `<rect id="r%d" width="10" height="10"/></svg>`, n)
	doc, err = ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Each of the n+1 chains is cut maxFeImageDepth feImages down.
	r := doc.render(gfx.NewSurface(100, 100))
	checkWork(t, r)
	if r.nodes > 5*(n+1)*(maxFeImageDepth+1) {
		t.Errorf("feImage chain: %d nodes rendered", r.nodes)
	}
}

func TestFeImageKeepsItsClip(t *testing.T) {
	body := `<defs><clipPath id="C"><rect width="10" height="20"/></clipPath>` +
		`<rect id="e" width="20" height="20" fill="green" clip-path="url(#C)"/></defs>` +
		`<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="20" height="20"><feImage href="#e"/><feOffset dx="-10"/></filter>` +
		`<g clip-path="url(#C)"><g filter="url(#f)"/></g>`
	cvWant(t, "feImage content clipped on its own canvas", cvPixel(t, nil, body, 5, 10), cvClear)
}

func TestFilterWholeReviewFixes(t *testing.T) {
	// A clip path in force outside a filter is applied again inside
	// the filter's layer.
	clip := `<defs><clipPath id="C"><rect width="10" height="20"/></clipPath></defs>`
	body := clip + `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="20" height="20"><feOffset dx="-10"/></filter>` +
		`<g clip-path="url(#C)"><g filter="url(#f)"><rect width="20" height="20" fill="green" clip-path="url(#C)"/></g></g>`
	cvWant(t, "clip inside a filter", cvPixel(t, nil, body, 5, 10), cvClear)
	// in="" reads the previous result.
	body = `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="20" height="20">` +
		`<feFlood flood-color="red"/><feFlood flood-color="green" result="g"/><feOffset in=""/></filter>` +
		`<rect width="20" height="20" filter="url(#f)"/>`
	cvWant(t, `in=""`, cvPixel(t, nil, body, 5, 5), cvGreen)
	// An empty subregion at the origin gives a transparent result.
	body = `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="20" height="20">` +
		`<feFlood flood-color="green" x="0" y="0" width="0" height="0"/></filter>` +
		`<rect width="20" height="20" filter="url(#f)"/>`
	cvWant(t, "empty subregion", cvPixel(t, nil, body, 5, 5), cvClear)
	// It stays empty for the primitives that read it, and an feImage
	// with it draws nothing.
	body = `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="20" height="20">` +
		`<feFlood flood-color="green" x="0" y="0" width="0" height="0"/>` +
		`<feComponentTransfer><feFuncA type="linear" intercept="1"/></feComponentTransfer></filter>` +
		`<rect width="20" height="20" filter="url(#f)"/>`
	cvWant(t, "empty subregion as input", cvPixel(t, nil, body, 5, 5), cvClear)
	body = `<defs><rect id="r" width="20" height="20" fill="green"/></defs>` +
		`<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="20" height="20">` +
		`<feImage href="#r" x="0" y="0" width="0" height="0"/></filter>` +
		`<rect width="20" height="20" filter="url(#f)"/>`
	cvWant(t, "feImage with an empty subregion", cvPixel(t, nil, body, 5, 5), cvClear)
	cvWant(t, "feImage control", cvPixel(t, nil, strings.Replace(body, `width="0" height="0"`, `width="20" height="20"`, 1), 5, 5), cvGreen)
}

func TestFilterSecurityReviewFixes(t *testing.T) {
	// A big filter costs budget each time it is used.
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><filter id="f"><feComponentTransfer><feFuncR type="table" tableValues="`)
	b.WriteString(strings.Repeat("0 1 ", 250000))
	b.WriteString(`"/></feComponentTransfer></filter>`)
	b.WriteString(strings.Repeat(`<rect width="20" height="20" filter="url(#f)"/>`, 20000))
	b.WriteString(`</svg>`)
	doc, err := ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	filtered := len(filteredGroups(doc.Root))
	if filtered == 0 || filtered > 100 {
		t.Errorf("%d filtered elements", filtered)
	}
	// An feImage of a data: URL renders with the renderer's budgets.
	doc, err = ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><filter id="f"><feImage href="data:image/svg+xml;base64,`+base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><rect width="20" height="20" fill="green"/></svg>`))+`"/></filter><rect width="20" height="20" filter="url(#f)"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	gs := filteredGroups(doc.Root)
	if len(gs) != 1 || gs[0].Filters[0].Graph.Nodes[0].Op.(filtergraph.Image).Content == nil {
		t.Fatalf("filtered groups %+v", gs)
	}
	if c := doc.Rasterize(20, 20).Pixel(10, 10); c != gfx.RGB(0, 128, 0) {
		t.Errorf("feImage of a data URL: %v", c)
	}
}

func filteredGroups(g *Group) []*Group {
	var out []*Group
	if len(g.Filters) > 0 {
		out = append(out, g)
	}
	for _, n := range g.Children {
		if c, ok := n.(*Group); ok {
			out = append(out, filteredGroups(c)...)
		}
	}
	return out
}

func TestFilterSecurityReReviewFixes(t *testing.T) {
	// A raster shown by many feImages and images is converted once.
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	var pb bytes.Buffer
	if err := png.Encode(&pb, img); err != nil {
		t.Fatal(err)
	}
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pb.Bytes())
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20">`)
	fmt.Fprintf(&b, `<filter id="f"><feImage href="%s"/></filter><image id="i" width="4" height="4" href="%s"/>`, url, url)
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&b, `<rect x="%d" width="%d" height="4" filter="url(#f)"/><use href="#i" x="%d"/>`, i%10, 1+i%7, i%10)
	}
	b.WriteString(`</svg>`)
	doc, err := ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := doc.render(gfx.NewSurface(20, 20)); len(r.images) != 1 {
		t.Errorf("%d raster copies", len(r.images))
	}
	// A primitive with many attributes costs budget for them.
	b.Reset()
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><filter id="f"><feFlood`)
	for i := 0; i < 100000; i++ {
		fmt.Fprintf(&b, ` a%d=""`, i)
	}
	b.WriteString(`/></filter>`)
	b.WriteString(strings.Repeat(`<rect width="20" height="20" filter="url(#f)"/>`, 1000))
	b.WriteString(`</svg>`)
	doc, err = ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(filteredGroups(doc.Root)); n == 0 || n > 20 {
		t.Errorf("%d filtered elements", n)
	}
}

func TestConvIsAncestor(t *testing.T) {
	root, err := ParseElement(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg"><g><g><rect/><rect/></g><circle/></g><g><path/></g></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	var all []*Element
	var walk func(e *Element)
	walk = func(e *Element) {
		all = append(all, e)
		for ch := range e.kids() {
			walk(ch)
		}
	}
	walk(root)
	c := &conv{root: root}
	for _, a := range all {
		for _, e := range all {
			if got, want := c.isAncestor(a, e), isAncestor(a, e); got != want {
				t.Errorf("isAncestor(%s, %s) = %v, want %v", a.Name, e.Name, got, want)
			}
		}
	}
}

// checkWork checks that a rendering stayed inside its budgets.
func checkWork(t testing.TB, r *renderer) {
	t.Helper()
	if r.work > r.maxWork {
		t.Errorf("work %d over the budget %d", r.work, r.maxWork)
	}
	if r.livePeak > r.liveMax {
		t.Errorf("%d live layer pixels, limit %d", r.livePeak, r.liveMax)
	}
}

// renderBody renders the content of a 20 by 20 document into a square of
// size pixels, checks the budgets and returns the renderer.
func renderBody(t testing.TB, body string, size int) *renderer {
	t.Helper()
	doc, err := ParseString(cvHead+body+`</svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := doc.render(rasterSurface(doc, size))
	checkWork(t, r)
	return r
}
