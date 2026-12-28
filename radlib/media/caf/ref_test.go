package caf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

func run(t *testing.T, args ...string) []byte {
	t.Helper()
	var out, fault bytes.Buffer
	cmd := exec.Command("ffmpeg", append([]string{"-nostdin", "-loglevel", "error", "-y"}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &fault
	if err := cmd.Run(); err != nil {
		t.Fatal(args, err, fault.String())
	}
	return out.Bytes()
}

// TestFFmpeg compares with FFmpeg on files that it writes. Set
// RADLIB_CAF_REF to run it; it needs ffmpeg in PATH.
func TestFFmpeg(t *testing.T) {
	if os.Getenv("RADLIB_CAF_REF") == "" {
		t.Skip("set RADLIB_CAF_REF=1 to compare with ffmpeg")
	}
	dir := t.TempDir()
	codecs := []string{"pcm_s8", "pcm_s16le", "pcm_s16be", "pcm_s24le", "pcm_s24be", "pcm_s32le", "pcm_s32be",
		"pcm_f32le", "pcm_f32be", "pcm_f64le", "pcm_f64be", "pcm_alaw", "pcm_mulaw", "adpcm_ima_qt", "alac", "libopus", "libmp3lame", "flac"}
	files := 0
	for _, codec := range codecs {
		for _, rate := range []int{8000, 11025, 44100, 48000, 96000, 192000} {
			for _, channels := range []int{1, 2, 6} {
				if codec == "libopus" && (rate != 48000 || channels > 2) || codec == "libmp3lame" && (channels > 2 || rate > 48000) ||
					codec == "adpcm_ima_qt" && channels > 2 || codec == "alac" && rate == 192000 && channels == 6 {
					continue
				}
				src := fmt.Sprintf("aevalsrc=exprs=0.5*sin(2*PI*440*t)|0.4*random(0):s=%d:d=0.3", rate)
				args := []string{"-f", "lavfi", "-i", src, "-ac", fmt.Sprint(channels), "-c:a", codec}
				if codec == "flac" {
					args = append(args, "-sample_fmt", "s16")
				}
				name := filepath.Join(dir, fmt.Sprintf("%s_%d_%d.caf", codec, rate, channels))
				run(t, append(args, name)...)
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				if codec[0] == 'p' {
					// Into a pipe FFmpeg leaves the size of the data open.
					compare(t, name, codec, rate, channels, run(t, append(args, "-f", "caf", "-")...), false)
					files++
				}
				compare(t, name, codec, rate, channels, b, true)
				files++
			}
		}
	}
	t.Log(files, "files")
}

// compare checks one file of FFmpeg.
func compare(t *testing.T, name, codec string, rate, channels int, b []byte, seeking bool) {
	t.Helper()
	var in io.Reader = bytes.NewReader(b)
	if !seeking {
		in = onlyReader{in}
	}
	r, err := NewReader(in)
	if err != nil {
		t.Fatal(name, err)
	}
	track := r.Tracks()[0]
	if track.SampleRate != rate || track.Channels != channels {
		t.Fatal(name, track.SampleRate, track.Channels)
	}
	if codec == "flac" {
		// FFmpeg cannot read all of its own FLAC files, so compare the
		// sound with what it was made from.
		f, err := flac.NewTrackReader(r, 0, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		got := decode(t, f)
		source := fmt.Sprintf("aevalsrc=exprs=0.5*sin(2*PI*440*t)|0.4*random(0):s=%d:d=0.3", rate)
		want := run(t, "-f", "lavfi", "-i", source, "-ac", fmt.Sprint(channels), "-sample_fmt", "s16", "-f", "s16le", "-")
		if len(got) != len(want)/2 {
			t.Fatal(name, len(got), len(want)/2)
		}
		for i, v := range got {
			if w := float32(int16(binary.LittleEndian.Uint16(want[2*i:]))) / 32768; v != w {
				t.Fatal(name, i, v, w)
			}
		}
		return
	}
	file := filepath.Join(t.TempDir(), "x.caf")
	if err := os.WriteFile(file, b, 0o666); err != nil {
		t.Fatal(err)
	}
	all := packets(t, r)
	got := joined(all)
	if want := run(t, "-i", file, "-map", "0:a", "-c", "copy", "-f", "data", "-"); !bytes.Equal(got, want) {
		t.Fatalf("%s: %d bytes of packets, FFmpeg has %d", name, len(got), len(want))
	}
	if codec[0] != 'p' || track.Codec != media.CodecPCM {
		return
	}
	// The samples are what FFmpeg makes of the file.
	want := run(t, "-i", file, "-f", "f64le", "-")
	width := track.PCM.BitsPerSample / 8
	if len(want) != len(got)/width*8 {
		t.Fatal(name, len(want)/8, len(got)/width)
	}
	for i := range len(got) / width {
		if v, w := sample(got[i*width:][:width], track.PCM), math.Float64frombits(binary.LittleEndian.Uint64(want[8*i:])); v != w {
			t.Fatal(name, i, v, w)
		}
	}
}

// TestFFmpegAAC builds a CAF file of AAC, which FFmpeg reads but cannot
// write, and checks that FFmpeg and this package see the same in it.
func TestFFmpegAAC(t *testing.T) {
	if os.Getenv("RADLIB_CAF_REF") == "" {
		t.Skip("set RADLIB_CAF_REF=1 to compare with ffmpeg")
	}
	dir := t.TempDir()
	for _, rate := range []int{8000, 44100, 48000} {
		for _, channels := range []int{1, 2, 6} {
			m4a, name := filepath.Join(dir, "x.m4a"), filepath.Join(dir, "x.caf")
			run(t, "-f", "lavfi", "-i", fmt.Sprintf("aevalsrc=exprs=0.5*sin(2*PI*440*t):s=%d:d=0.5", rate), "-ac", fmt.Sprint(channels), "-c:a", "aac", m4a)
			f, err := os.Open(m4a)
			if err != nil {
				t.Fatal(err)
			}
			d, err := mp4.NewReader(f)
			if err != nil {
				t.Fatal(err)
			}
			config := d.Tracks()[0].CodecPrivate
			var sizes []int
			var payload []byte
			for {
				p, err := d.ReadPacket()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				sizes, payload = append(sizes, len(p.Data)), append(payload, p.Data...)
			}
			f.Close()
			valid := len(sizes)*1024 - 1024
			b := file(desc(float64(rate), "aac ", 0, 0, 1024, uint32(channels), 0), chunk{"kuki", esds(config)}, data(payload), table(sizes, nil, len(sizes), valid, 1024))
			if err := os.WriteFile(name, b, 0o666); err != nil {
				t.Fatal(err)
			}
			r := open(t, b)
			track := r.Tracks()[0]
			if track.Codec != media.CodecAAC || !bytes.Equal(track.CodecPrivate, config) || track.CodecDelay != 1024 {
				t.Fatalf("%+v, config %x", track, config)
			}
			got := packets(t, r)
			if !bytes.Equal(joined(got), payload) || !slices.EqualFunc(got, sizes, func(p media.Packet, n int) bool { return len(p.Data) == n }) {
				t.Fatal("other packets")
			}
			if copied := run(t, "-i", name, "-map", "0:a", "-c", "copy", "-f", "data", "-"); !bytes.Equal(copied, payload) {
				t.Fatal("FFmpeg has other packets", len(copied), len(payload))
			}
			// FFmpeg decodes both to the same sound, apart from the
			// priming that it drops of the MP4 file.
			one, two := run(t, "-i", m4a, "-f", "s16le", "-"), run(t, "-i", name, "-f", "s16le", "-")
			if !bytes.Contains(two, one[:min(len(one), 4000*channels)]) {
				t.Fatal(rate, channels, "FFmpeg decodes the CAF file differently")
			}
		}
	}
}
