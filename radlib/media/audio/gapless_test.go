package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aac"
	"git.radon.win/radon/radgo/radlib/media/alac"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/demux"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/mp3"
	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/media/opus"
	"git.radon.win/radon/radgo/radlib/media/vorbis"
)

// openTrack opens the first track of d.
func openTrack(d media.Demuxer) (audio.Decoder, error) {
	switch d.Tracks()[0].Codec {
	case media.CodecOpus:
		return opus.NewTrackReader(d, 0, nil)
	case media.CodecVorbis:
		return vorbis.NewTrackReader(d, 0, nil)
	case media.CodecMP3:
		return mp3.NewTrackReader(d, 0, nil)
	case media.CodecFLAC:
		return flac.NewTrackReader(d, 0, nil)
	case media.CodecALAC:
		return alac.NewTrackReader(d, 0, nil)
	}
	return aac.NewTrackReader(d, 0, nil)
}

// readFrames reads d to its end.
func readFrames(t *testing.T, d audio.Decoder) []float32 {
	t.Helper()
	var out []float32
	buf := make([]float32, 4096*d.Format().Channels)
	for {
		n, err := d.ReadFloat32(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// coarse is a track whose times are in milliseconds.
type coarse struct {
	track media.Track
	ps    []media.Packet
}

func (c *coarse) Tracks() []media.Track { return []media.Track{c.track} }

func (c *coarse) ReadPacket() (media.Packet, error) {
	if len(c.ps) == 0 {
		return media.Packet{}, io.EOF
	}
	p := c.ps[0]
	c.ps = c.ps[1:]
	return p, nil
}

// TestPadding has containers that round the times to milliseconds, but say
// exactly how much of the last packet is padding.
func TestPadding(t *testing.T) {
	for _, name := range []string{"../opus/testdata/a.opus", "../vorbis/testdata/stereo.ogg"} {
		track := func(padding time.Duration) *coarse {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			r, err := ogg.NewReader(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			c := &coarse{track: r.Tracks()[0]}
			ms := func(n int64) int64 { return media.ToDuration(n, c.track.Timescale).Milliseconds() }
			for {
				p, err := r.ReadPacket()
				if err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				p.Data = bytes.Clone(p.Data)
				p.PTS, p.DTS, p.Duration = ms(p.PTS), ms(p.DTS), ms(p.Duration)
				c.ps = append(c.ps, p)
			}
			c.track.Timescale, c.track.Duration = 1000, 0
			last := &c.ps[len(c.ps)-1]
			last.Duration, last.Padding = 0, padding
			if padding > 0 {
				last.Duration = 1
			}
			return c
		}
		open := func(padding time.Duration) []float32 {
			d, err := openTrack(track(padding))
			if err != nil {
				t.Fatal(err)
			}
			return readFrames(t, d)
		}
		d, err := openTrack(track(0))
		if err != nil {
			t.Fatal(err)
		}
		f := d.Format()
		full := readFrames(t, d)
		for _, cut := range []int{1, 77, 100} {
			got := open(media.ToDuration(int64(cut), int64(f.SampleRate)))
			if n := (len(full) - len(got)) / f.Channels; n != cut {
				t.Errorf("%s: %d frames less, want %d", name, n, cut)
			}
		}
	}
}

// TestGaplessFiles checks with files of ffmpeg and mkvmerge that a decoder
// gives as many frames as went into the encoder, each at its place, where the
// file says enough for that. RADLIB_GAPLESS_REF=1 runs it.
func TestGaplessFiles(t *testing.T) {
	if os.Getenv("RADLIB_GAPLESS_REF") == "" {
		t.Skip("RADLIB_GAPLESS_REF is not set")
	}
	dir := t.TempDir()
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	in := filepath.Join(dir, "in.raw")
	src := "aevalsrc=0.4*sin(2*PI*(300+200*t)*t)|0.3*sin(2*PI*900*t):s=48000:d=1.23456"
	run("ffmpeg", "-v", "error", "-f", "lavfi", "-i", src, "-f", "f32le", in)
	raw, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]float32, len(raw)/4)
	if _, err := binary.Decode(raw, binary.LittleEndian, want); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		codec, ext string
		over       int // frames that the file doesn't say are padding, at most
	}{
		{"libmp3lame", "mp3", 0}, {"libmp3lame", "mp4", 0}, {"libmp3lame", "mkv", 0},
		{"aac", "m4a", 0}, {"aac", "mkv", 1023}, // the file has no padding
		{"libopus", "opus", 0}, {"libopus", "mp4", 0}, {"libopus", "mkv", 0}, {"libopus", "opus.mka", 0},
		{"libvorbis", "ogg", 0}, {"libvorbis", "mkv", 48}, // milliseconds
		{"alac", "m4a", 0}, {"alac", "mkv", 0},
		{"flac", "flac", 0}, {"flac", "ogg", 0}, {"flac", "mp4", 0}, {"flac", "mkv", 0},
	} {
		t.Run(c.codec+"."+c.ext, func(t *testing.T) {
			name := filepath.Join(dir, c.codec+"."+c.ext)
			if filepath.Ext(name) == ".mka" {
				run("mkvmerge", "-q", "-o", name, name[:len(name)-4])
			} else {
				run("ffmpeg", "-v", "error", "-f", "f32le", "-ar", "48000", "-ac", "2", "-i", in, "-c:a", c.codec, "-b:a", "128k", name)
			}
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var r audio.Decoder
			switch c.ext {
			case "mp3":
				r, err = mp3.NewReader(f, nil)
			case "flac":
				r, err = flac.NewReader(f, nil)
			default:
				d, derr := demux.Open(f)
				if derr != nil {
					t.Fatal(derr)
				}
				r, err = openTrack(d)
			}
			if err != nil {
				t.Fatal(err)
			}
			got := readFrames(t, r)
			if over := (len(got) - len(want)) / 2; over < 0 || over > c.over {
				t.Errorf("%d frames too many", over)
			}
			best, late := 0., 0
			for d := -2500; d <= 2500; d++ {
				var sum float64
				for i := 3000; i < 30000; i++ {
					sum += float64(want[2*i]) * float64(got[2*(i+d)])
				}
				if sum > best {
					best, late = sum, d
				}
			}
			if late != 0 {
				t.Errorf("%d frames late", late)
			}
		})
	}
}

// overPadded says of every packet that it is nothing but padding, for longer
// than a time.Duration can be rounded.
type overPadded struct{ media.Demuxer }

func (o overPadded) ReadPacket() (media.Packet, error) {
	p, err := o.Demuxer.ReadPacket()
	p.Padding = math.MaxInt64
	return p, err
}

func TestHugePadding(t *testing.T) {
	for _, name := range []string{"../opus/testdata/a.opus", "../vorbis/testdata/stereo.ogg", "../aac/testdata/lc.m4a", "../matroska/testdata/gst.mkv"} {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		d, err := demux.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		dm := overPadded{d}
		var r audio.Decoder
		if name == "../matroska/testdata/gst.mkv" {
			r, err = mp3.NewTrackReader(dm, 0, nil)
		} else {
			r, err = openTrack(dm)
		}
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]float32, 4096*r.Format().Channels)
		for {
			if _, err := r.ReadFloat32(buf); err == io.EOF {
				break
			} else if err != nil && !errors.Is(err, audio.ErrDamaged) {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
}
