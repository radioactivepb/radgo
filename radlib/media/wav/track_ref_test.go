package wav_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// TestFFmpegTracks compares NewTrackReader with FFmpeg on the uncompressed
// sound that it writes into containers. Set RADLIB_WAV_REF to run it; it
// needs ffmpeg in PATH.
func TestFFmpegTracks(t *testing.T) {
	if os.Getenv("RADLIB_WAV_REF") == "" {
		t.Skip("set RADLIB_WAV_REF=1 to compare with ffmpeg")
	}
	ffmpeg := func(args ...string) ([]byte, error) {
		var out, fault bytes.Buffer
		cmd := exec.Command("ffmpeg", append([]string{"-nostdin", "-loglevel", "error", "-y"}, args...)...)
		cmd.Stdout, cmd.Stderr = &out, &fault
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("%v: %s", err, fault.String())
		}
		return out.Bytes(), nil
	}
	dir := t.TempDir()
	codecs := []string{"pcm_u8", "pcm_s8", "pcm_s16le", "pcm_s16be", "pcm_s24le", "pcm_s24be", "pcm_s32le", "pcm_s32be",
		"pcm_f32le", "pcm_f32be", "pcm_f64le", "pcm_f64be", "pcm_alaw", "pcm_mulaw"}
	count := map[string]int{}
	for _, ext := range []string{"mov", "mp4", "mka", "caf"} {
		for _, codec := range codecs {
			for _, rate := range []int{8000, 44100, 96000, 192000} {
				for _, channels := range []int{1, 2, 6} {
					name := filepath.Join(dir, fmt.Sprintf("%s_%d_%d.%s", codec, rate, channels, ext))
					source := fmt.Sprintf("aevalsrc=exprs=0.5*sin(2*PI*440*t)|0.4*random(0):s=%d:d=0.3", rate)
					if _, err := ffmpeg("-f", "lavfi", "-i", source, "-ac", fmt.Sprint(channels), "-c:a", codec, name); err != nil {
						continue // FFmpeg does not put this codec there
					}
					// Matroska has no A-law and mu-law of its own.
					if ext == "mka" && (codec == "pcm_alaw" || codec == "pcm_mulaw") {
						continue
					}
					b, err := os.ReadFile(name)
					if err != nil {
						t.Fatal(err)
					}
					r := openTrack(t, name, b, false)
					out, err := ffmpeg("-i", name, "-map", "0:a", "-f", "f64le", "-")
					if err != nil {
						t.Fatal(name, err)
					}
					want := make([]float32, len(out)/8)
					for i := range want {
						want[i] = float32(math.Float64frombits(binary.LittleEndian.Uint64(out[8*i:])))
					}
					if f := r.Format(); f.SampleRate != rate || f.Channels != channels {
						t.Fatal(name, f)
					}
					got, damage := all(t, r)
					if len(got) != len(want) || damage != 0 {
						t.Fatal(name, len(got), "samples, FFmpeg", len(want), "damage", damage)
					}
					for i := range got {
						if got[i] != want[i] {
							t.Fatal(name, "sample", i, got[i], want[i])
						}
					}
					frames := len(want) / channels
					buf := make([]float32, 64*channels)
					for _, frame := range []int{frames / 3, 1, frames - 10, frames / 2, 0, 1023, 1025} {
						if err := r.SeekFrame(int64(frame)); err != nil {
							t.Fatal(name, err)
						}
						n, err := audio.ReadFull(r, buf)
						if err != nil && err != io.EOF || n != min(len(buf), len(want)-frame*channels) {
							t.Fatal(name, "seek", frame, n, err)
						}
						for i, v := range buf[:n] {
							if v != want[frame*channels+i] {
								t.Fatal(name, "seek", frame, "sample", i)
							}
						}
					}
					count[ext+" "+codec]++
				}
			}
		}
	}
	total := 0
	for _, n := range count {
		total += n
	}
	t.Log(total, "files;", count)
}
