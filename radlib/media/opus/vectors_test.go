package opus

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/flac"
)

// decodeBits decodes a file of the form that the RFC's opus_demo writes, as
// the official test vectors are: for each packet its size, the state that the
// range decoder has to end with, and the packet. A wrong state is an error.
func decodeBits(t testing.TB, b []byte, channels int) []float32 {
	s := newStream(channels)
	var pcm []float32
	size := 960
	for k := 0; len(b) >= 8; k++ {
		n := int(binary.BigEndian.Uint32(b))
		want := binary.BigEndian.Uint32(b[4:])
		if n > len(b)-8 {
			t.Fatalf("packet %d is cut off", k)
		}
		data := b[8 : 8+n]
		b = b[8+n:]
		if n == 0 {
			out := make([]float32, size*channels)
			s.conceal(size, out)
			pcm = append(pcm, out...)
			continue
		}
		var p packet
		if _, ok := p.parse(data, false); !ok {
			t.Fatalf("packet %d is not valid", k)
		}
		size = p.size * p.n
		for i, f := range p.frames[:p.n] {
			out := make([]float32, p.size*channels)
			if !s.decode(&p, f, out) {
				t.Errorf("packet %d, frame %d: damaged", k, i)
			}
			pcm = append(pcm, out...)
		}
		if n > 1 && s.final != want {
			t.Errorf("packet %d ends with the range %08x, want %08x", k, s.final, want)
		}
	}
	return pcm
}

// snr is the level of want over that of the difference, in dB.
func snr(want, got []float32) float64 {
	var s, e float64
	for i, v := range want {
		d := float64(v) - float64(got[i])
		s += float64(v) * float64(v)
		e += d * d
	}
	return 10 * math.Log10((s+1e-15)/(e+1e-15))
}

