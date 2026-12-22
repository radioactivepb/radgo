package filtergraph

import (
	"errors"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// byteReader hands out fuzz bytes as small numbers.
type byteReader struct {
	b []byte
	i int
}

func (r *byteReader) u8() uint8 {
	if r.i >= len(r.b) {
		return 0
	}
	r.i++
	return r.b[r.i-1]
}

// f returns a float in about [-32, 32], or a special value.
func (r *byteReader) f() float64 {
	v := r.u8()
	switch v {
	case 255:
		return math.NaN()
	case 254:
		return math.Inf(1)
	case 253:
		return -1e12
	case 252:
		return 1e12
	}
	return float64(int(v)-128) / 4
}

func (r *byteReader) input() Input {
	return Input{Kind: InputKind(r.u8() % 5), Name: string(rune('a' + r.u8()%3))}
}

func (r *byteReader) rect() gfx.Rect {
	if r.u8()%2 == 0 {
		return unset
	}
	return gfx.Rect{X: r.f(), Y: r.f(), W: r.f(), H: r.f()}
}

// fuzzOps builds the ops of this package from bytes; ops added later
// append to it.
var fuzzOps = []func(r *byteReader) Op{
	func(r *byteReader) Op {
		return GaussianBlur{StdDevX: r.f(), StdDevY: r.f(), Edge: EdgeMode(r.u8() % 3)}
	},
	func(r *byteReader) Op { return Offset{DX: r.f(), DY: r.f()} },
	func(r *byteReader) Op { return Flood{Color: gfx.RGBA(r.u8(), r.u8(), r.u8(), r.u8())} },
	func(r *byteReader) Op {
		return Composite{Operator: CompositeOp(r.u8() % 8), K1: r.f(), K2: r.f(), K3: r.f(), K4: r.f()}
	},
	func(r *byteReader) Op { return Merge{Inputs: []Input{r.input(), r.input(), r.input()}} },
	func(r *byteReader) Op { return Blend{Mode: gfx.BlendMode(r.u8() % 30)} },
	func(r *byteReader) Op {
		var m ColorMatrix
		for i := range m.Matrix {
			m.Matrix[i] = r.f()
		}
		return m
	},
	func(r *byteReader) Op {
		tr := func() Transfer {
			return Transfer{Type: TransferType(r.u8() % 6), Table: []float64{r.f(), r.f()}[:r.u8()%3], Slope: r.f(), Intercept: r.f(), Amplitude: r.f(), Exponent: r.f(), Offset: r.f()}
		}
		return ComponentTransfer{R: tr(), G: tr(), B: tr(), A: tr()}
	},
	func(r *byteReader) Op {
		return DropShadow{DX: r.f(), DY: r.f(), StdDevX: r.f(), StdDevY: r.f(), Color: gfx.RGBA(r.u8(), 0, 0, r.u8())}
	},
	func(r *byteReader) Op {
		x := r.f()
		return Image{Draw: func(cv gfx.Canvas) { cv.FillRect(gfx.Rect{X: x, Y: x, W: 4, H: 4}, gfx.RGB(1, 2, 3)) }}
	},
	func(r *byteReader) Op { return Tile{} },
}

func FuzzApply(f *testing.F) {
	f.Add([]byte{0, 0, 3, 1, 0, 5, 5, 2, 0, 1, 1, 1, 8, 9, 10, 11, 12, 13})
	f.Add([]byte{20, 7, 1, 252, 252, 0, 3, 0, 1, 0, 4, 1, 2, 3, 4})
	f.Fuzz(func(t *testing.T, b []byte) {
		r := &byteReader{b: b}
		g := &Graph{Region: gfx.Rect{X: r.f(), Y: r.f(), W: float64(r.u8() % 48), H: float64(r.u8() % 48)}}
		n := int(r.u8()%8) + 1
		for i := 0; i < n; i++ {
			op := fuzzOps[int(r.u8())%len(fuzzOps)](r)
			g.Nodes = append(g.Nodes, Node{Op: op, In: r.input(), In2: r.input(), Result: string(rune('a' + r.u8()%3)), Subregion: r.rect(), LinearRGB: r.u8()%2 == 0})
		}
		src := gfx.NewSurface(32, 32)
		src.FillRect(gfx.Rect{X: 4, Y: 4, W: 20, H: 12}, gfx.RGBA(200, 100, 50, 180))
		scale := float64(r.u8()%4) + 0.5
		out, at, err := g.Apply(src, &Options{Transform: gfx.Affine{A: scale, D: scale, E: r.f(), F: r.f()}, MaxWork: 1 << 22, MaxPixels: 1 << 14})
		if err != nil {
			if !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrInvalid) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if out == nil {
			return
		}
		_ = at
		for i := 0; i+3 < len(out.Pix); i += 4 {
			a := out.Pix[i+3]
			if out.Pix[i] > a || out.Pix[i+1] > a || out.Pix[i+2] > a {
				t.Fatalf("pixel %d not premultiplied: %v", i/4, out.Pix[i:i+4])
			}
		}
	})
}
