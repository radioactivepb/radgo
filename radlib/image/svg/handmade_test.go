package svg

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	fg "git.radon.win/radon/radgo/radlib/image/gfx/filtergraph"
)

// What a program leaves out of a tree of its own isn't drawn.
func TestTreeWithNil(t *testing.T) {
	red := &Fill{Paint: Color{gfx.RGB(255, 0, 0)}, Opacity: 1}
	box := func(w float64) *Path { return &Path{Data: gfx.NewPath().Rect(gfx.Rect{W: w, H: 10}), Fill: red} }
	group := func(f func(*Group), nodes ...Node) *Group {
		g := &Group{Transform: gfx.Identity, Opacity: 1, Children: nodes}
		if f != nil {
			f(g)
		}
		return g
	}
	filter := func(nodes ...fg.Node) func(*Group) {
		return func(g *Group) {
			r := gfx.Rect{W: 10, H: 10}
			g.Filters = []*Filter{{Rect: r, Graph: &fg.Graph{Region: r, Nodes: nodes}}}
		}
	}
	for name, root := range map[string]*Group{
		"root":            nil,
		"node":            group(nil, nil),
		"group":           group(nil, &Group{}, &Path{}, &Image{}, &Glyph{}),
		"path":            group(nil, &Path{Fill: red, Stroke: &Stroke{Paint: red.Paint, Opacity: 1}}),
		"faded path":      group(func(g *Group) { g.Opacity = .5 }, &Path{Fill: red}, &Path{Stroke: &Stroke{}}),
		"paint":           group(nil, &Path{Data: box(9).Data, Fill: &Fill{Opacity: 1}, Stroke: &Stroke{Opacity: 1, StrokeStyle: gfx.StrokeStyle{Width: 1}}}),
		"pattern":         group(nil, &Path{Data: box(9).Data, Fill: &Fill{Opacity: 1, Paint: &Pattern{Transform: gfx.Identity, Rect: gfx.Rect{W: 2, H: 2}}}}),
		"clip":            group(func(g *Group) { g.ClipPath = &ClipPath{Transform: gfx.Identity} }, box(9)),
		"clip of nothing": group(func(g *Group) { g.ClipPath = &ClipPath{Transform: gfx.Identity, Root: group(nil, &Path{Fill: red})} }, box(9)),
		"mask":            group(func(g *Group) { g.Mask = &Mask{Rect: gfx.Rect{W: 10, H: 10}} }, box(9)),
		"image":           group(nil, &Image{View: gfx.Rect{W: 10, H: 10}}, &Image{View: gfx.Rect{W: 10, H: 10}, SVG: &Document{Width: 1, Height: 1}}),
		"glyph":           group(nil, &Glyph{Opacity: 1, Transform: gfx.Identity}),
		"filter":          group(func(g *Group) { g.Filters = []*Filter{{}} }, box(9)),
		"image op":        group(filter(fg.Node{Op: fg.Image{}, Subregion: gfx.Rect{W: 10, H: 10}}), box(9)),
	} {
		for _, p := range (&Document{Width: 10, Height: 10, Root: root}).Rasterize(10, 10).Pix {
			if p != 0 {
				t.Errorf("%s: something is drawn", name)
				break
			}
		}
	}
}

const twoImages = `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10"><image width="10" height="10" href="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="/><image x="10" width="10" height="10" href="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="/></svg>`

// A picture that a program gives an Image is drawn there and nowhere else.
func TestTreeNewRaster(t *testing.T) {
	green := image.NewRGBA(image.Rect(0, 0, 1, 1))
	green.Set(0, 0, color.RGBA{0, 255, 0, 255})
	for change := range 2 {
		doc, err := ParseString(twoImages, nil)
		if err != nil {
			t.Fatal(err)
		}
		var images []*Image
		var walk func(g *Group)
		walk = func(g *Group) {
			for _, n := range g.Children {
				switch n := n.(type) {
				case *Group:
					walk(n)
				case *Image:
					images = append(images, n)
				}
			}
		}
		walk(doc.Root)
		before := doc.Rasterize(20, 10)
		images[change].Raster = green
		after := doc.Rasterize(20, 10)
		for i := range 2 {
			want := before.At(5+10*i, 5)
			if i == change {
				want = color.RGBA{0, 255, 0, 255}
			}
			if got := after.At(5+10*i, 5); got != want {
				t.Errorf("image %d after a change of %d: %v, want %v", i, change, got, want)
			}
		}
	}
}