// TestReference compares with the sound that the reference decoder of RFC
// 6716, with the changes of RFC 8251, makes of streams that change between
// all modes, bandwidths, frame sizes and numbers of channels.
func TestReference(t *testing.T) {
	for i, name := range []string{"mono", "stereo"} {
		b, err := os.ReadFile("testdata/" + name + ".bit")
		if err != nil {
			t.Fatal(err)
		}
		got := decodeBits(t, b, i+1)
		f, err := os.Open("testdata/" + name + ".flac")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		r, err := flac.NewReader(f, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := make([]float32, len(got)+10)
		n, _ := audio.ReadFull(r, want)
		if n != len(got) {
			t.Fatalf("%s: %d samples, want %d", name, len(got), n)
		}
		for i, v := range got { // the reference has 16 bits
			got[i] = float32(min(max(math.RoundToEven(float64(v)*32768), -32768), 32767)) / 32768
		}
		if q := snr(want[:n], got); q < 85 {
			t.Errorf("%s: only %.1f dB like the reference", name, q)
		}
	}
}

// TestVectors runs the official test vectors of RFC 8251, which are too large
// to be kept here. RADLIB_OPUS_VECTORS names the folder with the files of
// https://opus-codec.org/static/testvectors/opus_testvectors-rfc8251.tar.gz.
func TestVectors(t *testing.T) {
	dir := os.Getenv("RADLIB_OPUS_VECTORS")
	if dir == "" {
		t.Skip("RADLIB_OPUS_VECTORS is not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.bit"))
	if len(files) == 0 {
		t.Fatal("no .bit files in", dir)
	}
	for _, f := range files {
		base := strings.TrimSuffix(f, ".bit")
		t.Run(filepath.Base(base), func(t *testing.T) {
			t.Parallel()
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for channels := 2; channels > 0; channels-- {
				got := decodeBits(t, b, channels)
				best := math.Inf(-1)
				for _, ext := range []string{".dec", "m.dec"} {
					raw, err := os.ReadFile(base + ext)
					if err != nil {
						continue
					}
					want := make([]float32, len(raw)/2)
					for i := range want {
						want[i] = float32(int16(binary.LittleEndian.Uint16(raw[2*i:])))
					}
					if channels == 1 {
						for i := range len(want) / 2 {
							want[i] = (want[2*i] + want[2*i+1]) / 2
						}
						want = want[:len(want)/2]
					}
					if len(want) != len(got) {
						t.Fatalf("%d channels: %d samples, want %d", channels, len(got), len(want))
					}
					best = max(best, quality(want, got, channels))
				}
				t.Logf("%d channels: quality %.1f %%", channels, best)
				if best < 0 {
					t.Errorf("%d channels: the test vector fails", channels)
				}
			}
		})
	}
}

// quality is the measure of opus_compare.c in appendix A of RFC 6716: 100 is
// the same, and less than 0 is a decoder that is not good enough. want has
// the scale of 16-bit samples.
func quality(want, got []float32, channels int) float64 {
	const window, step, freqs, bands = 480, 120, 240, 21
	edges := [bands + 1]int{0, 2, 4, 6, 8, 10, 12, 14, 16, 20, 24, 28, 32, 40, 48, 56, 68, 80, 96, 120, 156, 200}
	frames := (len(want)/channels - window + step) / step
	var win, cos, sin [window]float32
	for i := range window {
		win[i] = float32(0.5 - 0.5*math.Cos(2*math.Pi/(window-1)*float64(i)))
		cos[i] = float32(math.Cos(2 * math.Pi / window * float64(i)))
		sin[i] = float32(math.Sin(2 * math.Pi / window * float64(i)))
	}
	power := func(x []float32, scale float32) []float32 {
		ps := make([]float32, frames*freqs*channels)
		var w [window]float32
		for f := range frames {
			for ch := range channels {
				for k := range w {
					// The reference program reads 16-bit samples.
					v := min(max(math.RoundToEven(float64(x[(f*step+k)*channels+ch]*scale)), -32768), 32767)
					w[k] = win[k] * float32(v)
				}
				for j := range edges[bands] {
					var re, im float32
					at := 0
					for _, v := range w {
						re += cos[at] * v
						im -= sin[at] * v
						if at += j; at >= window {
							at -= window
						}
					}
					ps[(f*freqs+j)*channels+ch] = re*re + im*im + 100000
				}
			}
		}
		return ps
	}
	x, y := power(want, 1), power(got, 32768)
	last := make([]float32, bands*channels)
	e := make([]float32, bands*channels)
	for f := range frames {
		px, py := x[f*freqs*channels:][:freqs*channels], y[f*freqs*channels:][:freqs*channels]
		for b := range bands {
			for ch := range channels {
				sum := float32(0)
				for j := edges[b]; j < edges[b+1]; j++ {
					sum += px[j*channels+ch]
				}
				e[b*channels+ch] = sum / float32(edges[b+1]-edges[b])
			}
		}
		for i := channels; i < len(e); i++ {
			e[i] += 0.1 * e[i-channels]
		}
		for i := len(e) - channels - 1; i >= 0; i-- {
			e[i] += 0.03 * e[i+channels]
		}
		for i := range e {
			e[i] += 0.5 * last[i]
		}
		if channels == 2 {
			for b := range bands {
				l, r := e[2*b], e[2*b+1]
				e[2*b] += 0.01 * r
				e[2*b+1] += 0.01 * l
			}
		}
		copy(last, e)
		for b := range bands {
			for j := edges[b] * channels; j < edges[b+1]*channels; j++ {
				px[j] += 0.1 * e[b*channels+j%channels]
				py[j] += 0.1 * e[b*channels+j%channels]
			}
		}
	}
	for _, ps := range [][]float32{x, y} {
		for i := len(ps) - 1; i >= freqs*channels; i-- {
			ps[i] += ps[i-freqs*channels]
		}
	}
	sum := 0.0
	for f := range frames {
		all := 0.0
		for b := range bands {
			e := 0.0
			for j := edges[b]; j < edges[b+1]; j++ {
				for ch := range channels {
					i := (f*freqs+j)*channels + ch
					q := float64(y[i] / x[i])
					d := q - math.Log(q) - 1
					if j >= 79 && j <= 81 {
						d *= 0.1
					}
					if j == 80 {
						d *= 0.1
					}
					e += d
				}
			}
			e /= float64((edges[b+1] - edges[b]) * channels)
			all += e * e
		}
		all /= bands
		sum += all * all * all * all
	}
	err := math.Pow(sum/float64(frames), 1.0/16)
	return 100 * (1 - 0.5*math.Log(1+err)/math.Log(1.13))
}
