package filtergraph

import (
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

func (DiffuseLighting) arity() int  { return 1 }
func (SpecularLighting) arity() int { return 1 }

func (op DiffuseLighting) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	return c.light(n, op.SurfaceScale, op.Color, op.Light, func(nx, ny, nz, lx, ly, lz float64) (float64, bool) {
		return op.Diffuse * (nx*lx + ny*ly + nz*lz), false
	})
}

func (op SpecularLighting) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	exp := op.Exponent
	if math.IsNaN(exp) {
		exp = 1
	}
	return c.light(n, op.SurfaceScale, op.Color, op.Light, func(nx, ny, nz, lx, ly, lz float64) (float64, bool) {
		// The halfway vector between the light and the eye (0, 0, 1).
		hx, hy, hz := lx, ly, lz+1
		l := math.Sqrt(hx*hx + hy*hy + hz*hz)
		if l == 0 {
			return 0, true
		}
		d := (nx*hx + ny*hy + nz*hz) / l
		return op.Specular * math.Pow(math.Max(d, 0), exp), true
	})
}

// light runs a lighting primitive: shade returns the factor applied to
// the light colour for a unit normal and a unit vector towards the
// light, and whether the result's alpha is the largest channel
// (specular) rather than opaque (diffuse).
func (c *evalCtx) light(n *nodeCtx, surfaceScale float64, col gfx.Color, lt Light, shade func(nx, ny, nz, lx, ly, lz float64) (float64, bool)) (*buffer, error) {
	// Lights given as pointers work like values.
	switch l := lt.(type) {
	case *DistantLight:
		lt = nil
		if l != nil {
			lt = *l
		}
	case *PointLight:
		lt = nil
		if l != nil {
			lt = *l
		}
	case *SpotLight:
		lt = nil
		if l != nil {
			lt = *l
		}
	}
	return c.unary(n, 130, func(in, out *buffer) {
		if lt == nil || math.IsNaN(surfaceScale) || math.IsInf(surfaceScale, 0) {
			return
		}
		lc := colorIn(col, n.node.LinearRGB)
		lr, lg, lb := float64(lc.R), float64(lc.G), float64(lc.B)
		xf := c.xf
		zs := math.Sqrt(c.sx * c.sy)
		// Light positions in region-local pixels.
		var dl [3]float64
		var pos, at [3]float64
		var spotExp, cosCone float64
		hasCone := false
		switch l := lt.(type) {
		case DistantLight:
			az, el := l.Azimuth*math.Pi/180, l.Elevation*math.Pi/180
			dl = [3]float64{math.Cos(az) * math.Cos(el), math.Sin(az) * math.Cos(el), math.Sin(el)}
		case PointLight:
			pos = [3]float64{xf.A*l.X + xf.E, xf.D*l.Y + xf.F, l.Z * zs}
		case SpotLight:
			pos = [3]float64{xf.A*l.X + xf.E, xf.D*l.Y + xf.F, l.Z * zs}
			at = [3]float64{xf.A*l.AtX + xf.E, xf.D*l.AtY + xf.F, l.AtZ * zs}
			spotExp = l.Exponent
			if !math.IsNaN(l.Cone) {
				hasCone = true
				cosCone = math.Cos(math.Abs(l.Cone) * math.Pi / 180)
			}
		default:
			return
		}
		var s [3]float64
		if _, ok := lt.(SpotLight); ok {
			s = [3]float64{at[0] - pos[0], at[1] - pos[1], at[2] - pos[2]}
			if l := math.Sqrt(s[0]*s[0] + s[1]*s[1] + s[2]*s[2]); l > 0 {
				s = [3]float64{s[0] / l, s[1] / l, s[2] / l}
			}
		}
		w, h := c.w, c.h
		alpha := func(x, y int) float64 { return float64(in.pix[(y*w+x)*4+3]) / 255 }
		for y := n.sub.Min.Y; y < n.sub.Max.Y; y++ {
			for x := n.sub.Min.X; x < n.sub.Max.X; x++ {
				nx, ny := surfaceNormal(alpha, x, y, w, h)
				nx, ny = -surfaceScale*nx, -surfaceScale*ny
				nl := math.Sqrt(nx*nx + ny*ny + 1)
				nx, ny, nz := nx/nl, ny/nl, 1/nl
				l := dl
				if _, ok := lt.(DistantLight); !ok {
					z := surfaceScale * alpha(x, y)
					l = [3]float64{pos[0] - float64(x), pos[1] - float64(y), pos[2] - z}
					if ll := math.Sqrt(l[0]*l[0] + l[1]*l[1] + l[2]*l[2]); ll > 0 {
						l = [3]float64{l[0] / ll, l[1] / ll, l[2] / ll}
					}
				}
				r, g, b := lr, lg, lb
				if _, ok := lt.(SpotLight); ok {
					minusLS := -(l[0]*s[0] + l[1]*s[1] + l[2]*s[2])
					if minusLS <= 0 || (hasCone && minusLS < cosCone) {
						r, g, b = 0, 0, 0
					} else {
						f := math.Pow(minusLS, spotExp)
						r, g, b = r*f, g*f, b*f
					}
				}
				k, spec := shade(nx, ny, nz, l[0], l[1], l[2])
				o := out.pix[(y*w+x)*4 : (y*w+x)*4+4]
				cr, cg, cb := clamp255(k*r), clamp255(k*g), clamp255(k*b)
				if spec {
					a := max(cr, cg, cb)
					o[0], o[1], o[2], o[3] = cb, cg, cr, a
				} else {
					o[0], o[1], o[2], o[3] = cb, cg, cr, 255
				}
			}
		}
	})
}

// surfaceNormal returns the x and y components of the surface normal
// at (x, y) before scaling by -surfaceScale, with the Sobel kernels of
// the spec, which drop the rows and columns that fall outside the image
// at its edges and corners.
func surfaceNormal(a func(x, y int) float64, x, y, w, h int) (float64, float64) {
	if w < 2 || h < 2 {
		return 0, 0
	}
	// Columns (or rows) differenced, and the weights across them.
	x0, x1 := max(x-1, 0), min(x+1, w-1)
	y0, y1 := max(y-1, 0), min(y+1, h-1)
	var gx, gy, wx, wy float64
	for yy := y0; yy <= y1; yy++ {
		wt := 1.0
		if yy == y {
			wt = 2
		}
		gx += wt * (a(x1, yy) - a(x0, yy))
		wx += wt
	}
	for xx := x0; xx <= x1; xx++ {
		wt := 1.0
		if xx == x {
			wt = 2
		}
		gy += wt * (a(xx, y1) - a(xx, y0))
		wy += wt
	}
	return gx * 2 / (float64(x1-x0) * wx), gy * 2 / (float64(y1-y0) * wy)
}
