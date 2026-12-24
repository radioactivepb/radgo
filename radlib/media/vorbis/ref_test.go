package vorbis

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// ffmpeg decodes a file with one of the two Vorbis decoders of FFmpeg: its
// own, vorbis, or that of Xiph.Org, libvorbis, which FFmpeg reads as 16-bit
// integers.
func ffmpeg(t *testing.T, decoder, path string) []float32 {
	t.Helper()
	out := filepath.Join(t.TempDir(), "x.f32")
	cmd := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-y", "-c:a", decoder, "-i", path, "-f", "f32le", "-c:a", "pcm_f32le", out)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("ffmpeg with %s: %v\n%s", decoder, err, msg)
	}
	b, _ := os.ReadFile(out)
	pcm := make([]float32, len(b)/4)
	for i := range pcm {
		pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return pcm
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	var stderr bytes.Buffer
	c := exec.Command(name, args...)
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, stderr.Bytes())
	}
}

// difference returns the largest difference between two decodes. With
// clip the second one has 16 bits.
func difference(got, want []float32, clip bool) (top float64, at int) {
	for i := range min(len(got), len(want)) {
		g := float64(got[i])
		if clip {
			g = min(max(g, -1), 32767./32768)
		}
		if d := math.Abs(g - float64(want[i])); !(d <= top) {
			top, at = d, i
		}
	}
	return top, at
}

// TestFFmpeg compares with FFmpeg, on files that it encodes with libvorbis
// and with its own encoder. RADLIB_VORBIS_REF=1 enables it.
func TestFFmpeg(t *testing.T) {
	if os.Getenv("RADLIB_VORBIS_REF") == "" {
		t.Skip("RADLIB_VORBIS_REF not set")
	}
	for _, rate := range []int{8000, 11025, 16000, 22050, 32000, 44100, 48000, 96000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			t.Parallel()
			testFFmpeg(t, rate)
		})
	}
}

func testFFmpeg(t *testing.T, rate int) {
	path := filepath.Join(t.TempDir(), "x.ogg")
	{
		for _, ch := range []int{1, 2, 3, 4, 5, 6, 7, 8} {
			for _, opt := range [][]string{
				{"-q:a", "0.1"}, {"-q:a", "3"}, {"-q:a", "10"}, {"-b:a", "64k", "-minrate", "64k", "-maxrate", "64k"},
				{"-c:a", "vorbis", "-strict", "-2"},
			} {
				own := len(opt) == 4 && opt[0] == "-c:a"
				if ch > 2 && rate != 48000 || opt[0] == "-b:a" && (rate != 44100 || ch > 2) || own && ch != 2 {
					continue
				}
				name := fmt.Sprintf("%d Hz, %d channels, %s", rate, ch, strings.Join(opt, " "))
				var parts []string
				for i := range ch {
					// Beats make short blocks, and each channel is different.
					parts = append(parts, fmt.Sprintf("0.3*sin(2*PI*%d*t)+0.4*(random(%d)-0.5)*exp(-%d*mod(t\\,0.%d))", 440+110*i, i, 20+5*i, 17+3*i))
				}
				layout := []string{"mono", "stereo", "3.0", "quad", "5.0", "5.1", "6.1", "7.1"}[ch-1]
				args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", fmt.Sprintf("aevalsrc=exprs=%s:s=%d:d=2:c=%s", strings.Join(parts, "|"), rate, layout)}
				if !own {
					args = append(args, "-c:a", "libvorbis")
				}
				run(t, "ffmpeg", append(append(args, opt...), path)...)
				length, decoders := int64(2*rate), []string{"vorbis", "libvorbis"}
				if own {
					// FFmpeg's decoder does not agree with libvorbis on what
					// its own encoder writes, and that does not cut the end.
					length, decoders = -1, decoders[1:]
				}
				compare(t, name, path, length, 2e-6, decoders...)
			}
		}
	}
}

// TestFFmpegSynth compares with libvorbis on random streams. FFmpeg's own
// decoder refuses most of them.
func TestFFmpegSynth(t *testing.T) {
	if os.Getenv("RADLIB_VORBIS_REF") == "" {
		t.Skip("RADLIB_VORBIS_REF not set")
	}
	for part := range uint64(4) {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "x.ogg")
			for seed := part; seed < 240; seed += 4 {
				track, ps := newSynth(seed, 1+int(seed/4%8)).stream(t, 30)
				if err := os.WriteFile(path, oggFile(t, track, ps, 0), 0o600); err != nil {
					t.Fatal(err)
				}
				compare(t, fmt.Sprintf("random stream %d", seed), path, -1, 0, "libvorbis")
			}
		})
	}
}

func compare(t *testing.T, name, path string, length int64, limit float64, decoders ...string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	got, errs := decodeAll(t, r)
	if errs != 0 {
		t.Errorf("%s: %d errors", name, errs)
	}
	peak := 1.0
	for _, v := range got {
		peak = max(peak, math.Abs(float64(v)))
	}
	line := fmt.Sprintf("%-50s %7d samples, peak %.2f", name, len(got), peak)
	bad := r.Length() != int64(len(got)/r.f.Channels) || length >= 0 && r.Length() != length
	for _, decoder := range decoders {
		want := ffmpeg(t, decoder, path)
		lib := decoder == "libvorbis"
		if lib {
			// FFmpeg leaves the channels of libvorbis in their order.
			ch := r.f.Channels
			mixed := make([]float32, len(want))
			for i := range mixed {
				mixed[i] = want[i-i%ch+int(r.order[i%ch])]
			}
			want = mixed
		}
		top, at := difference(got, want, lib)
		line += fmt.Sprintf(", %s %.1e", decoder, top/peak)
		if missing := len(got) - len(want); missing != 0 && (limit > 0 || missing < 0 || missing > 4096*r.f.Channels) {
			// FFmpeg loses the last packet of a few random streams.
			line += fmt.Sprintf(" (%d samples)", len(want))
			bad = true
		}
		if lib && top > 2.1/32768 || !lib && !(top/peak <= limit) {
			line += fmt.Sprintf(" at %d", at)
			bad = true
		}
	}
	if bad {
		t.Error(line)
	} else {
		t.Log(line)
	}
}

func decodeAll(t testing.TB, r audio.Source) (pcm []float32, damaged int) {
	t.Helper()
	buf := make([]float32, 8192*r.Format().Channels)
	for {
		n, err := r.ReadFloat32(buf)
		if n%r.Format().Channels != 0 || err != nil && n != 0 {
			t.Fatalf("%d samples and %v", n, err)
		}
		pcm = append(pcm, buf[:n]...)
		if err != nil {
			if isDamage(err) {
				damaged++
				continue
			}
			if !isEOF(err) {
				t.Fatal(err)
			}
			return pcm, damaged
		}
	}
}
