package wav_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/caf"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// onlyReader hides Seek.
type onlyInput struct{ r io.Reader }

func (r onlyInput) Read(b []byte) (int, error) { return r.r.Read(b) }

// container opens a file with the package that its name asks for.
func container(t testing.TB, name string, in io.Reader) (media.Demuxer, error) {
	t.Helper()
	switch filepath.Ext(name) {
	case ".caf":
		return caf.NewReader(in)
	case ".mka":
		return matroska.NewReader(in)
	}
	return mp4.NewReader(in)
}

func openTrack(t testing.TB, name string, b []byte, pipe bool) *wav.Reader {
	t.Helper()
	var in io.Reader = bytes.NewReader(b)
	if pipe {
		in = onlyInput{in}
	}
	d, err := container(t, name, in)
	if err != nil {
		t.Fatal(name, err)
	}
	r, err := wav.NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(name, err)
	}
	return r
}

// all reads r to its end and returns how often it reported damage.
func all(t testing.TB, r audio.Source) (pcm []float32, damage int) {
	t.Helper()
	buf := make([]float32, 100*r.Format().Channels+1)
	for {
		n, err := r.ReadFloat32(buf)
		if n%r.Format().Channels != 0 || (n == 0) == (err == nil) {
			t.Fatal(n, err)
		}
		pcm = append(pcm, buf[:n]...)
		switch {
		case err == io.EOF:
			return pcm, damage
		case errors.Is(err, audio.ErrDamaged):
			damage++
		case err != nil:
			t.Fatal(err)
		}
		if len(pcm) > 1<<22 || damage > 1<<12 {
			t.Fatal("no end")
		}
	}
}

func tone(frame, channel, rate int) float64 {
	x := 2 * math.Pi * float64(frame) / float64(rate)
	if channel == 0 {
		return 0.5 * math.Sin(440*x)
	}
	return 0.4 * math.Sin(660*x)
}

var trackFiles = []struct {
	name         string
	rate, frames int
	bits         int
	float        bool
	within       float64
}{
	{"testdata/s16.mka", 44100, 4410, 16, false, 2.0 / (1 << 15)},
	{"testdata/s24be.mov", 48000, 4800, 24, false, 2.0 / (1 << 23)},
	{"testdata/s16le.mp4", 48000, 4800, 16, false, 2.0 / (1 << 15)},
	{"testdata/s8.mov", 8000, 800, 8, false, 2.0 / (1 << 7)},
	{"testdata/f32le.mov", 8000, 800, 32, true, 1e-6},
	{"testdata/ulaw.mov", 8000, 800, 16, false, 0.02},
	{"../caf/testdata/s16.caf", 48000, 4800, 16, false, 2.0 / (1 << 15)},
	{"../caf/testdata/s24be.caf", 48000, 2400, 24, false, 2.0 / (1 << 23)},
	{"../caf/testdata/f32.caf", 48000, 2400, 32, true, 1e-6},
	{"../caf/testdata/s8.caf", 48000, 2400, 8, false, 2.0 / (1 << 7)},
	{"../caf/testdata/ulaw.caf", 48000, 2400, 16, false, 0.02},
}

func TestTrack(t *testing.T) {
	for _, c := range trackFiles {
		b, err := os.ReadFile(c.name)
		if err != nil {
			t.Fatal(err)
		}
		r := openTrack(t, c.name, b, false)
		f := r.Format()
		if f.SampleRate != c.rate || f.Channels != 2 || f.Layout != audio.FrontLeft|audio.FrontRight || f.BitsPerSample != c.bits || f.Float != c.float {
			t.Fatalf("%s: %+v", c.name, f)
		}
		if l := r.Length(); l != int64(c.frames) {
			t.Fatal(c.name, "length", l)
		}
		pcm, damage := all(t, r)
		if len(pcm) != 2*c.frames || damage != 0 {
			t.Fatal(c.name, len(pcm)/2, "frames,", damage, "times damaged")
		}
		for i, v := range pcm {
			if want := tone(i/2, i%2, c.rate); math.Abs(float64(v)-want) > c.within {
				t.Fatalf("%s: sample %d is %v, not %v", c.name, i, v, want)
			}
		}

		// Seeking gives the same samples.
		buf := make([]float32, 2*50)
		for _, frame := range []int{0, 1, 17, c.frames / 2, 1023, 1024, 1025, c.frames - 1, c.frames, c.frames + 100000, math.MaxInt32, 3, 0} {
			if err := r.SeekFrame(int64(frame)); err != nil {
				t.Fatal(c.name, frame, err)
			}
			n, err := audio.ReadFull(r, buf)
			want := pcm[min(2*int64(frame), int64(len(pcm))):]
			want = want[:min(len(want), len(buf))]
			if n != len(want) || n < len(buf) && err != io.EOF || n == len(buf) && err != nil {
				t.Fatal(c.name, "seek to", frame, n, err)
			}
			for i, v := range buf[:n] {
				if v != want[i] {
					t.Fatal(c.name, "seek to", frame, "sample", i, v, want[i])
				}
			}
		}
		if err := r.SeekFrame(math.MaxInt64); err != nil {
			t.Fatal(c.name, err)
		}
		if n, err := r.ReadFloat32(buf); n != 0 || err != io.EOF {
			t.Fatal(c.name, n, err)
		}
		if err := r.SeekFrame(-1); err == nil {
			t.Fatal(c.name, "negative frame")
		}

		// Without Seek, where the container can be read so.
		in := onlyInput{bytes.NewReader(b)}
		d, err := container(t, c.name, in)
		if err != nil {
			continue // an MP4 file with its index behind the samples
		}
		r, err = wav.NewTrackReader(d, 1, nil)
		if err != nil {
			continue
		}
		if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
			t.Fatal(c.name, err)
		}
		if again, _ := all(t, r); len(again) != len(pcm) {
			t.Fatal(c.name, "without Seek", len(again))
		}
	}
}

