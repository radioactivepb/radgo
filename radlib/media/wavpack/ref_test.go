package wavpack_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/wav"
	"git.radon.win/radon/radgo/radlib/media/wavpack"
)

// signal writes a WAVE file of tones, noise and silence that use the whole
// range of the format.
func signal(t *testing.T, path string, f audio.Format, frames int) {
	t.Helper()
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	w, err := wav.NewWriter(out, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(uint64(f.BitsPerSample), uint64(f.Channels)))
	buf := make([]float32, frames*f.Channels)
	for i := range frames {
		for c := range f.Channels {
			v := 0.6*math.Sin(float64(i)*0.01*float64(c+1)) + 0.3*math.Sin(float64(i)*0.173)
			switch part := i * 8 / frames; part {
			case 2:
				v = 0 // digital silence takes a code of its own
			case 3:
				v = 2*rng.Float64() - 1 // full-scale noise
			case 4:
				v = float64(c&1) - 0.5 // constant
			case 5:
				v /= 4000
			default:
				v += 0.05 * (rng.Float64() - 0.5)
			}
			if c == 1 && i*8/frames == 6 {
				v = float64(buf[i*f.Channels]) // two channels alike
			}
			buf[i*f.Channels+c] = float32(max(min(v, 0.999), -1))
		}
	}
	if f.Float {
		if err := w.WriteFloat32(buf); err != nil {
			t.Fatal(err)
		}
	} else {
		ints := make([]int32, len(buf))
		scale := math.Ldexp(1, f.BitsPerSample-1)
		for i, v := range buf {
			x := int64(math.Round(float64(v) * scale))
			x = max(min(x, int64(scale)-1), -int64(scale))
			if f.BitsPerSample == 32 {
				x ^= int64(rng.IntN(1 << 9)) // bits a float32 lacks
			}
			ints[i] = int32(x)
		}
		if err := w.WriteInt32(ints); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestReference compares with wvunpack on files that wavpack makes of every
// mode, and on those of FFmpeg's encoder. RADLIB_WAVPACK_REF=1 enables it;
// it needs the programs wavpack, wvunpack and ffmpeg, and mkvmerge for the
// same in Matroska.
func TestReference(t *testing.T) {
	if os.Getenv("RADLIB_WAVPACK_REF") == "" {
		t.Skip("RADLIB_WAVPACK_REF not set")
	}
	dir := t.TempDir()
	run := func(name string, args ...string) []byte {
		t.Helper()
		var out, fault bytes.Buffer
		c := exec.Command(name, args...)
		c.Stdout, c.Stderr = &out, &fault
		if err := c.Run(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, fault.String())
		}
		return out.Bytes()
	}
	formats := []audio.Format{
		{SampleRate: 44100, Channels: 2, BitsPerSample: 16},
		{SampleRate: 44100, Channels: 1, BitsPerSample: 16},
		{SampleRate: 8000, Channels: 2, BitsPerSample: 8},
		{SampleRate: 96000, Channels: 2, BitsPerSample: 24},
		{SampleRate: 48000, Channels: 6, Layout: audio.Surround51, BitsPerSample: 24},
		{SampleRate: 12345, Channels: 1, BitsPerSample: 32},
		{SampleRate: 192000, Channels: 2, BitsPerSample: 32},
		{SampleRate: 48000, Channels: 2, BitsPerSample: 32, Float: true},
		{SampleRate: 48000, Channels: 7, BitsPerSample: 32, Float: true},
		{SampleRate: 22050, Channels: 1, BitsPerSample: 32, Float: true},
	}
	modes := [][]string{
		{"-m"}, {"-f", "-m"}, {"-h"}, {"-hh", "-x4"}, {"-m", "--blocksize=512"}, {"-j0"}, {"-x6", "-hh"},
		{"-b3"}, {"-b3", "-c", "-m"}, {"-b256", "-c"}, {"-b320", "-c", "-hh"}, {"-b2", "-c", "-s0.5"}, {"-b4", "-cc", "-x3"}, {"-b2.5", "-c", "-s-0.7"}, {"-b6", "-h"}, {"-b4", "-c", "-f"},
	}
	count := 0
	for fi, f := range formats {
		src := filepath.Join(dir, fmt.Sprintf("%d.wav", fi))
		signal(t, src, f, 40000)
		for mi, mode := range modes {
			name := fmt.Sprintf("%d bits, %d channels, float %v, %v", f.BitsPerSample, f.Channels, f.Float, mode)
			wv := filepath.Join(dir, fmt.Sprintf("%d-%d.wv", fi, mi))
			c := exec.Command("wavpack", append(append([]string{"-y", "-q"}, mode...), src, "-o", wv)...)
			if out, err := c.CombinedOutput(); err != nil {
				t.Log(name, "not made:", strings.TrimSpace(string(out)))
				continue
			}
			corr := ""
			if _, err := os.Stat(wv + "c"); err == nil {
				corr = wv + "c"
			}
			// With the correction, and for hybrid files without it too.
			for _, c := range []string{corr, ""} {
				args := []string{"-q", "-r", wv, "-o", "-"}
				if c == "" {
					args = append([]string{"-i"}, args...)
				}
				want := run("wvunpack", args...)
				r := open(t, wv, c, true)
				got, damage := raw(t, r)
				if len(damage) != 0 {
					t.Error(name, c != "", "damage:", damage[0])
				}
				if !bytes.Equal(got, want) {
					at := 0
					for at < min(len(got), len(want)) && got[at] == want[at] {
						at++
					}
					t.Errorf("%s, correction %v: %d bytes, want %d, first difference at %d", name, c != "", len(got), len(want), at)
				}
				if g := r.Format(); g.SampleRate != f.SampleRate || g.Channels != f.Channels || g.BitsPerSample != f.BitsPerSample || g.Float != f.Float {
					t.Error(name, "format", g)
				}
				if n := r.Length(); n != 40000 {
					t.Error(name, "Length", n)
				}
				// Seeks give what reading through gives.
				frame := len(got) / 40000
				for _, at := range []int64{20001, 511, 512, 1, 39999, 40000, 0, 33333} {
					if err := r.SeekFrame(at); err != nil {
						t.Fatal(name, err)
					}
					part, damage := raw(t, r)
					if !bytes.Equal(part, got[int(at)*frame:]) || len(damage) != 0 {
						t.Fatal(name, c != "", "seek to", at, len(part)/frame, damage)
					}
				}
				count++
				if corr == "" {
					break
				}
				// The same through a Matroska track, which holds the
				// correction beside the packets. mkvmerge takes it from
				// the .wvc file, and warns about the metadata blocks.
				if c != "" {
					mka := wv + ".mka"
					out, _ := exec.Command("mkvmerge", "-q", "-o", mka, wv).CombinedOutput()
					in, err := os.Open(mka)
					if errors.Is(err, fs.ErrNotExist) {
						t.Log(name, "no Matroska file:", strings.TrimSpace(string(out)))
						continue
					}
					defer in.Close()
					d, err := matroska.NewReader(in)
					if err != nil {
						t.Fatal(name, err)
					}
					track, err := wavpack.NewTrackReader(d, 0, nil)
					if err != nil {
						t.Fatal(name, err)
					}
					if got, damage := raw(t, track); !bytes.Equal(got, want) || len(damage) != 0 || track.Lossy() {
						t.Error(name, "in Matroska:", len(got), len(want), damage, track.Lossy())
					}
					count++
				}
			}
		}
		// FFmpeg's encoder writes blocks of its own kind.
		for _, level := range []string{"0", "3", "8"} {
			wv := filepath.Join(dir, fmt.Sprintf("%d-ff%s.wv", fi, level))
			c := exec.Command("ffmpeg", "-v", "error", "-y", "-i", src, "-c:a", "wavpack", "-compression_level", level, wv)
			if c.Run() != nil {
				continue
			}
			r := open(t, wv, "", true)
			got, damage := raw(t, r)
			want := run("wvunpack", "-q", "-r", wv, "-o", "-")
			if !bytes.Equal(got, want) || len(damage) != 0 {
				t.Error(f.BitsPerSample, f.Channels, "ffmpeg level", level, len(got), len(want), damage)
			}
			count++
		}
	}
	t.Log(count, "comparisons")
}

// TestFiles compares every .wv file of RADLIB_WAVPACK_FILES, with its .wvc
// where there is one, with wvunpack.
func TestFiles(t *testing.T) {
	dir := os.Getenv("RADLIB_WAVPACK_FILES")
	if dir == "" {
		t.Skip("RADLIB_WAVPACK_FILES not set")
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.wv"))
	if err != nil || len(names) == 0 {
		t.Fatal("no .wv files in", dir)
	}
	for _, name := range names {
		corr := ""
		if _, err := os.Stat(name + "c"); err == nil {
			corr = name + "c"
		}
		want, err := exec.Command("wvunpack", "-q", "-r", name, "-o", "-").Output()
		if err != nil {
			t.Log(name, "wvunpack:", err)
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		opt := &wavpack.Options{CheckMD5: true}
		if corr != "" {
			c, err := os.ReadFile(corr)
			if err != nil {
				t.Fatal(err)
			}
			opt.Correction = bytes.NewReader(c)
		}
		r, err := wavpack.NewReader(bytes.NewReader(b), opt)
		if err != nil {
			t.Log(name, err)
			continue
		}
		got, damage := raw(t, r)
		at := 0
		for at < min(len(got), len(want)) && got[at] == want[at] {
			at++
		}
		if !bytes.Equal(got, want) || len(damage) != 0 {
			t.Error(filepath.Base(name), len(got), "bytes, want", len(want), "first difference at", at, r.Format(), damage)
		}
	}
	t.Log(len(names), "files")
}

// TestTracks compares the WavPack tracks of the .mka files of
// RADLIB_WAVPACK_FILES with ffmpeg.
func TestTracks(t *testing.T) {
	dir := os.Getenv("RADLIB_WAVPACK_FILES")
	if dir == "" {
		t.Skip("RADLIB_WAVPACK_FILES not set")
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.mka"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		d, err := matroska.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r, err := wavpack.NewTrackReader(d, 0, nil)
		if err != nil {
			t.Error(filepath.Base(name), err)
			continue
		}
		f := r.Format()
		pcm := map[int]string{8: "u8", 16: "s16le", 24: "s24le", 32: "s32le"}[f.BitsPerSample]
		if f.Float {
			pcm = "f32le"
		}
		want, err := exec.Command("ffmpeg", "-v", "error", "-i", name, "-f", pcm, "-c:a", "pcm_"+pcm, "-").Output()
		if err != nil {
			t.Log(name, "ffmpeg:", err)
			continue
		}
		got, damage := raw(t, r)
		at := 0
		for at < min(len(got), len(want)) && got[at] == want[at] {
			at++
		}
		if !bytes.Equal(got, want) || len(damage) != 0 {
			t.Error(filepath.Base(name), len(got), "bytes, want", len(want), "first difference at", at, f, damage)
		}
		frame := f.Channels * f.BitsPerSample / 8
		for _, n := range []int{len(got) / frame / 2, 0, len(got)/frame - 1, 22051, 1} {
			if err := r.SeekFrame(int64(n)); err != nil {
				t.Fatal(name, err)
			}
			part, damage := raw(t, r)
			if n*frame <= len(got) && !bytes.Equal(part, got[n*frame:]) || len(damage) != 0 {
				t.Error(filepath.Base(name), "seek to", n, "gave", len(part)/frame, "frames", damage)
			}
		}
		t.Log(filepath.Base(name), f, r.Lossy(), r.Length(), len(got)/frame)
	}
}
