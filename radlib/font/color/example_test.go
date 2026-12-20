package color_test

import (
	"fmt"
	stdcolor "image/color"
	"os"

	"git.radon.win/radon/radgo/radlib/font/color"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// printer is a Painter that prints the operations of a colour glyph. A
// real one draws them (radui-go's text package paints with gfx).
type printer struct{}

func (printer) PushTransform(xx, yx, xy, yy, dx, dy float32) {
	fmt.Println("transform", xx, yx, xy, yy, dx, dy)
}
func (printer) PopTransform()                       {}
func (printer) ColorGlyph(sfnt.GlyphID) bool        { return false }
func (printer) PushClipGlyph(g sfnt.GlyphID)        { fmt.Println("clip glyph", g) }
func (printer) PushClipRect(x0, y0, x1, y1 float32) { fmt.Println("clip rect", x0, y0, x1, y1) }
func (printer) PopClip()                            {}
func (printer) Color(c stdcolor.NRGBA, fg bool)     { fmt.Println("color", c) }
func (printer) FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, fg bool) {
	fmt.Println("fill glyph", g, c)
}
func (printer) Image(color.Image) bool { return false }
func (printer) LinearGradient(cl *color.ColorLine, x0, y0, x1, y1, x2, y2 float32) {
	fmt.Println("linear gradient")
}
func (printer) RadialGradient(cl *color.ColorLine, x0, y0, r0, x1, y1, r1 float32) {
	fmt.Println("radial gradient")
}
func (printer) SweepGradient(cl *color.ColorLine, cx, cy, a0, a1 float32) {
	fmt.Println("sweep gradient")
}
func (printer) PushGroup(color.CompositeMode) {}
func (printer) PopGroup(color.CompositeMode)  {}

// Paint walks a COLR glyph's paint graph (v0 layers or v1 paints) and
// calls the Painter; PaintOptions picks the palette.
func Example() {
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		panic(err)
	}
	f, err := sfnt.Parse(b)
	if err != nil {
		panic(err)
	}
	cf := color.New(f)
	v, _ := cf.HasCOLR()
	fmt.Println("COLR version", v, "palettes", cf.NumPalettes())

	cf.Paint(5, printer{}, &color.PaintOptions{Palette: 1})
	// Output:
	// COLR version 1 palettes 2
	// fill glyph 1 {51 102 153 255}
	// fill glyph 2 {204 153 102 64}
	// fill glyph 3 {0 0 0 255}
}
