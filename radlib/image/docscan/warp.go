package docscan

import (
	"image"
	"math"
)

// homographyRectToQuad returns H mapping (0,0),(w,0),(w,h),(0,h) to q.
func homographyRectToQuad(w, h float64, q [4]Point) [9]float64 {
	src := [4]Point{{0, 0}, {w, 0}, {w, h}, {0, h}}
	// Solve the 8x8 system for h11..h32 (h33 = 1).
	var A [8][9]float64
	for i := 0; i < 4; i++ {
		x, y := src[i].X, src[i].Y
		u, v := q[i].X, q[i].Y
		A[2*i] = [9]float64{x, y, 1, 0, 0, 0, -u * x, -u * y, u}
		A[2*i+1] = [9]float64{0, 0, 0, x, y, 1, -v * x, -v * y, v}
	}
	sol, ok := solve8(A)
	if !ok {
		return [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1}
	}
	return [9]float64{sol[0], sol[1], sol[2], sol[3], sol[4], sol[5], sol[6], sol[7], 1}
}

func solve8(A [8][9]float64) ([8]float64, bool) {
	var x [8]float64
	for c := 0; c < 8; c++ {
		p := c
		for r := c + 1; r < 8; r++ {
			if math.Abs(A[r][c]) > math.Abs(A[p][c]) {
				p = r
			}
		}
		if math.Abs(A[p][c]) < 1e-12 {
			return x, false
		}
		A[c], A[p] = A[p], A[c]
		for r := 0; r < 8; r++ {
			if r == c {
				continue
			}
			f := A[r][c] / A[c][c]
			for k := c; k < 9; k++ {
				A[r][k] -= f * A[c][k]
			}
		}
	}
	for i := 0; i < 8; i++ {
		x[i] = A[i][8] / A[i][i]
	}
	return x, true
}

func mulH(a, b [9]float64) [9]float64 {
	var r [9]float64
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r[i*3+j] = a[i*3]*b[j] + a[i*3+1]*b[3+j] + a[i*3+2]*b[6+j]
		}
	}
	return r
}

func scaleH(s float64) [9]float64 { return [9]float64{s, 0, 0, 0, s, 0, 0, 0, 1} }

func applyH(H [9]float64, p Point) Point {
	z := H[6]*p.X + H[7]*p.Y + H[8]
	return Point{(H[0]*p.X + H[1]*p.Y + H[2]) / z, (H[3]*p.X + H[4]*p.Y + H[5]) / z}
}

// inFront is applyH for a point that may lie where H means nothing: ok is
// false for one at infinity or beyond the horizon (behind the camera).
func inFront(H [9]float64, p Point) (q Point, ok bool) {
	q = applyH(H, p)
	return q, H[6]*p.X+H[7]*p.Y+H[8] > 0 && finite(q.X) && finite(q.Y)
}

// invertH returns the inverse of H, and false when there is none.
func invertH(H [9]float64) ([9]float64, bool) {
	a, b, c, d, e, f, g, k, i := H[0], H[1], H[2], H[3], H[4], H[5], H[6], H[7], H[8]
	A, B, C := e*i-f*k, f*g-d*i, d*k-e*g
	det := a*A + b*B + c*C
	inv := [9]float64{
		A, c*k - b*i, b*f - c*e,
		B, a*i - c*g, c*d - a*f,
		C, b*g - a*k, a*e - b*d,
	}
	for j := range inv {
		inv[j] /= det
		if !finite(inv[j]) {
			return inv, false
		}
	}
	return inv, true
}

// warp samples src through H (output pixel centre -> source position)
// with bilinear filtering; outside the source is white.
func warp(src *image.Gray, w, h int, H [9]float64) *image.Gray {
	out := image.NewGray(image.Rect(0, 0, w, h))
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	parallelRows(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			fy := float64(y) + 0.5
			for x := 0; x < w; x++ {
				fx := float64(x) + 0.5
				z := H[6]*fx + H[7]*fy + H[8]
				u := (H[0]*fx+H[1]*fy+H[2])/z - 0.5
				v := (H[3]*fx+H[4]*fy+H[5])/z - 0.5
				out.Pix[y*w+x] = bilinear(src, sw, sh, u, v)
			}
		}
	})
	return out
}

func bilinear(g *image.Gray, w, h int, u, v float64) uint8 {
	if u < -0.5 || v < -0.5 || u > float64(w)-0.5 || v > float64(h)-0.5 {
		return 255
	}
	x0, y0 := int(math.Floor(u)), int(math.Floor(v))
	fx, fy := u-float64(x0), v-float64(y0)
	at := func(x, y int) float64 {
		x = min(max(x, 0), w-1)
		y = min(max(y, 0), h-1)
		return float64(g.Pix[y*g.Stride+x])
	}
	a := at(x0, y0)*(1-fx) + at(x0+1, y0)*fx
	b := at(x0, y0+1)*(1-fx) + at(x0+1, y0+1)*fx
	return uint8(a*(1-fy) + b*fy + 0.5)
}
