package aac

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// steadyNoise lets the noise of SBR run on from packet to packet, as other
// decoders do.
func steadyNoise() func(e *sbrElement, ch int) int {
	type key struct {
		e  *sbrElement
		ch int
	}
	next := map[key]int{}
	last := map[key]sbrHeader{}
	return func(e *sbrElement, ch int) int {
		if !e.present {
			return 0
		}
		f, m := &e.ch[ch].frame, e.bands.high-e.bands.low
		if h := last[key{e, ch}]; !h.sameBands(&e.header) {
			next[key{e, ch}] = 0
		}
		last[key{e, ch}] = e.header
		at := next[key{e, ch}] - 2*f.at[0]*m
		next[key{e, ch}] = at + 2*f.at[f.n]*m
		return at
	}
}

type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) write(v, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.n&7 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n>>3] |= byte(v>>i&1) << (7 - w.n&7)
		w.n++
	}
}

func (w *bitWriter) append(o *bitWriter) {
	for i := range o.n {
		w.write(int(o.b[i>>3]>>(7-i&7)&1), 1)
	}
}

func (w *bitWriter) flag(v bool) bool {
	if v {
		w.write(1, 1)
	} else {
		w.write(0, 1)
	}
	return v
}

// symbol writes a code.
func (w *bitWriter) symbol(c codes, s int) {
	code := uint64(0)
	for i, n := range c.lengths {
		if int(c.symbols[i]) == s {
			w.write(int(code>>(64-n)), int(n))
			return
		}
		code += 1 << (64 - n)
	}
	panic(fmt.Sprint("no code for ", s))
}

// has says whether a codebook has a symbol.
func (c codes) has(s int) bool {
	for _, v := range c.symbols {
		if int(v) == s {
			return true
		}
	}
	return false
}

// sbrWriter makes SBR data with random settings, to hear whether decoders
// agree on them.
type sbrWriter struct {
	*rand.Rand
	rate   int // of the output
	pair   bool
	header sbrHeader
	bands  sbrBands
	begun  bool
	steady bool // smoothing, which FFmpeg doesn't do well when it is switched on in between
	end    int  // of the last packet's grid
	level  [2][49]int
	noise  [2][5]int
	last   [2]int // steps and coupling of the last packet
	stereo *psWriter
}

func (s *sbrWriter) chance(p float64) bool { return s.Float64() < p }

// next writes the data of a packet, which has to fit in a fill element.
func (s *sbrWriter) next() bitWriter {
	for {
		t := *s
		if s.stereo != nil {
			x := *s.stereo
			t.stereo = &x
		}
		if w := t.packet(); w.n <= 268*8 {
			*s = t
			// The slices of the bands are parts of the struct.
			s.bands.set(&s.header, s.rate)
			return w
		}
	}
}

