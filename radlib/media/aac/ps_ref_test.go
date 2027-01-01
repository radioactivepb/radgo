package aac

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// psWriter makes random data for parametric stereo.
type psWriter struct {
	begun               bool
	levels, likes       bool
	levelRes, likeRes   int
	fine                int
	lastLevel, lastLike [20]int
}

func (p *psWriter) packet(s *rand.Rand) bitWriter {
	var w bitWriter
	fresh := false
	if w.flag(!p.begun || s.IntN(10) == 0) {
		if !p.begun || s.IntN(3) == 0 {
			p.levels, p.likes = s.IntN(8) > 0, s.IntN(8) > 0
			p.levelRes, p.fine, p.likeRes = s.IntN(2), s.IntN(2), s.IntN(2)
			fresh = true
		}
		p.begun = true
		if w.flag(p.levels) {
			w.write(p.levelRes+3*p.fine, 3)
		}
		if w.flag(p.likes) {
			w.write(p.likeRes, 3)
		}
		w.write(0, 1)
	}
	n := 0
	if w.flag(s.IntN(3) == 0) {
		n = 1 + s.IntN(4)
		w.write(n-1, 2)
		at := 0
		for i := range n {
			at += 1 + s.IntN(slots-at-(n-1-i))
			w.write(at-1, 5)
		}
	} else {
		k := s.IntN(4)
		if fresh && k == 0 {
			k = 1
		}
		n = [4]int{0, 1, 2, 4}[k]
		w.write(k, 2)
	}
	write := func(books [2]codes, last *[20]int, res, least, most int) {
		for i := range n {
			byTime := b2i((i > 0 || !fresh) && s.IntN(2) == 0)
			w.write(byTime, 1)
			step := 2 - res
			v := 0
			for j := 0; j < 20; j += step {
				if byTime == 1 {
					v = last[j]
				}
				d := least + s.IntN(most-least+1) - v
				for !books[byTime].has(d) {
					d = least + s.IntN(most-least+1) - v
				}
				w.symbol(books[byTime], d)
				v += d
				last[j], last[j+step-1] = v, v
			}
		}
	}
	if p.levels {
		most := len(psLevels[p.fine])
		books := [2]codes{psIIDFreq, psIIDTime}
		if p.fine == 1 {
			books = [2]codes{psIIDFineFreq, psIIDFineTime}
		}
		write(books, &p.lastLevel, p.levelRes, -most, most)
	}
	if p.likes {
		write([2]codes{psICCFreq, psICCTime}, &p.lastLike, p.likeRes, 0, 7)
	}
	return w
}

// TestRandomStereo compares parametric stereo with FFmpeg's decoder. It leaves
// out 34 bands and the corrections of phase, which decoders of the baseline
// kind, this one too, simplify.
func TestRandomStereo(t *testing.T) {
	if !highEfficiency {
		t.Skip("built without HE-AAC")
	}
	if os.Getenv("RADLIB_AAC_REF") == "" {
		t.Skip("RADLIB_AAC_REF is not set")
	}
	dir := t.TempDir()
	for i, rate := range []int{16000, 22050, 24000, 32000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			t.Parallel()
			packets, stops := corePackets(t, rate, 1, 8)
			s := rand.New(rand.NewPCG(uint64(i), 7))
			w := sbrWriter{Rand: s, rate: 2 * rate, steady: true, stereo: new(psWriter)}
			for i := range packets {
				packets[i] = addFill(packets[i], stops[i], sbrFill, w.next())
			}
			name := filepath.Join(dir, fmt.Sprint(rate, ".aac"))
			if err := os.WriteFile(name, adtsFile(packets, rate, 1), 0o666); err != nil {
				t.Fatal(err)
			}
			want := floats(ffmpeg(t, "-i", name, "-f", "f32le", "-"))
			layout, _ := standardLayout(1)
			d := newDecoder(config{object: typeLC, index: rateIndex(rate), rate: rate, sbr: 1, ps: 1, layout: layout})
			d.noise0 = steadyNoise()
			var got []float32
			bad := 0
			for i, p := range packets {
				n, err := d.Decode(p)
				if err != nil {
					t.Fatal(i, err)
				}
				at := len(got)
				got = append(got, d.pcm[:n*2]...)
				if q := snr(got[at:], want[at:]); q < 60 {
					if bad++; bad < 10 {
						t.Logf("packet %d: %.1f dB, %v %v", i, q, d.stereo.n, d.stereo.ends)
					}
				}
			}
			q := snr(got, want)
			t.Logf("%.1f dB, %d of %d packets differ", q, bad, len(packets))
			if q < 40 || bad > 1+len(packets)/50 {
				t.Error("not the sound FFmpeg makes")
			}
		})
	}
}
