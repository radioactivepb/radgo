package filtergraph

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Lighting is worked out in user space, so the same point has the same
// colour however large the picture is drawn (#173).
func TestLightingScale(t *testing.T) {
	// A surface whose height rises across x, 1/16 of surfaceScale per
	// user unit, and one that is flat at surfaceScale.
	ramp := func(x float64) float64 { return x / 16 }
	flat := func(float64) float64 { return 1 }
	white := gfx.RGB(255, 255, 255)
	// The point looked at, in user units.
	const px0, py0 = 8.5, 8.5
	// unit is n.l for vectors of any length.
	unit := func(n, l [3]float64) float64 {
		return (n[0]*l[0] + n[1]*l[1] + n[2]*l[2]) /
			math.Sqrt((n[0]*n[0]+n[1]*n[1]+n[2]*n[2])*(l[0]*l[0]+l[1]*l[1]+l[2]*l[2]))
	}
	// The spec's Sobel kernel with its factor of 1/4 gives twice the
	// slope, over one user unit at scale 1.
	const ss = 4.0
	rampN := [3]float64{-2 * ss / 16, 0, 1}
	z := ss * ramp(px0) // height of the ramp at the point
	point := PointLight{X: 2, Y: 3, Z: 16}
	spot := SpotLight{X: 2, Y: 3, Z: 16, AtX: 12, AtY: 10, Exponent: 3, Cone: math.NaN()}
	toSpot := [3]float64{point.X - px0, point.Y - py0, point.Z - z}
	for _, tt := range []struct {
		name   string
		height func(float64) float64
		op     Op
		want   float64 // of 255
	}{
		{"distant", ramp, DiffuseLighting{SurfaceScale: ss, Diffuse: 1, Color: white, Light: DistantLight{Azimuth: 30, Elevation: 40}},
			unit(rampN, [3]float64{math.Cos(math.Pi/6) * math.Cos(2*math.Pi/9), math.Sin(math.Pi/6) * math.Cos(2*math.Pi/9), math.Sin(2 * math.Pi / 9)})},
		{"point", flat, DiffuseLighting{SurfaceScale: 8, Diffuse: 1, Color: white, Light: point},
			unit([3]float64{0, 0, 1}, [3]float64{point.X - px0, point.Y - py0, point.Z - 8})},
		{"point on a slope", ramp, DiffuseLighting{SurfaceScale: ss, Diffuse: 1, Color: white, Light: point},
			unit(rampN, toSpot)},
		{"spot", ramp, DiffuseLighting{SurfaceScale: ss, Diffuse: 1, Color: white, Light: spot},
			unit(rampN, toSpot) * math.Pow(unit([3]float64{-toSpot[0], -toSpot[1], -toSpot[2]}, [3]float64{spot.AtX - spot.X, spot.AtY - spot.Y, -spot.Z}), 3)},
		{"specular", ramp, SpecularLighting{SurfaceScale: ss, Specular: 1, Exponent: 4, Color: white, Light: point},
			math.Pow(unit(rampN, [3]float64{toSpot[0], toSpot[1], toSpot[2] + math.Sqrt(toSpot[0]*toSpot[0]+toSpot[1]*toSpot[1]+toSpot[2]*toSpot[2])}), 4)},
	} {
		for _, sc := range [][2]float64{{1, 1}, {2, 2}, {3, 3}, {3, 1}, {-2, 2}} {
			sx, sy := sc[0], sc[1]
			// The user rectangle 0,0 16x16 fills the surface.
			w, h := int(16*math.Abs(sx)), int(16*sy)
			xf := gfx.Affine{A: sx, D: sy, E: math.Max(0, -sx*16)}
			src := gfx.NewSurface(w, h)
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					ux := (float64(x) + 0.5 - xf.E) / sx
					src.Pix[y*src.Stride+x*4+3] = uint8(math.Round(255 * tt.height(ux)))
				}
			}
			g := &Graph{Region: gfx.Rect{W: 16, H: 16}, Nodes: []Node{{Op: tt.op, In: Input{Kind: SourceGraphic}}}}
			out, _, err := g.Apply(src, &Options{Transform: xf})
			if err != nil {
				t.Fatal(err)
			}
			// The mean of the pixels whose centres are nearest the
			// point, which is where their centres balance.
			cx, cy := sx*px0+xf.E-0.5, sy*py0-0.5
			var sum, n float64
			for y := int(math.Floor(cy)); y <= int(math.Ceil(cy)); y++ {
				for x := int(math.Floor(cx)); x <= int(math.Ceil(cx)); x++ {
					sum += float64(out.Pix[y*out.Stride+x*4+2])
					n++
				}
			}
			if got := sum / n; math.Abs(got-255*tt.want) > 4 {
				t.Errorf("%s at scale %v,%v: %.1f, want %.1f", tt.name, sx, sy, got, 255*tt.want)
			}
		}
	}
}
