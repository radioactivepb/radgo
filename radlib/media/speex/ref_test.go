package speex_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/speex"
)

// wave makes a WAVE file of sound that is something like speech: a voice,
// hiss, silence, faint noise, a loud tone and knocks.
func wave(rate, channels int, level float64) []byte {
	n := rate * 6
	data := make([]byte, 0, 2*n*channels)
	rnd := rand.New(rand.NewPCG(1, uint64(rate)))
	phase, last := 0.0, 0.0
	for i := range n {
		t := float64(i) / float64(rate)
		phase += (110 + 60*math.Sin(2*math.Pi*.7*t)) / float64(rate)
		var v float64
		switch int(t*4) % 8 {
		case 0, 1, 2:
			for k := 1.0; k < 12; k++ {
				v += math.Sin(2*math.Pi*phase*k) / k * 5000
			}
		case 3:
			x := 2*rnd.Float64() - 1
			v, last = (x-last)*6000, x
		case 5:
			v = 60*rnd.Float64() - 30
		case 6:
			v = 40000 * math.Sin(2*math.Pi*(300+2000*math.Mod(t, .25))*t)
		case 7:
			v = (2*rnd.Float64() - 1) * 20000 * math.Exp(-math.Mod(t*4, 1)*12)
		}
		for c := range channels {
			g := level
			if c > 0 {
				g *= .3 + .3*math.Sin(2*math.Pi*.4*t)
			}
			data = binary.LittleEndian.AppendUint16(data, uint16(int16(max(-32768, min(32767, v*g)))))
		}
	}
	h := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(data)))
	h = binary.LittleEndian.AppendUint16(h, uint16(channels))
	h = binary.LittleEndian.AppendUint32(h, uint32(rate))
	h = binary.LittleEndian.AppendUint32(h, uint32(2*rate*channels))
	h = binary.LittleEndian.AppendUint16(h, uint16(2*channels))
	h = binary.LittleEndian.AppendUint16(h, 16)
	h = append(h, "data"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(len(data)))
	return append(h, data...)
}

// TestAgainstSpeexdec encodes sound with speexenc in every mode and compares
// with what speexdec decodes. Set RADLIB_SPEEX_REF=1.
func TestAgainstSpeexdec(t *testing.T) {
	if os.Getenv("RADLIB_SPEEX_REF") == "" {
		t.Skip("set RADLIB_SPEEX_REF=1 to compare with speexdec")
	}
	dir := t.TempDir()
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	count := 0
	for _, band := range []struct {
		flag string
		rate int
	}{{"--narrowband", 8000}, {"--wideband", 16000}, {"--ultra-wideband", 32000}} {
		cases := [][]string{
			{"--vbr"}, {"--vbr", "--dtx"}, {"--vad", "--dtx", "--quality", "4"}, {"--abr", "12000"},
			{"--nframes", "5", "--comp", "8"}, {"--stereo"}, {"--stereo", "--vbr", "--nframes", "3"},
		}
		for q := range 11 {
			cases = append(cases, []string{"--quality", strconv.Itoa(q)})
		}
		for _, args := range cases {
			channels, level, tolerance := 1, 1.0, 1.01
			if args[0] == "--stereo" {
				// speexdec rounds to 16 bit before it makes two channels, and
				// numbers beyond 16 bit wrap around.
				channels, level, tolerance = 2, .25, 2.5
			}
			src, spx, out := filepath.Join(dir, "in.wav"), filepath.Join(dir, "a.spx"), filepath.Join(dir, "out.wav")
			if err := os.WriteFile(src, wave(band.rate, channels, level), 0o600); err != nil {
				t.Fatal(err)
			}
			run("speexenc", append([]string{band.flag}, append(args, src, spx)...)...)
			for _, enhance := range []bool{true, false} {
				dec := []string{spx, out}
				if !enhance {
					dec = append([]string{"--no-enh"}, dec...)
				}
				run("speexdec", dec...)
				want, err := os.ReadFile(out)
				if err != nil {
					t.Fatal(err)
				}
				want = want[44:]
				file, err := os.ReadFile(spx)
				if err != nil {
					t.Fatal(err)
				}
				r, err := newReader(bytes.NewReader(file), enhance)
				if err != nil {
					t.Fatal(band.flag, args, err)
				}
				got, damaged := readAll(t, r)
				if len(got) != len(want)/2 || damaged != 0 {
					t.Errorf("%s %v: %d samples, damaged %d times, want %d", band.flag, args, len(got), damaged, len(want)/2)
					continue
				}
				worst := 0.0
				for i, v := range got {
					w := float64(int16(binary.LittleEndian.Uint16(want[2*i:])))
					worst = max(worst, math.Abs(32768*float64(max(-1, min(1, v)))-w))
				}
				if worst > tolerance {
					t.Errorf("%s %v enhance %v: off by %.1f of 32768", band.flag, args, enhance, worst)
				}
				count++
			}
		}
	}
	t.Logf("%d comparisons", count)
}

func newReader(r io.Reader, enhance bool) (*speex.Reader, error) {
	return speex.NewReader(r, &speex.Options{NoEnhancement: !enhance})
}