// The nodes of a filter can be taken out, moved and added.
func TestTreeNewGraph(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect id="r" width="10" height="10" fill="red"/>
<filter id="f" x="0" y="0" width="1" height="1"><feFlood flood-color="blue"/><feImage href="#r"/></filter><rect width="10" height="10" filter="url(#f)"/></svg>`
	for name, c := range map[string]struct {
		change func(*fg.Graph)
		want   color.RGBA
	}{
		"as it is":  {func(*fg.Graph) {}, color.RGBA{255, 0, 0, 255}},
		"taken out": {func(g *fg.Graph) { g.Nodes = g.Nodes[:1] }, color.RGBA{0, 0, 255, 255}},
		"swapped":   {func(g *fg.Graph) { g.Nodes[0], g.Nodes[1] = g.Nodes[1], g.Nodes[0] }, color.RGBA{0, 0, 255, 255}},
		"own op": {func(g *fg.Graph) {
			g.Nodes[1].Op = fg.Image{Draw: func(cv gfx.Canvas) { cv.Clear(gfx.RGB(0, 255, 0)) }, Content: &Group{}}
		}, color.RGBA{0, 255, 0, 255}},
		"moved": {func(g *fg.Graph) { g.Nodes = append([]fg.Node{g.Nodes[0]}, g.Nodes...) }, color.RGBA{255, 0, 0, 255}},
	} {
		doc, err := ParseString(src, nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		var walk func(g *Group)
		walk = func(g *Group) {
			for _, f := range g.Filters {
				c.change(f.Graph)
				found = true
			}
			for _, n := range g.Children {
				if g, ok := n.(*Group); ok {
					walk(g)
				}
			}
		}
		walk(doc.Root)
		if got := doc.Rasterize(10, 10).At(5, 5); !found || got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// The canvas's opacity and blend mode are the caller's, for SaveLayer.
func TestRenderCanvasState(t *testing.T) {
	for name, body := range map[string]string{
		"rect":    `<rect width="10" height="10"/>`,
		"group":   `<g opacity=".999"><rect width="10" height="10"/><rect width="5" height="5"/></g>`,
		"mask":    `<mask id="m"><rect width="10" height="10" fill="#fff"/></mask><rect width="10" height="10" mask="url(#m)"/>`,
		"filter":  `<filter id="f"><feOffset/></filter><rect width="10" height="10" filter="url(#f)"/>`,
		"pattern": `<pattern id="p" width="1" height="1"><rect width="10" height="10"/></pattern><rect width="10" height="10" fill="url(#p)"/>`,
		"image":   `<image width="10" height="10" href="data:image/svg+xml,&lt;svg xmlns='http://www.w3.org/2000/svg'>&lt;rect width='10' height='10'/>&lt;/svg>"/>`,
	} {
		doc, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10">`+body+`</svg>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		s := gfx.NewSurface(10, 10)
		s.SetAlpha(.5)
		s.SetBlendMode(gfx.DstIn)
		doc.Render(s)
		if a := s.At(5, 5).(color.RGBA).A; a < 250 {
			t.Errorf("%s: alpha %d with the canvas's opacity at half", name, a)
		}
		s = gfx.NewSurface(10, 10)
		s.SaveLayer(.5, gfx.SrcOver)
		doc.Render(s)
		s.Restore()
		if a := s.At(5, 5).(color.RGBA).A; a < 126 || a > 129 {
			t.Errorf("%s: alpha %d in a layer of half the opacity", name, a)
		}
	}
}

func TestParseCutOff(t *testing.T) {
	doc, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/><circle r=`, nil)
	if err != nil || doc.Rasterize(10, 10).At(5, 5) != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("a cut off document isn't drawn up to there: %v", err)
	}
	if e, err := ParseElement(strings.NewReader("<html/>")); err != nil || e.Name != "html" {
		t.Error(e, err)
	}
	if _, err := ParseString("<html/>", nil); err != ErrNotSVG {
		t.Error(err)
	}
}
