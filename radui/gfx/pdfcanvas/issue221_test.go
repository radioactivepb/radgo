package pdfcanvas

import (
	"bytes"
	"regexp"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
)

// The ID is random. If all of it can be printed, it is written as (text).
var issue221ID = regexp.MustCompile(`(?s)/ID \[.*?\]/Info`)

func issue221PDF(alpha float64, layer bool, draw func(c *Canvas)) []byte {
	var buf bytes.Buffer
	// One date for all, or two that are compared may differ by a second.
	w := pdf.NewWriter(&buf, &pdf.WriterOptions{NoCompress: true, Info: pdf.Info{Created: time.Unix(1e9, 0)}})
	c := NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil)
	if layer {
		c.SaveLayer(alpha, gfx.SrcOver)
	} else {
		c.SetAlpha(alpha)
	}
	draw(c)
	if layer {
		c.Restore()
	}
	w.Close()
	return issue221ID.ReplaceAll(buf.Bytes(), nil)
}

// SetAlpha and SaveLayer dim rasterized drawing (gradients, shadows,
// glyph bitmaps) as they do solid fills (#221).
func TestIssue221AlphaRasterized(t *testing.T) {
	lg := &gfx.LinearGradient{Start: gfx.Point{X: 0}, End: gfx.Point{X: 200}, Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGB(255, 0, 0)}, {Offset: 1, Color: gfx.RGB(0, 0, 255)}}}
	m := &gfx.Mask{W: 4, H: 4, Stride: 4, Pix: bytes.Repeat([]byte{255}, 16)}
	cases := map[string]func(c *Canvas){
		"solid fill":    func(c *Canvas) { c.FillRect(gfx.Rect{W: 200, H: 40}, gfx.RGB(255, 0, 0)) },
		"gradient fill": func(c *Canvas) { c.FillRect(gfx.Rect{W: 200, H: 40}, lg) },
		"shadow": func(c *Canvas) {
			c.DrawShadow(new(gfx.Path).Rect(gfx.Rect{W: 50, H: 20}), gfx.Point{X: 2, Y: 2}, 4, gfx.RGB(0, 0, 0))
		},
		"mask": func(c *Canvas) { c.DrawMask(m, 10, 10, gfx.RGB(0, 0, 0)) },
	}
	for name, draw := range cases {
		for _, layer := range []bool{false, true} {
			if bytes.Equal(issue221PDF(1, layer, draw), issue221PDF(0.2, layer, draw)) {
				t.Errorf("%s (layer %v): alpha 0.2 writes the same PDF as alpha 1", name, layer)
			}
		}
	}
}
