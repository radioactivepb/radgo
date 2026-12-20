package pdfcanvas

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

func TestCanvas(t *testing.T) {
	fonts, err := text.SystemFonts(400)
	if err != nil || len(fonts) == 0 {
		needFont(t, "no system fonts (err %v)", err)
	}
	face := text.NewFace(14, fonts...)
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	doc := NewDocument(w)
	c := doc.NewCanvas(w.NewPage(pdf.A4), &Options{Origin: gfx.Point{X: 36, Y: 36}})
	c.Scale(c.Resolution()*0.75, c.Resolution()*0.75)
	c.FillRect(gfx.Rect{X: 0, Y: 0, W: 200, H: 40}, gfx.RGB(230, 240, 255))
	c.Stroke(new(gfx.Path).RoundRect(gfx.Rect{X: 0, Y: 0, W: 200, H: 40}, 6), gfx.StrokeStyle{Width: 1, Dash: []float64{4, 2}}, gfx.RGB(0, 90, 200))
	c.Save()
	c.ClipRect(gfx.Rect{X: 0, Y: 0, W: 120, H: 40})
	r := text.NewRenderer()
	r.DrawLayout(c, face.Layout("Hello, PDF world — café", text.Options{}), 8, 8, gfx.RGB(0, 0, 0))
	c.Restore()
	lg := &gfx.LinearGradient{Start: gfx.Point{X: 0, Y: 60}, End: gfx.Point{X: 200, Y: 60}, Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGB(255, 0, 0)}, {Offset: 1, Color: gfx.RGB(0, 0, 255)}}}
	c.FillRect(gfx.Rect{X: 0, Y: 50, W: 200, H: 20}, lg)
	img := gfx.NewSurface(10, 10)
	img.Clear(gfx.RGB(0, 200, 0))
	c.DrawImage(img, gfx.Rect{X: 210, Y: 0, W: 40, H: 40})
	c.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: 0, Y: 80, W: 50, H: 20}), gfx.Point{X: 2, Y: 2}, 4, gfx.RGBA(0, 0, 0, 80))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := rd.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	txt, err := pg.Text()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(txt, "Hello, PDF world") || !strings.Contains(txt, "café") {
		t.Errorf("page text %q", txt)
	}
}

func TestPathWalkQuad(t *testing.T) {
	p := new(gfx.Path).MoveTo(0, 0).QuadTo(10, 10, 20, 0).Close()
	var ops []gfx.PathOp
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) { ops = append(ops, op) })
	if len(ops) != 3 || ops[1] != gfx.PathQuadTo {
		t.Errorf("ops %v", ops)
	}
}
