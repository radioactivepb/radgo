package ocr

import (
	"encoding/binary"
	"fmt"
	"math"
)

// modelData is the trained character model in the format that
// tools/train/train.py writes (see its doc string). No model has been
// trained and checked in yet, so it is empty and NewBuiltin returns
// ErrModel. When a model is added it will be embedded here with
// go:embed.
var modelData []byte

const netIn = 32 // input is netIn x netIn

// maxClasses bounds the class count a model may declare.
const maxClasses = 1 << 16

// net is the character classifier: three 3x3 convolutions with ReLU and
// 2x2 max pooling, then two fully connected layers. Immutable after
// loading, so safe for concurrent use.
type net struct {
	chars                        []rune // class i < len(chars) is chars[i]; the last class rejects
	classes                      int
	c1w, c1b, c2w, c2b, c3w, c3b []float32
	f1w, f1b, f2w, f2b           []float32
}

func loadNet(b []byte) (*net, error) {
	if len(b) < 16 || string(b[:4]) != "ROCR" || binary.LittleEndian.Uint32(b[4:]) != 1 {
		return nil, fmt.Errorf("%w: header", ErrModel)
	}
	// Compare as uint32 first: on 32-bit systems int(uint32) can be
	// negative and 16+cl can wrap.
	classes, cl32 := binary.LittleEndian.Uint32(b[8:]), binary.LittleEndian.Uint32(b[12:])
	if uint64(cl32) > uint64(len(b)-16) || classes > maxClasses {
		return nil, fmt.Errorf("%w: charset", ErrModel)
	}
	n := &net{classes: int(classes)}
	cl := int(cl32)
	n.chars = []rune(string(b[16 : 16+cl]))
	if len(n.chars)+1 != n.classes {
		return nil, fmt.Errorf("%w: class count", ErrModel)
	}
	b = b[16+cl:]
	take := func(k int) []float32 {
		if len(b) < 4*k {
			b = nil
			return nil
		}
		v := make([]float32, k)
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
		b = b[4*k:]
		return v
	}
	n.c1w, n.c1b = take(16*1*9), take(16)
	n.c2w, n.c2b = take(32*16*9), take(32)
	n.c3w, n.c3b = take(64*32*9), take(64)
	n.f1w, n.f1b = take(128*1024), take(128)
	n.f2w, n.f2b = take(n.classes*128), take(n.classes)
	if n.f2b == nil || len(b) != 0 {
		return nil, fmt.Errorf("%w: size", ErrModel)
	}
	return n, nil
}

// conv3 is a 3x3 convolution with zero padding, then ReLU and 2x2 max
// pooling. in is [cin][s][s]; the result is [cout][s/2][s/2].
func conv3(in []float32, cin, s int, w, bias []float32, cout int, tmp []float32) []float32 {
	out := tmp[:cout*s*s]
	for o := 0; o < cout; o++ {
		plane := out[o*s*s : (o+1)*s*s]
		for i := range plane {
			plane[i] = bias[o]
		}
		for c := 0; c < cin; c++ {
			src := in[c*s*s : (c+1)*s*s]
			k := w[(o*cin+c)*9 : (o*cin+c)*9+9]
			for y := 0; y < s; y++ {
				for dy := -1; dy <= 1; dy++ {
					yy := y + dy
					if yy < 0 || yy >= s {
						continue
					}
					srow := src[yy*s : yy*s+s]
					drow := plane[y*s : y*s+s]
					k0, k1, k2 := k[(dy+1)*3], k[(dy+1)*3+1], k[(dy+1)*3+2]
					drow[0] += k1*srow[0] + k2*srow[1]
					for x := 1; x < s-1; x++ {
						drow[x] += k0*srow[x-1] + k1*srow[x] + k2*srow[x+1]
					}
					drow[s-1] += k0*srow[s-2] + k1*srow[s-1]
				}
			}
		}
	}
	h := s / 2
	pooled := make([]float32, cout*h*h)
	for o := 0; o < cout; o++ {
		p := out[o*s*s:]
		for y := 0; y < h; y++ {
			for x := 0; x < h; x++ {
				m := max(p[2*y*s+2*x], p[2*y*s+2*x+1], p[(2*y+1)*s+2*x], p[(2*y+1)*s+2*x+1])
				if m < 0 {
					m = 0
				}
				pooled[o*h*h+y*h+x] = m
			}
		}
	}
	return pooled
}

// forward returns class probabilities for a netIn x netIn input with
// ink = 1.
func (n *net) forward(x []float32) []float32 {
	tmp := make([]float32, 32*netIn*netIn)
	a := conv3(x, 1, netIn, n.c1w, n.c1b, 16, tmp)
	a = conv3(a, 16, netIn/2, n.c2w, n.c2b, 32, tmp)
	a = conv3(a, 32, netIn/4, n.c3w, n.c3b, 64, tmp)
	h := make([]float32, 128)
	for i := range h {
		s := n.f1b[i]
		w := n.f1w[i*1024 : i*1024+1024]
		for j, v := range a {
			s += w[j] * v
		}
		if s < 0 {
			s = 0
		}
		h[i] = s
	}
	out := make([]float32, n.classes)
	m := float32(math.Inf(-1))
	for i := range out {
		s := n.f2b[i]
		w := n.f2w[i*128 : i*128+128]
		for j, v := range h {
			s += w[j] * v
		}
		out[i] = s
		m = max(m, s)
	}
	var sum float32
	for i := range out {
		out[i] = float32(math.Exp(float64(out[i] - m)))
		sum += out[i]
	}
	for i := range out {
		out[i] /= sum
	}
	return out
}
