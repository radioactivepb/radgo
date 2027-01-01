package mpeg4

import (
	"fmt"
	"math/rand"
	"testing"
)

// quarterSlowly is quarterSamples as the standard has it, sample by sample.
func quarterSlowly(at func(x, y int) int, w, h, qx, qy, round int) [16][16]int {
	// mirrored returns place i of a line of n+1 samples.
	mirrored := func(i, n int) int {
		if i < 0 {
			return -1 - i
		}
		if i > n {
			return 2*n + 1 - i
		}
		return i
	}
	line := func(get func(i int) int, i, n, q int) int {
		if q == 0 {
			return get(i)
		}
		sum := 0
		for k, f := range [8]int{-1, 3, -6, 20, 20, -6, 3, -1} {
			sum += f * get(mirrored(i+k-3, n))
		}
		v := max(0, min(255, (sum+16-round)>>5))
		if q != 2 {
			v = (v + get(i+q>>1) + 1 - round) >> 1
		}
		return v
	}
	var out [16][16]int
	for y := range h {
		for x := range w {
			out[y][x] = line(func(j int) int {
				return line(func(i int) int { return at(i, j) }, x, w, qx)
			}, y, h, qy)
		}
	}
	return out
}

func TestQuarterSamples(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const stride = 24
	src := make([]byte, stride*18)
	for _, size := range [][2]int{{16, 16}, {8, 8}, {16, 8}} {
		for mode := range 64 {
			for i := range src {
				if src[i] = byte(r.Intn(256)); mode&3 == 3 {
					src[i] = byte(r.Intn(2) * 255)
				}
			}
			w, h, qx, qy, down, second := size[0], size[1], mode&3, mode>>2&3, mode>>4&1, mode>>5 != 0
			s := state{coded: &coded{pictureHeader: pictureHeader{down: down != 0}}}
			dst := make([]byte, 16*16)
			r.Read(dst)
			before := append([]byte(nil), dst...)
			s.quarterSamples(dst, 16, src, stride, w, h, qx, qy, second)
			want := quarterSlowly(func(x, y int) int { return int(src[y*stride+x]) }, w, h, qx, qy, down)
			for i, got := range dst {
				x, y := i%16, i/16
				v := int(before[i])
				if x < w && y < h {
					if v = want[y][x]; second {
						v = (v + int(before[i]) + 1) >> 1
					}
				}
				if int(got) != v {
					t.Fatalf("%dx%d, quarters %d %d, down %d, second %v: %d at %d,%d, want %d", w, h, qx, qy, down, second, got, x, y, v)
				}
			}
		}
	}
}

func TestAverage(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const stride = 24
	src := make([]byte, stride*18)
	for _, size := range [][2]int{{16, 16}, {8, 8}, {16, 8}, {8, 4}} {
		for mode := range 16 {
			w, h, hx, hy, down, second := size[0], size[1], mode&1, mode>>1&1, mode>>2&1, mode>>3 != 0
			name := fmt.Sprintf("%dx%d, halves %d %d, down %d, second %v", w, h, hx, hy, down, second)
			r.Read(src)
			dst := make([]byte, 16*16)
			r.Read(dst)
			before := append([]byte(nil), dst...)
			average(dst, 16, src, stride, w, h, hx != 0, hy != 0, down != 0, second)
			for i, got := range dst {
				x, y := i%16, i/16
				v := int(before[i])
				if x < w && y < h {
					at := func(x, y int) int { return int(src[y*stride+x]) }
					switch {
					case hx&hy != 0:
						v = (at(x, y) + at(x+1, y) + at(x, y+1) + at(x+1, y+1) + 2 - down) >> 2
					default:
						v = (at(x, y) + at(x+hx, y+hy) + 1 - down*(hx|hy)) >> 1
					}
					if second {
						v = (v + int(before[i]) + 1) >> 1
					}
				}
				if int(got) != v {
					t.Fatalf("%s: %d at %d,%d, want %d", name, got, x, y, v)
				}
			}
		}
	}
}
