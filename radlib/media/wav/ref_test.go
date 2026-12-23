package wav

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// TestFFmpeg compares with ffmpeg in both directions: files it writes are
// read to the samples it reads from them, and files Writer writes are
// read by it to the samples written, with the same channel layout.
// RADLIB_WAV_REF=1 enables it.
func TestFFmpeg(t *testing.T) {
	if os.Getenv("RADLIB_WAV_REF") == "" {
		t.Skip("RADLIB_WAV_REF not set")
	}
	dir := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		var stderr bytes.Buffer
		c := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...)
		c.Stderr = &stderr
		out, err := c.Output()
		if err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, stderr.Bytes())
		}
		return out
	}
	// samples decodes a file with ffmpeg to float64, which holds every
	// sample format exactly.
	samples := func(path string) []float64 {
		raw := run("-i", path, "-f", "f64le", "-c:a", "pcm_f64le", "-")
		out := make([]float64, len(raw)/8)
		for i := range out {
			out[i] = math.Float64frombits(binary.LittleEndian.Uint64(raw[8*i:]))
		}
		return out
	}
	check := func(t *testing.T, path string) *Reader {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewReader(bytes.NewReader(b), nil)
		if err != nil {
			t.Fatal(err)
		}
		want := samples(path)
		ch := r.Format().Channels
		if got := r.Length() * int64(ch); got != int64(len(want)) {
			t.Fatalf("%d samples, ffmpeg has %d", got, len(want))
		}
		fl := readAll(t, r.ReadFloat32, ch)
		for i, v := range fl {
			if v != float32(want[i]) {
				t.Fatalf("sample %d = %v, ffmpeg has %v", i, v, want[i])
			}
		}
		if !r.Format().Float {
			r.SeekFrame(0)
			scale := math.Ldexp(1, r.Format().BitsPerSample-1)
			for i, v := range readAll(t, r.ReadInt32, ch) {
				if float64(v) != want[i]*scale {
					t.Fatalf("sample %d = %v, ffmpeg has %v", i, v, want[i]*scale)
				}
			}
		}
		return r
	}

	for _, codec := range []string{"pcm_u8", "pcm_s16le", "pcm_s24le", "pcm_s32le", "pcm_f32le", "pcm_f64le", "pcm_alaw", "pcm_mulaw"} {
		for _, layout := range []string{"mono", "stereo", "5.1", "5.1(side)", "7.1"} {
			for _, rf64 := range []string{"never", "always"} {
				t.Run(fmt.Sprintf("read %s %s %s", codec, layout, rf64), func(t *testing.T) {
					path := filepath.Join(dir, "in.wav")
					run("-f", "lavfi", "-i", "anoisesrc=d=0.4:r=44100:seed=5", "-af", "aformat=channel_layouts="+layout,
						"-c:a", codec, "-rf64", rf64, path)
					f := check(t, path).Format()
					want := map[string]audio.Layout{"mono": 4, "stereo": 3, "5.1": 0x3f, "5.1(side)": 0x60f, "7.1": 0x63f}[layout]
					if f.Layout != want || f.SampleRate != 44100 {
						t.Errorf("format %+v", f)
					}
				})
			}
		}
	}
	t.Run("read pipe", func(t *testing.T) {
		path := filepath.Join(dir, "pipe.wav")
		if err := os.WriteFile(path, run("-f", "lavfi", "-i", "anoisesrc=d=0.4", "-bitexact", "-f", "wav", "-"), 0o600); err != nil {
			t.Fatal(err)
		}
		check(t, path)
	})

	rng := rand.New(rand.NewPCG(3, 4))
	for _, f := range []audio.Format{
		{SampleRate: 8000, Channels: 1, BitsPerSample: 8},
		{SampleRate: 44100, Channels: 2, BitsPerSample: 16},
		{SampleRate: 44100, Channels: 2, BitsPerSample: 20},
		{SampleRate: 96000, Channels: 2, BitsPerSample: 24},
		{SampleRate: 48000, Channels: 1, BitsPerSample: 32},
		{SampleRate: 48000, Channels: 2, Float: true},
		{SampleRate: 48000, Channels: 6, BitsPerSample: 64, Float: true},
		{SampleRate: 48000, Channels: 6, BitsPerSample: 16},
		{SampleRate: 48000, Channels: 6, BitsPerSample: 24, Layout: audio.Stereo | audio.FrontCenter | audio.LowFrequency | audio.SideLeft | audio.SideRight},
	} {
		for _, large := range []bool{false, true} {
			t.Run(fmt.Sprintf("write %+v %v", f, large), func(t *testing.T) {
				path := filepath.Join(dir, "out.wav")
				out, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				defer out.Close()
				w, err := NewWriter(out, f, &WriterOptions{Large: large})
				if err != nil {
					t.Fatal(err)
				}
				src := make([]float32, 5001*f.Channels)
				for i := range src {
					src[i] = rng.Float32()*2 - 1
				}
				if err := w.WriteFloat32(src); err != nil {
					t.Fatal(err)
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				check(t, path)
				for i, v := range samples(path) {
					step := 0.0
					if !f.Float {
						step = math.Ldexp(1, 1-f.BitsPerSample)
					}
					if math.Abs(v-float64(src[i])) > step {
						t.Fatalf("sample %d: ffmpeg reads %v, wrote %v", i, v, src[i])
					}
				}
				probe, err := exec.Command("ffprobe", "-v", "warning", "-show_entries", "stream=channel_layout,bits_per_raw_sample", "-of", "csv=p=0", path).CombinedOutput()
				if err != nil {
					t.Fatal(err)
				}
				want := map[audio.Layout]string{0: map[int]string{1: "mono", 2: "stereo", 6: "5.1"}[f.Channels], 0x60f: "5.1(side)"}[f.Layout]
				if got := strings.Split(strings.TrimSpace(string(probe)), ",")[0]; got != want && !(f.Channels < 3 && got == "unknown") {
					t.Errorf("ffprobe says %q, want %q", probe, want)
				}
			})
		}
	}
}
