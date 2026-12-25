package svg

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// TestManySmallEffects draws more small shapes with an effect than
// canvas-sized layers fit in a rendering's budget: a shape costs what it
// covers, not the canvas.
func TestManySmallEffects(t *testing.T) {
	const defs = `<mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="400" height="400"><rect width="400" height="400" fill="white"/></mask>` +
		`<clipPath id="c"><path d="M0 0H400V400H0z"/><path d="M0 0H1V1z"/></clipPath>` +
		`<radialGradient id="g"><stop stop-color="green"/><stop offset="1" stop-color="#008100"/></radialGradient>`
	for name, attr := range map[string]string{
		"mask":            `fill="green" mask="url(#m)"`,
		"clip path":       `fill="green" clip-path="url(#c)"`,
		"gradient":        `fill="url(#g)"`,
		"gradient stroke": `fill="none" stroke="url(#g)" stroke-width="4"`,
	} {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="400" height="400"><defs>` + defs + `</defs>`)
			for i := range 400 {
				fmt.Fprintf(&b, `<rect x="%d" y="%d" width="12" height="8" %s/>`, i%20*20+4, i/20*20+4, attr)
			}
			b.WriteString(`</svg>`)
			d, err := ParseString(b.String(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := gfx.NewSurface(400, 400)
			if r := d.render(s); r.dropped != 0 {
				t.Errorf("%d pieces left out", r.dropped)
			}
			for i := range 400 {
				// Inside the shape, or inside the stroke of its left side.
				if c := s.At(i%20*20+5, i/20*20+8).(color.RGBA); c.G < 127 || c.G > 130 || c.R != 0 || c.B != 0 || c.A != 255 {
					t.Fatalf("shape %d is %v, want green", i, c)
				}
			}
		})
	}
}

// TestRenderingChangesNothing draws documents twice, and at the same time.
func TestRenderingChangesNothing(t *testing.T) {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="100" height="100">` +
		`<radialGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="green"/></radialGradient>` +
		`<mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="100" height="100"><circle cx="50" cy="50" r="45" fill="white"/></mask>`
	for _, body := range []string{
		`<rect x="20" y="30" width="60" height="30" fill="url(#g)" stroke="blue" stroke-width="4"/>`,
		`<rect x="20" y="30" width="60" height="30" fill="none" stroke="url(#g)" stroke-width="4"/>`,
		`<g mask="url(#m)"><rect width="10" height="90" y="5" x="45"/></g><g mask="url(#m)"><rect width="90" height="10" y="45" x="5"/></g>`,
		`<g style="filter:drop-shadow(2px 2px 1px red)"><path d="M20 20H80" stroke="blue" stroke-width="4" vector-effect="non-scaling-stroke" transform="scale(.5)"/></g>`,
	} {
		d, err := ParseString(head+body+`</svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		pics := make([]*gfx.Surface, 5)
		pics[0] = d.Rasterize(100, 100)
		var wg sync.WaitGroup
		for i := 1; i < len(pics); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				pics[i] = d.Rasterize(100, 100)
			}()
		}
		wg.Wait()
		for i, p := range pics[1:] {
			if !bytes.Equal(p.Pix, pics[0].Pix) {
				t.Errorf("%s: picture %d is not like the first", body, i+2)
			}
		}
	}
}

// TestStrokeAfterGradient: the outline stays where it is after a fill with
// an elliptical gradient.
func TestStrokeAfterGradient(t *testing.T) {
	d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><radialGradient id="g"><stop/></radialGradient><rect x="20" y="30" width="60" height="30" fill="url(#g)" stroke="blue" stroke-width="4"/></svg>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := d.Rasterize(100, 100)
	for _, p := range []image.Point{{20, 45}, {79, 45}, {50, 30}, {50, 59}} {
		if c := s.At(p.X, p.Y).(color.RGBA); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("the stroke at %v is %v", p, c)
		}
	}
}

// TestRulesCostNodes: what a rule gives to every element counts for every
// element, so that a small document doesn't take much memory.
func TestRulesCostNodes(t *testing.T) {
	path := "M0 0" + strings.Repeat("L1 1", 5000)
	for name, rule := range map[string]string{
		"d":              `d:path("` + path + `")`,
		"clip-path path": `clip-path:path("` + path + `")`,
		"polygon":        `clip-path:polygon(0 0` + strings.Repeat(",1px 1px", 2500) + `)`,
		"dashes":         `stroke:red;stroke-dasharray:1` + strings.Repeat(",1", 10000),
	} {
		d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><style>path{`+rule+`}</style>`+strings.Repeat(`<path d="M0 0H9"/>`, 3000)+`</svg>`, &Options{MaxNodes: 10_000})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		var walk func(g *Group)
		walk = func(g *Group) {
			for _, c := range g.Children {
				switch c := c.(type) {
				case *Group:
					walk(c)
				case *Path:
					n++
				}
			}
		}
		walk(d.Root)
		if n == 0 || n > 300 {
			t.Errorf("%s: %d elements with 20 KB of values each, want some, but no more than 300", name, n)
		}
	}
}

// TestSheetsPerDocument: 64 style sheets are the most a document loads,
// however many of its sheets import them.
func TestSheetsPerDocument(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat(`<style>`+strings.Repeat(`@import "a.css";`, 10)+`</style>`, 20) + `</svg>`
	root, err := ParseElement(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	loads := 0
	budget := &imageBudget{bytes: 1 << 20}
	st := newStyler(root, &Options{BaseURL: "https://example.com/a.svg", Load: func(string) ([]byte, error) { loads++; return make([]byte, 1000), nil }}, budget)
	st.style(root, nil) // loads the imports
	if used := 1<<20 - budget.bytes; loads != 1 || used != maxSheets*1000 {
		t.Errorf("%d loads and %d bytes, want 1 and %d", loads, used, maxSheets*1000)
	}
}

// TestFixedStrokeInFilter: a filter function doesn't cut off a stroke whose
// width is that on the screen, nor its markers.
func TestFixedStrokeInFilter(t *testing.T) {
	count := func(filter string) int {
		d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200"><marker id="k" markerWidth="5" markerHeight="5" refX="2.5" refY="2.5"><rect width="5" height="5" fill="red"/></marker>`+
			`<g transform="scale(0.05)"><g style="filter:`+filter+`"><path d="M1000 1000H3000" stroke="blue" stroke-width="40" vector-effect="non-scaling-stroke"/><path d="M1000 3000H3000" stroke="blue" stroke-width="10" marker-end="url(#k)" vector-effect="non-scaling-stroke"/></g></g></svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for i, s := 3, d.Rasterize(200, 200); i < len(s.Pix); i += 4 {
			if s.Pix[i] != 0 {
				n++
			}
		}
		return n
	}
	want := count("none")
	for _, f := range []string{"brightness(1)", "drop-shadow(0 0 0 red)", "brightness(1) brightness(1)"} {
		if got := count(f); got != want {
			t.Errorf("%s: %d pixels, want %d as without", f, got, want)
		}
	}
}