// packets is a Demuxer and Seeker over packets in memory.
type packets struct {
	track  media.Track
	list   []media.Packet
	i      int
	errors map[int]error
}

func (p *packets) Tracks() []media.Track { return []media.Track{p.track} }

func (p *packets) ReadPacket() (media.Packet, error) {
	if p.i >= len(p.list) {
		return media.Packet{}, io.EOF
	}
	p.i++
	if err := p.errors[p.i-1]; err != nil {
		return media.Packet{}, err
	}
	return p.list[p.i-1], nil
}

func (p *packets) Seek(_ int, t time.Duration) error {
	p.i = 0
	for i, x := range p.list {
		if media.ToDuration(x.PTS, p.track.Timescale) <= t {
			p.i = i
		}
	}
	return nil
}

// numbered makes mono 16-bit packets of the given size, whose samples count
// the frames from 0; a time is given in the track's ticks.
func numbered(rate, scale, size int, at ...int) *packets {
	p := &packets{track: media.Track{ID: 1, Kind: media.KindAudio, Codec: media.CodecPCM, SampleRate: rate, Channels: 1,
		Timescale: int64(scale), PCM: media.PCMFormat{BitsPerSample: 16}}}
	for _, start := range at {
		var data []byte
		for i := range size {
			data = binary.LittleEndian.AppendUint16(data, uint16(start+i))
		}
		p.list = append(p.list, media.Packet{Track: 1, PTS: int64(math.Round(float64(start) * float64(scale) / float64(rate))), Data: data, Key: true})
	}
	return p
}

