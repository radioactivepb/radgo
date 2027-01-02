//go:build linux && (amd64 || arm64) && !purego

package codec

import (
	"math"
	"math/rand"
	"testing"
	"unsafe"
)

// The functions for drawing against the plainest Go, between guard pages and
// at the ends of what the samples can be. radlib/video compares whole pictures.

func asBytes(s []uint16) []byte  { return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), 2*len(s)) }
func asSums(s []uint16) []uint32 { return unsafe.Slice((*uint32)(unsafe.Pointer(&s[0])), len(s)/2) }
func rows(n int) []uint16        { return make([]uint16, n) }
func sums(r *rand.Rand, n, most int) []uint16 {
	s := rows(2 * n)
	for i, v := range noise(r, n, 0, 1<<16-1) {
		asSums(s)[i] = uint32(uint64(v) * uint64(most) / (1<<16 - 1))
	}
	return s
}

func checkDraw(t *testing.T, c *kernelCase) {
	t.Helper()
	for _, end := range []bool{false, true} {
		if err := c.run(end, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
}

func needDraw(t *testing.T) *rand.Rand {
	if !HaveDraw {
		t.Skip("no vector code for this processor")
	}
	return rand.New(rand.NewSource(1))
}

func TestScaleRow(t *testing.T) {
	r := needDraw(t)
	done := 0
	for range 800 {
		words, step := r.Intn(2) == 1, 1+r.Intn(2)
		size := 1
		if words {
			size = 2
		}
		n := 2 * (1 + r.Intn(300)) // samples, of both kinds if step is 2
		have := n/step - 1
		if have < 1 {
			continue
		}
		cols := make([]Column, 1+r.Intn(400))
		by := r.Float64() * 2.02
		at := r.Float64()*6 - 3
		for x := range cols {
			p := at + by*float64(x)
			i := int(p+10) - 10
			cols[x] = Column{int32(min(max(i, 0), have)), int32(min(max(i+1, 0), have)), uint32(r.Intn(257))}
		}
		var p Picks
		ok := p.Set(cols, n-step+1, step, words)
		if !ok {
			if (n-step+1)*size >= 16 && by*3+2 < 8/float64(size*step)*2-1 {
				t.Fatalf("%d points, %v apart, of %d samples, step %d, words %v: refused", len(cols), by, n, step, words)
			}
			continue
		}
		done++
		round := uint(r.Intn(5))
		need := (n - step + 1) * size
		src := noise(r, (need+1)/2, 0, 1<<16-1)
		odd := need & 1 // so that the last byte is the last one before the guard page
		checkDraw(t, &kernelCase{
			name: "ScaleRow",
			bufs: [][]uint16{rows(16 * ((len(cols) + 7) / 8)), src},
			asm:  func(b [][]uint16) { ScaleRow(asSums(b[0]), asBytes(b[1])[odd:], &p, round) },
			gen: func(b [][]uint16) {
				at := func(i int32) uint32 {
					if words {
						return uint32(b[1][int(i)*step])
					}
					return uint32(asBytes(b[1])[odd+int(i)*step])
				}
				for x := range asSums(b[0]) {
					c := cols[min(x, len(cols)-1)]
					asSums(b[0])[x] = (at(c.A)*(256-c.W) + at(c.B)*c.W + 1<<round>>1) >> round
				}
			},
		})
	}
	if done < 400 {
		t.Errorf("only %d rows could be scaled", done)
	}
}

func TestRows(t *testing.T) {
	r := needDraw(t)
	for n := 8; n <= 400; n += 8 {
		shift := uint(r.Intn(17))
		v := uint32(r.Intn(257))
		widen := func(words bool) *kernelCase {
			bufs := [][]uint16{rows(2 * n), noise(r, n, 0, 1<<16-1)}
			if !words {
				bufs[1] = bufs[1][:n/2]
			}
			return &kernelCase{
				name: "Widen",
				bufs: bufs,
				asm: func(b [][]uint16) {
					if words {
						WidenWords(asSums(b[0]), b[1], shift)
					} else {
						WidenBytes(asSums(b[0]), asBytes(b[1]), shift)
					}
				},
				gen: func(b [][]uint16) {
					for x := range n {
						if words {
							asSums(b[0])[x] = uint32(b[1][x]) << shift
						} else {
							asSums(b[0])[x] = uint32(asBytes(b[1])[x]) << shift
						}
					}
				},
			}
		}
		checkDraw(t, widen(false))
		checkDraw(t, widen(true))
		for _, add := range []bool{false, true} {
			most := 65535 << 8
			if add {
				most = 4095 << 8
			}
			checkDraw(t, &kernelCase{
				name: "MixRow",
				bufs: [][]uint16{sums(r, n, 1<<30), sums(r, n, most), sums(r, n, most)},
				asm:  func(b [][]uint16) { MixRow(asSums(b[0]), asSums(b[1]), asSums(b[2]), v, add) },
				gen: func(b [][]uint16) {
					to := asSums(b[0])
					for x := range to {
						k := asSums(b[1])[x]*(256-v) + asSums(b[2])[x]*v
						if add {
							k += to[x]
						}
						to[x] = k
					}
				},
			})
		}
	}
}

func TestShowRow(t *testing.T) {
	r := needDraw(t)
	clip := func(v int64) byte { return byte(min(max(v>>40, 0), 255)) }
	for n := 8; n <= 800; n += 8 {
		bits := 8 + 2*r.Intn(5)
		unit := int64(1) << (32 - bits)
		part := func() int64 { return (r.Int63n(5<<20) - 5<<19) * unit >> 15 }
		k := [3][4]int64{{part(), 0, part(), 0}, {0, part(), part(), 0}, {0, part(), 0, 0}}
		for i := range k {
			k[i][0] = k[0][0]
			k[i][3] = (r.Int63n(1024) - 512) << 40
		}
		var c Colours
		if !c.Set(&k) {
			t.Fatal(k)
		}
		most := (1<<bits - 1) << 16
		checkDraw(t, &kernelCase{
			name: "ShowRow",
			bufs: [][]uint16{rows(2 * n), sums(r, n, most), sums(r, n, most), sums(r, n, most)},
			asm: func(b [][]uint16) {
				ShowRow(asBytes(b[0]), asSums(b[1]), asSums(b[2]), asSums(b[3]), &c)
			},
			gen: func(b [][]uint16) {
				for x := range n {
					p := asBytes(b[0])[4*x:]
					for i := range 3 {
						v := k[i][3]
						for j := range 3 {
							v += k[i][j] * int64(asSums(b[1+j])[x])
						}
						p[2-i] = clip(v)
					}
					p[3] = 255
				}
			},
		})
	}
	var c Colours
	for _, k := range [][3][4]int64{
		{{1, 0, 1}, {2, 1, 1}, {1, 1, 0}}, {{1, 1, 1}, {1, 1, 1}, {1, 1, 0}},
		{{1, 0, 1}, {1, 1, 1}, {1, 1, 1}}, {{1, 0, 1 << 31}, {1, 1, 1}, {1, 1, 0}},
	} {
		if c.Set(&k) {
			t.Errorf("%v was taken", k)
		}
	}
}

func TestToneRow(t *testing.T) {
	r := needDraw(t)
	if at := unsafe.Offsetof(Tones{}.light); at != 832 || unsafe.Offsetof(Tones{}.top) != 672 || unsafe.Offsetof(Tones{}.low) != 800 {
		t.Fatalf("the vector code expects other offsets: %d", at)
	}
	// Each table between guard pages too: nothing else may be read.
	table := func(from, most float32) *Steps {
		m := newMapping()
		words := m.place(rows(4*1024), true, 0)
		s := (*Steps)(unsafe.Pointer(&words[0]))
		for i := range s {
			s[i][0] = from + r.Float32()*(most-from)
		}
		for i := range 1023 {
			s[i][1] = s[i+1][0] - s[i][0]
		}
		return s
	}
	for n := 8; n <= 400; n += 8 {
		var m [3][4]float32
		var gamut [3][3]float32
		for i := range m {
			for k := range 3 {
				m[i][k] = (r.Float32()*4 - 2) / (1 << 16)
				gamut[i][k] = r.Float32()*2 - 0.7
			}
			m[i][3] = r.Float32()*400 - 200
		}
		light, gain, shown := table(0, 3), table(0.1, 1), table(0, 255)
		var c Tones
		c.Set(&m, &gamut, light, gain, shown)
		look := func(t *Steps, v float32) float32 {
			v = min(max(v, 0), 1023)
			k := int(v)
			return t[k][0] + float32(t[k][1]*(v-float32(k)))
		}
		most := 1023 << 16
		if n&8 == 0 {
			most = 1<<32 - 1
		}
		sum := func() []uint16 {
			s := rows(2 * n)
			for i := range asSums(s) {
				asSums(s)[i] = uint32(r.Int63n(int64(most) + 1))
				if r.Intn(4) == 0 {
					asSums(s)[i] = uint32(most * r.Intn(2))
				}
			}
			return s
		}
		checkDraw(t, &kernelCase{
			name: "ToneRow",
			bufs: [][]uint16{rows(2 * n), sum(), sum(), sum()},
			asm: func(b [][]uint16) {
				ToneRow(asBytes(b[0]), asSums(b[1]), asSums(b[2]), asSums(b[3]), &c)
			},
			gen: func(b [][]uint16) {
				for x := range n {
					var v [3]float32
					for i := range v {
						v[i] = float32(m[i][0]*float32(asSums(b[1])[x])) + float32(m[i][1]*float32(asSums(b[2])[x])) +
							float32(m[i][2]*float32(asSums(b[3])[x])) + m[i][3]
					}
					g := look(gain, max(v[0], v[1], v[2]))
					for i := range v {
						v[i] = look(light, v[i]) * g
					}
					p := asBytes(b[0])[4*x:]
					for i := range 3 {
						k := float32(gamut[i][0]*v[0]) + float32(gamut[i][1]*v[1]) + float32(gamut[i][2]*v[2])
						k = float32(math.Sqrt(float64(min(max(k, 0), 1)))) * 1023
						p[2-i] = uint8(look(shown, k) + 0.5)
					}
					p[3] = 255
				}
			},
		})
	}
}

func TestFillRows(t *testing.T) {
	r := needDraw(t)
	for n := 16; n <= 400; n += 16 {
		for down := range uint(5) {
			for _, words := range []bool{false, true} {
				bufs := [][]uint16{rows(n)}
				for range 7 {
					bufs = append(bufs, noise(r, n, 0, 1<<16-1))
				}
				most := 65535 << down
				if !words {
					most = 255 << 4
					for i := 1; i < 8; i++ {
						bufs[i] = bufs[i][:n/2]
					}
				}
				// Only five buffers can be guarded: the rest share the last.
				all := bufs[4]
				for _, b := range bufs[5:] {
					all = append(all[:len(all):len(all)], b...)
				}
				each := len(bufs[1])
				bufs = append(bufs[:4:4], all)
				row := func(b [][]uint16, i int) []uint16 {
					if i < 3 {
						return b[1+i]
					}
					return b[4][(i-3)*each:][:each]
				}
				checkDraw(t, &kernelCase{
					name: "Fill",
					bufs: bufs,
					asm: func(b [][]uint16) {
						if words {
							var rows [7][]uint16
							for i := range rows {
								rows[i] = row(b, i)
							}
							FillWords(b[0], &rows, down)
							return
						}
						var rows [7][]byte
						for i := range rows {
							rows[i] = asBytes(row(b, i))
						}
						FillBytes(b[0], &rows)
					},
					gen: func(b [][]uint16) {
						for x := range n {
							v := 0
							for i, k := range [7]int{9, 9, -1, -1, 4, -2, -2} {
								if words {
									v += k * int(row(b, i)[x])
								} else {
									v += k * int(asBytes(row(b, i))[x])
								}
							}
							v = min(max(v, 0), most)
							if words {
								v >>= down
							}
							b[0][x] = uint16(v)
						}
					},
				})
			}
		}
	}
}
