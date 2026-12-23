package filtergraph

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// BenchmarkCosts compares the time each primitive takes with the work it
// charges, in ns per unit. Work budgets bound time only as far as this
// stays about 1 or less.
func BenchmarkCosts(b *testing.B) {
	const N = 500
	src := gfx.NewSurface(N, N)
	for i := 0; i < len(src.Pix); i += 4 {
		a := uint8(i/4*7 + 13)
		a = max(a, 1)
		src.Pix[i+3] = a
		src.Pix[i], src.Pix[i+1], src.Pix[i+2] = a/2, a/3, a/5
	}
	k := make([]float64, 1024)
	for i := range k {
		k[i] = 1
	}
	g := Transfer{Type: Gamma, Amplitude: 1, Exponent: 2}
	sg := Input{Kind: SourceGraphic}
	ops := []struct {
		name string
		op   Op
	}{
		{"blur.5", GaussianBlur{StdDevX: .5, StdDevY: .5}}, {"blur1.9", GaussianBlur{StdDevX: 1.9, StdDevY: 1.9}}, {"blur1.9x", GaussianBlur{StdDevX: 1.9}}, {"blur3x", GaussianBlur{StdDevX: 3}}, {"blur3y", GaussianBlur{StdDevY: 3}},
		{"blur10", GaussianBlur{StdDevX: 10, StdDevY: 10}}, {"blur128", GaussianBlur{StdDevX: 128, StdDevY: 128}}, {"blur129", GaussianBlur{StdDevX: 129, StdDevY: 129}}, {"blur1000", GaussianBlur{StdDevX: 1000, StdDevY: 1000}},
		{"blurwrap10", GaussianBlur{StdDevX: 10, StdDevY: 10, Edge: EdgeWrap}},
		{"offset", Offset{DX: 1}}, {"flood", Flood{Color: gfx.RGB(1, 2, 3)}}, {"over", Composite{}}, {"in", Composite{Operator: CompositeIn}}, {"xor", Composite{Operator: CompositeXor}}, {"arith", Composite{Operator: CompositeArithmetic, K1: 1, K2: 1}},
		{"merge0", Merge{}}, {"merge1", Merge{Inputs: []Input{sg}}}, {"merge5", Merge{Inputs: []Input{sg, sg, sg, sg, sg}}},
		{"blendnormal", Blend{}}, {"mult", Blend{Mode: gfx.Multiply}}, {"softlight", Blend{Mode: gfx.SoftLight}}, {"lum", Blend{Mode: gfx.Luminosity}},
		{"matrix", Saturate(.5)}, {"xfer", ComponentTransfer{R: g, G: g, B: g, A: g}}, {"shadow3", DropShadow{DX: 3, StdDevX: 3, StdDevY: 3, Color: gfx.RGBA(1, 2, 3, 100)}}, {"shadow0", DropShadow{DX: 3, Color: gfx.RGBA(1, 2, 3, 100)}},
		{"image", Image{}}, {"tile", Tile{}}, {"dilate1", Morphology{Dilate: true, RadiusX: 1, RadiusY: 1}}, {"erode30", Morphology{RadiusX: 30, RadiusY: 30}},
		{"turb1", Turbulence{BaseFreqX: .05, BaseFreqY: .05, Octaves: 1}}, {"turb8s", Turbulence{BaseFreqX: .05, BaseFreqY: .05, Octaves: 8, Stitch: true}}, {"turb0", Turbulence{BaseFreqX: .05, BaseFreqY: .05}},
		{"disp", DisplacementMap{Scale: 30, XChannel: ChannelR}}, {"conv3", ConvolveMatrix{OrderX: 3, OrderY: 3, Kernel: k[:9], Edge: EdgeWrap}}, {"conv3pa", ConvolveMatrix{OrderX: 3, OrderY: 3, Kernel: k[:9], PreserveAlpha: true}}, {"conv1", ConvolveMatrix{OrderX: 1, OrderY: 1, Kernel: k[:1], Edge: EdgeWrap}},
		{"conv15", ConvolveMatrix{OrderX: 15, OrderY: 15, Kernel: k[:225]}}, {"convbad", ConvolveMatrix{}},
		{"diffuse", DiffuseLighting{SurfaceScale: 1, Diffuse: 1, Color: gfx.RGB(255, 255, 255), Light: SpotLight{X: 5, Y: 5, Z: 50, AtX: 500, AtY: 500, Exponent: 1.5, Cone: 80}}},
		{"specular", SpecularLighting{SurfaceScale: 1, Specular: 1, Exponent: 20.5, Color: gfx.RGB(255, 255, 255), Light: SpotLight{X: 5, Y: 5, Z: 50, AtX: 500, AtY: 500, Exponent: 1.5, Cone: 80}}},
	}
	for _, o := range ops {
		for _, lin := range []bool{false, true} {
			name := o.name
			if lin {
				name += "/linear"
			}
			b.Run(name, func(b *testing.B) {
				nd := Node{Op: o.op, In: sg, In2: sg, LinearRGB: lin}
				gr := &Graph{Region: gfx.Rect{W: N, H: N}, Nodes: []Node{nd, nd, nd, nd}}
				var work int64
				for b.Loop() {
					if _, _, err := gr.Apply(src, &Options{Work: &work, MaxWork: 1 << 62}); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(work), "ns/unit")
				b.ReportMetric(float64(work)/float64(b.N)/N/N/4, "units/px")
			})
		}
	}
}