func (s *sbrWriter) packet() bitWriter {
	var w bitWriter
	newBands := false
	if w.flag(!s.begun || s.chance(.1)) {
		h := &s.header
		if !s.begun || s.stereo == nil && s.chance(.3) {
			for {
				*h = sbrHeader{freqScale: 2, alterScale: 1, noiseBands: 2, limiterBands: 2, limiterGa: 2, interpolate: true, smooth: s.steady,
					start: s.IntN(16), stop: s.IntN(16), cross: s.IntN(3)}
				if s.chance(.7) {
					h.freqScale, h.alterScale, h.noiseBands = s.IntN(4), s.IntN(2), s.IntN(4)
				}
				if s.bands.set(h, s.rate) != nil {
					continue
				}
				// Where the last patch is left out since it is narrow,
				// FFmpeg's levels are not those of others.
				if p := s.bands.patches[len(s.bands.patches)-1]; p.to+p.n == s.bands.high {
					break
				}
			}
			newBands = s.begun
		}
		if s.chance(.7) {
			h.limiterBands, h.limiterGa = s.IntN(4), s.IntN(4)
			h.interpolate = s.chance(.5)
		}
		h.fine = s.chance(.5)
		w.write(b2i(!h.fine), 1)
		w.write(h.start, 4)
		w.write(h.stop, 4)
		w.write(h.cross, 3)
		w.write(0, 2)
		w.write(3, 2)
		w.write(h.freqScale, 2)
		w.write(h.alterScale, 1)
		w.write(h.noiseBands, 2)
		w.write(h.limiterBands, 2)
		w.write(h.limiterGa, 2)
		w.flag(h.interpolate)
		w.write(b2i(!h.smooth), 1)
	}
	n := 1
	w.write(0, 1)
	coupled := false
	if s.pair {
		n = 2
		coupled = w.flag(s.chance(.4))
	}
	var g [2]grid
	ends := [2]int{s.end, s.end}
	g[0] = s.grid(&w, s.end, -1)
	ends[0] = g[0].at[g[0].n] - 16
	g[1] = g[0]
	if n == 2 && !coupled {
		g[1] = s.grid(&w, s.end, ends[0])
	}
	fresh := !s.begun || newBands
	var byTime [2][5]bool
	var noiseTime [2][2]bool
	var steps [2]int
	for c := range n {
		steps[c] = 1 + b2i(!(s.header.fine || g[c].fixed && g[c].n == 1))
		same := !fresh && s.last[c] == steps[c]+10*b2i(coupled)
		s.last[c] = steps[c] + 10*b2i(coupled)
		for i := range g[c].n {
			byTime[c][i] = w.flag((same || i > 0) && s.chance(.5))
		}
		for i := range g[c].noises {
			noiseTime[c][i] = w.flag((same || i > 0) && s.chance(.5))
		}
	}
	for range (n - b2i(coupled)) * (len(s.bands.noise) - 1) {
		w.write(s.IntN(4), 2)
	}
	levels := func(c int) {
		s.levels(&w, c, &g[c], byTime[c][:], steps[c], coupled && c == 1)
	}
	noises := func(c int) {
		s.noises(&w, c, &g[c], noiseTime[c][:], coupled && c == 1)
	}
	levels(0)
	if coupled {
		noises(0)
	}
	if n == 2 {
		levels(1)
		if !coupled {
			noises(0)
		}
		noises(1)
	} else {
		noises(0)
	}
	for range n {
		if w.flag(s.chance(.4)) {
			for range len(s.bands.res[1]) - 1 {
				w.flag(s.chance(.2))
			}
		}
	}
	if s.stereo == nil {
		w.write(0, 1)
	} else {
		x := s.stereo.packet(s.Rand)
		n := (x.n + 2 + 7) / 8
		w.write(1, 1)
		w.write(min(n, 15), 4)
		if n >= 15 {
			w.write(n-15, 8)
		}
		w.write(2, 2)
		w.append(&x)
		w.write(0, 8*n-2-x.n)
	}
	s.begun, s.end = true, ends[0]
	return w
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// grid writes a grid that begins at from, and ends at to if that is not -1.
func (s *sbrWriter) grid(w *bitWriter, from, to int) grid {
	for {
		var t bitWriter
		kind := s.IntN(4)
		t.write(kind, 2)
		if kind == 0 {
			t.write(s.IntN(3), 2)
			t.write(s.IntN(2), 1)
		} else {
			begin, end := s.IntN(4), s.IntN(4)
			before, after := s.IntN(4), s.IntN(4)
			if kind&2 != 0 {
				t.write(begin, 2)
			}
			if kind&1 != 0 {
				t.write(end, 2)
			}
			n := 1
			if kind&2 != 0 {
				t.write(before, 2)
				n += before
			}
			if kind&1 != 0 {
				t.write(after, 2)
				n += after
			}
			t.write(s.IntN(1<<16), 16)
			t.write(0, 8)
		}
		var buf []byte
		r := newBitReader(t.b, &buf)
		var g grid
		if g.read(&r) != nil || r.over() || g.at[0] != from || to >= 0 && g.at[g.n]-16 != to || g.noiseAt[1] == g.noiseAt[0] || g.noises == 2 && g.noiseAt[1] == g.noiseAt[2] {
			continue
		}
		t.n = r.pos
		w.append(&t)
		return g
	}
}

func (s *sbrWriter) levels(w *bitWriter, c int, g *grid, byTime []bool, steps int, balance bool) {
	t, f, first, unit := [2]codes{sbrLevelTime, sbrLevel3Time}, [2]codes{sbrLevelFreq, sbrLevel3Freq}, 8, 1
	if balance {
		t, f, first, unit = [2]codes{sbrBalanceTime, sbrBalance3Time}, [2]codes{sbrBalanceFreq, sbrBalance3Freq}, 7, 2
	}
	count := len(s.bands.res[1]) - 1
	most := 40 / steps / unit
	for i := range g.n {
		n := len(s.bands.res[g.fine[i]]) - 1
		last := 0
		for j := range n {
			at, end := j, j+1
			if g.fine[i] == 0 {
				at, end = fineBand(j, count), fineBand(j+1, count)
			}
			var v int
			switch {
			case byTime[i]:
				for {
					v = s.IntN(most)
					if t[steps-1].has(v - s.level[c][at]) {
						break
					}
				}
				w.symbol(t[steps-1], v-s.level[c][at])
			case j == 0:
				v = s.IntN(most)
				w.write(v, first-steps)
			default:
				for {
					v = s.IntN(most)
					if f[steps-1].has(v - last) {
						break
					}
				}
				w.symbol(f[steps-1], v-last)
			}
			last = v
			for ; at < end; at++ {
				s.level[c][at] = v
			}
		}
	}
}

func (s *sbrWriter) noises(w *bitWriter, c int, g *grid, byTime []bool, balance bool) {
	t, f, most := sbrNoiseTime, sbrLevel3Freq, 31
	if balance {
		t, f, most = sbrNoiseBalanceTime, sbrBalance3Freq, 13
	}
	for i := range g.noises {
		for j := range len(s.bands.noise) - 1 {
			for {
				v := s.IntN(most)
				switch {
				case byTime[i]:
					if !t.has(v - s.noise[c][j]) {
						continue
					}
					w.symbol(t, v-s.noise[c][j])
				case j == 0:
					w.write(v, 5)
				default:
					if !f.has(v - s.noise[c][j-1]) {
						continue
					}
					w.symbol(f, v-s.noise[c][j-1])
				}
				s.noise[c][j] = v
				break
			}
		}
	}
}

// addFill puts data into a packet as a fill element with a type.
func addFill(p []byte, stop, kind int, fill bitWriter) []byte {
	var w bitWriter
	for i := range stop {
		w.write(int(p[i>>3]>>(7-i&7)&1), 1)
	}
	n := (fill.n + 4 + 7) / 8
	w.write(6, 3)
	if n < 15 {
		w.write(n, 4)
	} else {
		w.write(15, 4)
		w.write(n-14, 8)
	}
	w.write(kind, 4)
	for i := range 8*n - 4 {
		v := 0
		if i < fill.n {
			v = int(fill.b[i>>3] >> (7 - i&7) & 1)
		}
		w.write(v, 1)
	}
	w.write(7, 3)
	return w.b
}

// adtsFile makes a file of packets.
func adtsFile(packets [][]byte, rate, channels int) []byte {
	var b []byte
	for i, v := range rates {
		if v == rate {
			rate = i
			break
		}
	}
	for _, p := range packets {
		var w bitWriter
		w.write(0xfff1, 16)
		w.write(1, 2)
		w.write(rate, 4)
		w.write(0, 1)
		w.write(channels, 3)
		w.write(0, 4)
		w.write(len(p)+7, 13)
		w.write(0x7ff, 11)
		w.write(0, 2)
		b = append(append(b, w.b...), p...)
	}
	return b
}

func ffmpeg(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}, args...)...)
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func floats(b []byte) []float32 {
	x := make([]float32, len(b)/4)
	for i := range x {
		x[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return x
}

func snr(got, want []float32) float64 {
	var s, e float64
	for i := range min(len(got), len(want)) {
		s += float64(want[i]) * float64(want[i])
		e += float64(want[i]-got[i]) * float64(want[i]-got[i])
	}
	return 10 * math.Log10(s/max(e, 1e-30))
}

// corePackets returns AAC-LC packets of FFmpeg's encoder and where each has
// its last element.
func corePackets(t *testing.T, rate, channels, seconds int) (packets [][]byte, stops []int) {
	b := ffmpeg(t, "-f", "lavfi", "-i", fmt.Sprintf("anoisesrc=r=%d:a=0.2:c=pink:s=5:d=%d", rate, seconds), "-ac", fmt.Sprint(channels),
		"-c:a", "aac", "-b:a", fmt.Sprint(rate*channels), "-aac_pns", "0", "-f", "adts", "-")
	layout, _ := standardLayout(channels)
	d := newDecoder(config{object: typeLC, index: rateIndex(rate), rate: rate, layout: layout})
	for len(b) > 7 {
		n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
		p := b[7:n]
		if _, err := d.Decode(p); err != nil {
			t.Fatal(err)
		}
		packets, stops = append(packets, p), append(stops, d.stop)
		b = b[n:]
	}
	return
}

// TestRandomSBR compares SBR with FFmpeg's decoder for streams with all the
// settings there are.
func TestRandomSBR(t *testing.T) {
	if !highEfficiency {
		t.Skip("built without HE-AAC")
	}
	if os.Getenv("RADLIB_AAC_REF") == "" {
		t.Skip("RADLIB_AAC_REF is not set")
	}
	dir := t.TempDir()
	for i, rate := range []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000} {
		for ch := 1; ch <= 2; ch++ {
			t.Run(fmt.Sprint(rate, "x", ch), func(t *testing.T) {
				t.Parallel()
				packets, stops := corePackets(t, rate, ch, 8)
				w := sbrWriter{Rand: rand.New(rand.NewPCG(uint64(i), uint64(ch))), rate: 2 * rate, pair: ch == 2, steady: i&1 == 0}
				for i := range packets {
					packets[i] = addFill(packets[i], stops[i], sbrFill, w.next())
				}
				name := filepath.Join(dir, fmt.Sprint(rate, ch, ".aac"))
				if err := os.WriteFile(name, adtsFile(packets, rate, ch), 0o666); err != nil {
					t.Fatal(err)
				}
				args := []string{"-i", name}
				if ch == 1 {
					args = append(args, "-af", "pan=mono|c0=c0")
				}
				want := floats(ffmpeg(t, append(args, "-f", "f32le", "-")...))
				layout, _ := standardLayout(ch)
				d := newDecoder(config{object: typeLC, index: rateIndex(rate), rate: rate, sbr: 1, layout: layout})
				d.noise0 = steadyNoise()
				var got []float32
				bad := 0
				for i, p := range packets {
					n, err := d.Decode(p)
					if err != nil {
						t.Fatal(i, err)
					}
					if !d.sbr[0].present {
						t.Fatal("no SBR in packet ", i)
					}
					at := len(got)
					got = append(got, d.pcm[:n*ch]...)
					if len(want) < len(got) {
						t.Fatalf("FFmpeg ends in packet %d", i)
					}
					// A few packets come out at 30 to 60 dB: gains that are
					// the difference of nearly equal numbers.
					if snr(got[at:], want[at:]) < 60 {
						bad++
					}
				}
				q := snr(got, want)
				t.Logf("%.1f dB, %d of %d packets differ", q, bad, len(packets))
				if q < 45 || bad > 1+len(packets)/50 {
					t.Error("not the sound FFmpeg makes")
				}
			})
		}
	}
}
