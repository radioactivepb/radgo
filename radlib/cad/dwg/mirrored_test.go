package dwg

import (
	"bytes"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// A mirrored text keeps its flags in both formats, also by the strict Read,
// and in a DWG its start is the mirror image of the plain one's.
func TestMirroredText(t *testing.T) {
	t.Parallel()
	pt := func(x, y float64) drawing.Point { return drawing.Point{X: x, Y: y} }
	for _, ver := range append([]Version{R2000, R2004}, newerVersions...) {
		for h := drawing.AlignLeft; h <= drawing.AlignFit; h++ {
			var plain drawing.Point
			for gen := range 4 {
				e := &drawing.Text{Insert: pt(10, 20), Align: pt(60, 20), Height: 4, Value: "ends at cross", Rotation: 0,
					HAlign: h, VAlign: drawing.VAlignTop, Backwards: gen&1 != 0, UpsideDown: gen&2 != 0}
				if h == drawing.AlignLeft || h == alignAligned || h == drawing.AlignFit {
					e.VAlign = 0
				}
				d := &drawing.Drawing{Entities: []drawing.Entity{e}}
				got, err := Read(bytes.NewReader(mustWriteAs(t, d, ver)), nil)
				if err != nil {
					t.Fatal(err)
				}
				g := got.Entities[0].(*drawing.Text)
				if g.Backwards != e.Backwards || g.UpsideDown != e.UpsideDown || g.HAlign != h || g.Value != e.Value {
					t.Errorf("%v, %d, %d: %+v", ver, h, gen, g)
				}
				if gen == 0 {
					plain = g.Insert
				} else if e.VAlign != 0 {
					want := plain
					if e.Backwards {
						want.X = 2*e.Align.X - want.X
					}
					if e.UpsideDown {
						want.Y = 2*e.Align.Y - want.Y
					}
					if g.Insert.Dist(want) > 1e-9 {
						t.Errorf("%v, %d, %d: starts at %v, want %v", ver, h, gen, g.Insert, want)
					}
				}
				// The start that Read gave is kept, not worked out again.
				again, err := Read(bytes.NewReader(mustWriteAs(t, got, ver)), nil)
				if err != nil {
					t.Fatal(err)
				}
				if p := again.Entities[0].(*drawing.Text).Insert; p != g.Insert {
					t.Errorf("%v, %d, %d: starts at %v, then at %v", ver, h, gen, g.Insert, p)
				}
				var x bytes.Buffer
				if err := dxf.Write(&x, d, nil); err != nil {
					t.Fatal(err)
				}
				fromDXF, err := dxf.Read(&x, nil)
				if err != nil {
					t.Fatal(err)
				}
				if x := fromDXF.Entities[0].(*drawing.Text); x.Backwards != e.Backwards || x.UpsideDown != e.UpsideDown || math.Abs(x.Height-4) > 0 {
					t.Errorf("DXF, %d, %d: %+v", h, gen, x)
				}
			}
		}
	}
}
