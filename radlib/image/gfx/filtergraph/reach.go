package filtergraph

import (
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Reach returns how far, in pixels along each axis under the scale of
// t, a pixel of SourceGraphic can affect the result: the largest sum of
// offsets, three standard deviations of each blur, radii and
// displacements on the way from the source to the last node. A caller
// that shows only part of the result needs the source that far around
// it. It is infinite with a Tile or EdgeWrap, which can bring a pixel in
// from anywhere, and never negative. Experimental: new in 0.3.
func (g *Graph) Reach(t gfx.Affine) (x, y float64) {
	// far holds the reach of each node's result.
	far := make([][2]float64, len(g.Nodes))
	for i := range g.Nodes {
		n := &g.Nodes[i]
		var f [2]float64
		for _, in := range n.inputs() {
			if j := resolve(g.Nodes, i, in); j >= 0 {
				f[0], f[1] = max(f[0], far[j][0]), max(f[1], far[j][1])
			}
		}
		if op, ok := n.Op.(interface {
			reach(sx, sy float64) (x, y float64)
		}); ok {
			dx, dy := op.reach(math.Abs(t.A), math.Abs(t.D))
			f[0] += finiteReach(dx)
			f[1] += finiteReach(dy)
		}
		far[i] = f
	}
	if len(far) == 0 {
		return 0, 0
	}
	f := far[len(far)-1]
	return f[0], f[1]
}

// finiteReach is d, or 0 for what an op ignores.
func finiteReach(d float64) float64 {
	if !(d > 0) {
		return 0
	}
	return d
}

// blurReach is how far a blur of s pixels spreads.
func blurReach(s float64) float64 {
	if !(s > 0) {
		return 0
	}
	return math.Ceil(3*s) + 1
}

// wrapReach is the reach along an axis that EdgeWrap wraps around, when
// the op spreads along it at all.
func wrapReach(spreads bool) float64 {
	if spreads {
		return math.Inf(1)
	}
	return 0
}

func (op GaussianBlur) reach(sx, sy float64) (float64, float64) {
	if op.Edge == EdgeWrap {
		return wrapReach(op.StdDevX > 0), wrapReach(op.StdDevY > 0)
	}
	return blurReach(op.StdDevX * sx), blurReach(op.StdDevY * sy)
}

func (op Offset) reach(sx, sy float64) (float64, float64) {
	return math.Abs(op.DX*sx) + 1, math.Abs(op.DY*sy) + 1
}

func (op DropShadow) reach(sx, sy float64) (float64, float64) {
	return blurReach(op.StdDevX*sx) + math.Abs(op.DX*sx) + 1, blurReach(op.StdDevY*sy) + math.Abs(op.DY*sy) + 1
}

func (Tile) reach(sx, sy float64) (float64, float64) { return math.Inf(1), math.Inf(1) }

func (op Morphology) reach(sx, sy float64) (float64, float64) {
	if !(op.RadiusX > 0 && op.RadiusY > 0) {
		return 0, 0
	}
	return op.RadiusX*sx + 1, op.RadiusY*sy + 1
}

func (op DisplacementMap) reach(sx, sy float64) (float64, float64) {
	d := math.Abs(op.Scale) / 2
	return d*sx + 1, d*sy + 1
}

func (op ConvolveMatrix) reach(sx, sy float64) (float64, float64) {
	if !op.valid() {
		return 0, 0
	}
	if op.Edge == EdgeWrap {
		return wrapReach(op.OrderX > 1), wrapReach(op.OrderY > 1)
	}
	return float64(op.OrderX), float64(op.OrderY)
}

func (DiffuseLighting) reach(sx, sy float64) (float64, float64)  { return 1, 1 }
func (SpecularLighting) reach(sx, sy float64) (float64, float64) { return 1, 1 }
