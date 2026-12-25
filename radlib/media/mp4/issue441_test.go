package mp4

import (
	"bytes"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// Sound is written with the sample rate as the timescale, whatever the
// packets come with: players count the priming samples to skip in ticks,
// so with a nanosecond timescale ffmpeg skipped whole files (#441).
func TestAudioTimescale(t *testing.T) {
	const n = 150
	for _, c := range []struct {
		name         string
		codec        string
		private      []byte
		rate, frame  int64
		delay, scale int64
	}{
		{"opus ns", media.CodecOpus, nil, 48000, 960, 312, 1e9},
		{"opus ms", media.CodecOpus, nil, 48000, 960, 312, 1000},
		{"opus", media.CodecOpus, nil, 48000, 960, 312, 48000},
		{"aac ns", media.CodecAAC, []byte{0x12, 0x10}, 44100, 1024, 1024, 1e9},
		{"aac movie", media.CodecAAC, []byte{0x12, 0x10}, 44100, 1024, 1024, 90000},
	} {
		for _, frag := range []bool{false, true} {
			f, err := os.Create(filepath.Join(t.TempDir(), "a.mp4"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			w := NewWriter(f)
			w.Fragmented = frag
			id, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: c.codec, CodecPrivate: c.private,
				SampleRate: int(c.rate), Channels: 2, CodecDelay: c.delay, Timescale: c.scale})
			if err != nil {
				t.Fatal(err)
			}
			in := func(samples int64) int64 {
				return int64(math.Round(float64(samples) * float64(c.scale) / float64(c.rate)))
			}
			for i := range int64(n) {
				at := in(i * c.frame)
				p := media.Packet{Track: id, PTS: at, DTS: at, Duration: in((i+1)*c.frame) - at, Data: []byte{byte(i), 1, 2, 3}}
				if err := w.WritePacket(p); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			f.Seek(0, io.SeekStart)
			r, err := NewReader(f)
			if err != nil {
				t.Fatal(err)
			}
			tr := r.Tracks()[0]
			if tr.Timescale != c.rate || tr.CodecDelay != c.delay {
				t.Errorf("%s frag=%v: timescale %d, delay %d, want %d and %d", c.name, frag, tr.Timescale, tr.CodecDelay, c.rate, c.delay)
			}
			off := c.rate/(2*c.scale) + 1 // half a tick of the packets, and rounding
			if c.scale == c.rate {
				off = 0
			}
			for i := range int64(n) {
				p, err := r.ReadPacket()
				if err != nil {
					t.Fatalf("%s frag=%v packet %d: %v", c.name, frag, i, err)
				}
				if d := p.PTS - i*c.frame; d < -off || d > off || int64(p.Data[0]) != i {
					t.Fatalf("%s frag=%v packet %d: PTS %d, want %d", c.name, frag, i, p.PTS, i*c.frame)
				}
				if d := p.Duration - c.frame; d < -2*off || d > 2*off {
					t.Fatalf("%s frag=%v packet %d: duration %d, want %d", c.name, frag, i, p.Duration, c.frame)
				}
			}
		}
	}
}

func TestTrackTicks(t *testing.T) {
	ns := &wtrack{in: 1e9, scale: 192000}
	for _, c := range [][2]int64{
		{0, 0}, {1e9, 192000}, {5208, 1}, {2604, 0}, {2605, 1}, {-1e9, -192000}, {-5208, -1},
		{1000 * 86400 * 1e9, 1000 * 86400 * 192000}, // 1000 days
	} {
		if got := ns.ticks(c[0]); got != c[1] {
			t.Errorf("ticks(%d) = %d, want %d", c[0], got, c[1])
		}
	}
	same := &wtrack{in: 48000, scale: 48000}
	if got := same.ticks(math.MaxInt64); got != math.MaxInt64 {
		t.Errorf("same timescale: %d", got)
	}
}

// TestFFmpegAudioTimescale has ffmpeg count the samples it decodes.
// RADLIB_MP4_REF=1 enables it.
func TestFFmpegAudioTimescale(t *testing.T) {
	if os.Getenv("RADLIB_MP4_REF") == "" {
		t.Skip("RADLIB_MP4_REF not set")
	}
	dir := t.TempDir()
	for _, codec := range []string{"libopus", "aac", "libmp3lame", "flac"} {
		src := filepath.Join(dir, codec+".mka")
		if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=440:duration=2:sample_rate=48000", "-c:a", codec, src).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", codec, err, out)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, scale := range []int64{1000, 48000, 1e6, 1e9} {
			for _, frag := range []bool{false, true} {
				r, err := matroska.NewReader(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				tr := r.Tracks()[0]
				in := tr.Timescale
				tr.Timescale = scale
				out := filepath.Join(dir, "out.mp4")
				f, err := os.Create(out)
				if err != nil {
					t.Fatal(err)
				}
				w := NewWriter(f)
				w.Fragmented = frag
				id, err := w.AddTrack(tr)
				if err != nil {
					t.Fatal(err)
				}
				for {
					p, err := r.ReadPacket()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					p.Track = id
					p.PTS, p.DTS, p.Duration = p.PTS*scale/in, p.DTS*scale/in, p.Duration*scale/in
					if err := w.WritePacket(p); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				f.Close()
				decodeClean(t, out)
				pcm, err := exec.Command("ffmpeg", "-v", "error", "-i", out, "-f", "s16le", "-ac", "1", "-").Output()
				if err != nil {
					t.Fatal(err)
				}
				// The encoder's padding at the end, and for MP3 in
				// fragments its priming, are left in.
				if n := len(pcm) / 2; n < 96000 || n > 96000+2*1152 {
					t.Errorf("%s, timescale %d, frag=%v: ffmpeg decodes %d samples, want about 96000", codec, scale, frag, n)
				}
			}
		}
	}
}
