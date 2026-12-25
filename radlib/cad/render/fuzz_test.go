package render

import (
	"encoding/binary"
	"io"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// FuzzDraw makes entities of any numbers and draws them in views of several
// sizes. It must neither panic nor fail.
func FuzzDraw(f *testing.F) {
	put := func(kind byte, vs ...float64) (b []byte) {
		b = append(b, kind)
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
		}
		return b
	}
	for k := range byte(8) {
		f.Add(put(k, 1, 2, 30, 4, 0.5, 60, 7, 8), 1.0)
		f.Add(put(k|8, 1e9, 2, -3e9, 4, 1, 2, 7e3, 8), 1e-7)
		f.Add(put(k|16, math.NaN(), math.Inf(1), 1e300, 4, 1, 5e-324, 7e3, 8), 1e30)
	}
	f.Fuzz(func(t *testing.T, b []byte, scale float64) {
		d := &drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{3, -2, 0, -2}}}}
		for len(b) >= 1+8*8 && len(d.Entities) < 64 {
			k := b[0]
			var v [8]float64
			for i := range v {
				v[i] = math.Float64frombits(binary.LittleEndian.Uint64(b[1+8*i:]))
			}
			b = b[1+8*8:]
			st := drawing.Style{}
			if k&8 != 0 {
				st.Linetype = "D"
			}
			if k&16 != 0 {
				st.LineWidth = v[7]
			}
			p, q, r := pt{X: v[0], Y: v[1]}, pt{X: v[2], Y: v[3]}, pt{X: v[4], Y: v[5]}
			vs := []drawing.Vertex{{P: p, Bulge: v[6]}, {P: q, Bulge: v[7]}, {P: r}}
			var e drawing.Entity
			switch k & 7 {
			case 0:
				e = &drawing.Line{Style: st, P1: p, P2: q}
			case 1:
				e = &drawing.Circle{Style: st, Center: p, Radius: v[2]}
			case 2:
				e = &drawing.Arc{Style: st, Center: p, Radius: v[2], StartAngle: v[3], EndAngle: v[4]}
			case 3:
				e = &drawing.Ellipse{Style: st, Center: p, MajorAxis: q, Ratio: v[4], StartParam: v[5], EndParam: v[6]}
			case 4:
				e = &drawing.Polyline{Style: st, Vertices: vs, Closed: k&32 != 0}
			case 5:
				e = &drawing.Spline{Style: st, Degree: 2, ControlPoints: []pt{p, q, r, p}, Knots: []float64{0, 0, 0, v[6], 9, 9, 9}}
			case 6:
				e = &drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{vs, {{P: p, Bulge: 1}, {P: r, Bulge: v[7]}}}}
			case 7:
				e = &drawing.Text{Style: st, Insert: p, Align: q, Height: v[4], Rotation: v[5], WidthScale: v[6], Oblique: v[7], HAlign: drawing.HAlign(k >> 5), Value: "Ab|ש"}
			}
			d.Entities = append(d.Entities, e)
		}
		if _, err := Image(bg, d, &Options{Width: 64, Fonts: strokeOnly}); err != nil {
			t.Fatal(err)
		}
		v := View{Width: 50, Height: 40, Scale: scale}
		if v.check() != nil {
			return
		}
		if _, err := Image(bg, d, &Options{View: v, Fonts: strokeOnly}); err != nil {
			t.Fatal(err)
		}
		if err := WriteSVG(bg, io.Discard, d, &Options{View: v, Fonts: strokeOnly}); err != nil {
			t.Fatal(err)
		}
	})
}