// ints reads to the end and returns the samples and the damage reports.
func ints(t *testing.T, r *wav.Reader) (pcm []int32, damage int) {
	t.Helper()
	buf := make([]int32, 77)
	for {
		n, err := r.ReadInt32(buf)
		pcm = append(pcm, buf[:n]...)
		if err == io.EOF {
			return pcm, damage
		}
		if errors.Is(err, audio.ErrDamaged) {
			damage++
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func counts(t *testing.T, name string, pcm []int32, from int, silent func(int) bool) {
	t.Helper()
	for i, v := range pcm {
		want := int32(int16(from + i))
		if silent != nil && silent(from+i) {
			want = 0
		}
		if v != want {
			t.Fatalf("%s: frame %d holds %d, not %d", name, from+i, v, want)
		}
	}
}

// Times that are rounded to milliseconds, as Matroska's, give exact places.
func TestTrackRoundedTimes(t *testing.T) {
	var at []int
	for i := range 40 {
		at = append(at, i*1024)
	}
	p := numbered(44100, 1000, 1024, at...)
	r, err := wav.NewTrackReader(p, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	pcm, damage := ints(t, r)
	if len(pcm) != 40*1024 || damage != 0 || r.Length() != -1 {
		t.Fatal(len(pcm), damage, r.Length())
	}
	counts(t, "read", pcm, 0, nil)
	for frame := 0; frame < 40*1024; frame += 997 {
		if err := r.SeekFrame(int64(frame)); err != nil {
			t.Fatal(err)
		}
		pcm, damage = ints(t, r)
		if len(pcm) != 40*1024-frame || damage != 0 {
			t.Fatal(frame, len(pcm), damage)
		}
		counts(t, "seek", pcm, frame, nil)
	}
}

func TestTrackGapsAndDamage(t *testing.T) {
	// A packet is missing from 2000 to 3000, and the hidden start is 100.
	p := numbered(8000, 8000, 1000, 0, 1000, 3000, 4000)
	p.track.CodecDelay = 100
	lost := func(i int) bool { return i >= 2000 && i < 3000 }
	r, err := wav.NewTrackReader(p, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	pcm, damage := ints(t, r)
	if len(pcm) != 4900 || damage != 1 {
		t.Fatal(len(pcm), damage)
	}
	counts(t, "gap", pcm, 100, lost)
	for _, frame := range []int{0, 899, 900, 1899, 1900, 2399, 2899, 2900, 4899} {
		if err := r.SeekFrame(int64(frame)); err != nil {
			t.Fatal(err)
		}
		pcm, _ = ints(t, r)
		if len(pcm) != 4900-frame {
			t.Fatal(frame, len(pcm))
		}
		counts(t, "seek into a gap", pcm, 100+frame, lost)
	}

	// A packet that the container reports as broken is silence.
	p = numbered(8000, 8000, 1000, 0, 1000, 2000)
	p.errors = map[int]error{1: &matroska.TrackError{Track: 1, Err: matroska.ErrFormat}}
	r, err = wav.NewTrackReader(p, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	pcm, damage = ints(t, r)
	if len(pcm) != 3000 || damage != 2 { // the packet, and the jump in time
		t.Fatal(len(pcm), damage)
	}
	counts(t, "broken", pcm, 0, func(i int) bool { return i >= 1000 && i < 2000 })

	// An error of the container stays.
	broken := errors.New("broken")
	p = numbered(8000, 8000, 10, 0, 10)
	p.errors = map[int]error{1: broken}
	r, err = wav.NewTrackReader(p, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := audio.ReadFull(r, make([]float32, 100)); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	if _, err := r.ReadFloat32(make([]float32, 100)); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}

func TestTrackRefused(t *testing.T) {
	good := func() *packets { return numbered(8000, 8000, 10, 0) }
	for name, c := range map[string]struct {
		change func(*packets)
		id     int
		want   error
	}{
		"no such track":  {func(*packets) {}, 2, wav.ErrFormat},
		"another codec":  {func(p *packets) { p.track.Codec = media.CodecFLAC }, 1, wav.ErrFormat},
		"no sound track": {func(p *packets) { p.track.Codec = media.CodecFLAC }, 0, wav.ErrFormat},
		"no packets":     {func(p *packets) { p.list = nil }, 0, wav.ErrFormat},
		"no rate":        {func(p *packets) { p.track.SampleRate = 0 }, 0, wav.ErrFormat},
		"no channels":    {func(p *packets) { p.track.Channels = 0 }, 0, wav.ErrFormat},
		"channels":       {func(p *packets) { p.track.Channels = 2000 }, 0, wav.ErrTooLarge},
		"20 bits":        {func(p *packets) { p.track.PCM.BitsPerSample = 20 }, 0, wav.ErrUnsupported},
		"float of 16":    {func(p *packets) { p.track.PCM.Float = true }, 0, wav.ErrUnsupported},
	} {
		p := good()
		c.change(p)
		if _, err := wav.NewTrackReader(p, c.id, nil); !errors.Is(err, c.want) {
			t.Error(name, err)
		}
	}
}

// Sample sizes of 1, as old QuickTime files have them, mean whole frames.
func TestTrackQuickTimeSampleSize(t *testing.T) {
	b, err := os.ReadFile("testdata/s24be.mov")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte("stsz"))
	if i < 0 || binary.BigEndian.Uint32(b[i+8:]) != 6 {
		t.Fatal("no fixed sample size of 6 in the file")
	}
	want, _ := all(t, openTrack(t, "x.mov", b, false))
	binary.BigEndian.PutUint32(b[i+8:], 1)
	got, _ := all(t, openTrack(t, "x.mov", b, false))
	if len(got) != 9600 || len(want) != 9600 {
		t.Fatal(len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatal("sample", i)
		}
	}
}

func FuzzTrack(f *testing.F) {
	for _, c := range trackFiles {
		b, err := os.ReadFile(c.name)
		if err != nil {
			f.Fatal(err)
		}
		// The index of an MP4 file is at its end.
		kind := byte(0)
		switch filepath.Ext(c.name) {
		case ".caf":
			kind = 1
		case ".mka":
			kind = 2
		}
		if len(b) > 8000 {
			continue
		}
		f.Add(b, kind, int64(100))
	}
	f.Fuzz(func(t *testing.T, b []byte, kind byte, frame int64) {
		name := []string{"x.mov", "x.caf", "x.mka"}[kind%3]
		d, err := container(t, name, bytes.NewReader(b))
		if err != nil {
			return
		}
		r, err := wav.NewTrackReader(d, 0, nil)
		if err != nil {
			return
		}
		buf := make([]float32, max(4096, r.Format().Channels))
		read := func() {
			// The gaps of a file can be long, so read only a part.
			for range 2000 {
				n, err := r.ReadFloat32(buf)
				if n%r.Format().Channels != 0 || (n == 0) == (err == nil) {
					t.Fatal(n, err)
				}
				if err != nil && !errors.Is(err, audio.ErrDamaged) {
					return
				}
			}
		}
		read()
		r.Length()
		if err := r.SeekFrame(frame); err == nil {
			read()
		}
	})
}
