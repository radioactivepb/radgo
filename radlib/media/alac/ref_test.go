package alac

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

func readAll(t *testing.T, r *Reader) []int32 {
	t.Helper()
	var out []int32
	buf := make([]int32, 5000*r.f.Channels)
	for {
		n, err := r.ReadInt32(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestReference compares files of FFmpeg's encoder with the samples that
// went in.
func TestReference(t *testing.T) {
	if os.Getenv("RADLIB_ALAC_REF") == "" {
		t.Skip("RADLIB_ALAC_REF is not set")
	}
	sounds := map[string]string{
		"music": "aevalsrc=exprs='0.4*sin(2*PI*440*t+3*sin(5*t))+0.2*sin(2*PI*3000*t)+0.05*random(0)|0.4*sin(2*PI*445*t)+0.1*random(1)'",
		"noise": "aevalsrc=exprs='1.9*random(0)-1|1.9*random(1)-1'",
		"quiet": "aevalsrc=exprs='0.0001*sin(2*PI*100*t)*gt(sin(t*20)\\,0)|0'",
	}
	for name, src := range sounds {
		for _, rate := range []int{8000, 44100, 96000, 192000} {
			t.Run(fmt.Sprint(name, rate), func(t *testing.T) {
				t.Parallel()
				compare(t, name, src, rate)
			})
		}
	}
}

func compare(t *testing.T, name, src string, rate int) {
	dir := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		out, err := exec.Command("ffmpeg", append([]string{"-loglevel", "error", "-y"}, args...)...).Output()
		if err != nil {
			t.Fatal(args, err)
		}
		return out
	}
	i := rate / 1000
	for _, ch := range []string{"mono", "stereo", "3.0", "4.0", "5.0", "5.1", "6.1(back)", "7.1(wide)"} {
		for _, depth := range []string{"s16p", "s32p"} {
			ext := []string{"m4a", "mov", "mka", "caf"}[i%4]
			i++
			file := filepath.Join(dir, "a."+ext)
			pcm := filepath.Join(dir, "a.wav")
			out := "pcm_s16le"
			if depth == "s32p" {
				out = "pcm_s24le"
			}
			run("-f", "lavfi", "-i", fmt.Sprintf("%s:s=%d:d=0.7", src, rate), "-af", "aformat=channel_layouts="+ch, "-c:a", out, pcm)
			run("-i", pcm, "-c:a", "alac", "-sample_fmt", depth, file)
			want := run("-i", file, "-f", "s32le", "-c:a", "pcm_s32le", "-")
			src := run("-i", pcm, "-f", "s32le", "-c:a", "pcm_s32le", "-")
			if !bytes.HasPrefix(want, src) {
				t.Fatal("FFmpeg does not give back what went in")
			}
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var r *Reader
			if ext == "mka" {
				d, err := matroska.NewReader(bytes.NewReader(b))
				if err != nil {
					t.Fatal(err)
				}
				r, err = NewTrackReader(d, 0, nil)
				if err != nil {
					t.Fatal(err)
				}
			} else if r, err = NewReader(bytes.NewReader(b), nil); err != nil {
				t.Fatal(name, rate, ch, depth, ext, err)
			}
			got := readAll(t, r)
			if ext == "caf" { // FFmpeg counts the last packet as full there
				got = got[:min(len(got), len(want)/4)]
			}
			if len(got) != len(want)/4 {
				t.Errorf("%s %d %s %s %s: %d samples of %d, length %d", name, rate, ch, depth, ext, len(got), len(want)/4, r.Length())
				continue
			}
			shift := 32 - r.f.BitsPerSample
			for i := range got {
				if w := int32(binary.LittleEndian.Uint32(want[4*i:])); got[i]<<shift != w {
					t.Errorf("%s %d %s %s %s: sample %d is %#x, not %#x", name, rate, ch, depth, ext, i, got[i]<<shift, w)
					break
				}
			}
			checkSeeks(t, r, got)
		}
	}
}

func checkSeeks(t *testing.T, r *Reader, want []int32) {
	t.Helper()
	ch := r.f.Channels
	frames := len(want) / ch
	buf := make([]float32, 64*ch)
	scale := 1 / float32(int64(1)<<(r.f.BitsPerSample-1))
	for range 20 {
		at := rand.IntN(frames)
		if err := r.SeekFrame(int64(at)); err != nil {
			t.Fatal(err)
		}
		n, err := audio.ReadFull(r, buf)
		if n == 0 || err != nil && err != io.EOF {
			t.Fatalf("at %d of %d: %d samples, %v", at, frames, n, err)
		}
		for i, v := range buf[:min(n, len(want)-at*ch)] {
			if v != float32(want[at*ch+i])*scale {
				t.Errorf("another sample at %d after a seek to %d", i, at)
				return
			}
		}
	}
}
