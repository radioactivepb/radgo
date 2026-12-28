package alac

import (
	"bytes"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

func open(t *testing.T, name string) *Reader {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(name) == ".mka" {
		d, err := matroska.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewTrackReader(d, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFiles(t *testing.T) {
	left := func(s float64) float64 { return 0.5 * math.Sin(2*math.Pi*440*s) }
	right := func(s float64) float64 { return 0.25 * math.Sin(2*math.Pi*1000*s) }
	low := func(s float64) float64 { return 0.1 * math.Sin(2*math.Pi*50*s) }
	zero := func(float64) float64 { return 0 }
	for _, tt := range []struct {
		name string
		f    audio.Format
		ch   []func(float64) float64
	}{
		{"stereo.m4a", audio.Format{SampleRate: 8000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}, []func(float64) float64{left, right}},
		{"mono24.mka", audio.Format{SampleRate: 8000, Channels: 1, Layout: audio.Mono, BitsPerSample: 24}, []func(float64) float64{left}},
		{"surround.caf", audio.Format{SampleRate: 8000, Channels: 6, Layout: audio.Surround51, BitsPerSample: 16}, []func(float64) float64{left, right, zero, low, left, right}},
	} {
		r := open(t, tt.name)
		if r.Format() != tt.f {
			t.Errorf("%s: %+v", tt.name, r.Format())
		}
		got := readAll(t, r)
		frames := len(got) / tt.f.Channels
		if frames != 12000 || r.Length() != int64(frames) && filepath.Ext(tt.name) != ".caf" {
			t.Errorf("%s: %d frames, length %d", tt.name, frames, r.Length())
		}
		full := float64(int64(1) << (tt.f.BitsPerSample - 1))
		for i, v := range got[:12000*tt.f.Channels] {
			want := tt.ch[i%tt.f.Channels](float64(i/tt.f.Channels) / 8000)
			if d := math.Abs(float64(v)/full - want); d > 1/full {
				t.Fatalf("%s: sample %d is off by %g", tt.name, i, d)
			}
		}
		checkSeeks(t, r, got)
	}
}

// makeSound returns sound with loud, quiet and silent parts.
func makeSound(r *rand.Rand, c config, frames int) []int32 {
	pcm := make([]int32, frames*c.channels)
	level := 0.0
	for i := range pcm {
		if i%500 == 0 {
			level = []float64{0, 0, 1e-5, 0.01, 0.3, 1}[r.IntN(6)]
		}
		full := float64(int64(1)<<(c.depth-1) - 1)
		pcm[i] = int32(math.Round(full * level * (0.8*math.Sin(float64(i)/20) + 0.2*(2*r.Float64()-1))))
	}
	return pcm
}

func randomConfig(r *rand.Rand) config {
	return config{
		frames: []int{4096, 1000, 352, 1}[min(r.IntN(8), 3)], depth: []int{16, 20, 24, 32}[r.IntN(4)],
		factor: uint32(10 + r.IntN(100)), mean: uint32(r.IntN(256)), maxParam: uint8(8 + r.IntN(8)),
		channels: 1 + r.IntN(8), rate: []int{8000, 44100, 192000}[r.IntN(3)],
	}
}

// TestSynthetic decodes streams that use every part of the format.
func TestSynthetic(t *testing.T) {
	for seed := range 300 {
		r := rand.New(rand.NewPCG(uint64(seed), 2))
		c := randomConfig(r)
		d := newDecoder(c)
		for range 4 {
			frames := c.frames
			if r.IntN(3) == 0 {
				frames = 1 + r.IntN(c.frames)
			}
			pcm := makeSound(r, c, frames)
			p := c.packet(r, pcm, false)
			n, err := d.Decode(p)
			if err != nil || n != frames || !slices.Equal(d.pcm[:n*c.channels], pcm) {
				t.Fatalf("seed %d, %+v: %d of %d frames, %v", seed, c, n, frames, err)
			}
			if n, err := d.Decode(p[:len(p)/2]); len(p) > 16 && err == nil {
				t.Fatalf("seed %d: %d frames from half a packet", seed, n)
			}
		}
	}
}

// encodeFile writes a track of packets into a container.
func encodeFile(t testing.TB, r *rand.Rand, c config, pcm []int32, w media.Muxer) {
	t.Helper()
	id, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: media.CodecALAC, CodecPrivate: c.bytes(), Timescale: int64(c.rate), SampleRate: c.rate, Channels: c.channels})
	if err != nil {
		t.Fatal(err)
	}
	for at := 0; at*c.channels < len(pcm); at += c.frames {
		end := min((at+c.frames)*c.channels, len(pcm))
		p := media.Packet{Track: id, PTS: int64(at), DTS: int64(at), Duration: int64(end/c.channels - at), Key: true, Data: c.packet(r, pcm[at*c.channels:end], true)}
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestSyntheticFiles puts such streams in files, and has FFmpeg read them
// with RADLIB_ALAC_REF set.
func TestSyntheticFiles(t *testing.T) {
	seeds := 20
	ref := os.Getenv("RADLIB_ALAC_REF") != ""
	if ref {
		seeds = 150
	}
	refused := 0
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(seed), 3))
		c := randomConfig(r)
		c.frames = max(c.frames, 352)
		pcm := makeSound(r, c, 9000+r.IntN(3000))
		name := filepath.Join(t.TempDir(), "a.m4a")
		f, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		encodeFile(t, r, c, pcm, mp4.NewWriter(f))
		f.Close()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		d, err := NewReader(bytes.NewReader(b), nil)
		if err != nil {
			t.Fatal(seed, err)
		}
		if got := readAll(t, d); !slices.Equal(got, pcm) || d.Length() != int64(len(pcm)/c.channels) {
			t.Fatalf("seed %d, %+v: other samples", seed, c)
		}
		checkSeeks(t, d, pcm)
		if ref {
			var log bytes.Buffer
			cmd := exec.Command("ffmpeg", "-loglevel", "error", "-i", name, "-f", "s32be", "-c:a", "pcm_s32be", "-")
			cmd.Stderr = &log
			out, err := cmd.Output()
			if err != nil {
				t.Errorf("%v %.300s", err, &log)
				continue
			}
			if log.Len() > 0 {
				refused++ // FFmpeg has no code for some packets, most of 32 bits
				continue
			}
			want := make([]byte, 0, len(out))
			for _, v := range pcm {
				v <<= 32 - c.depth
				want = append(want, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
			}
			if !bytes.Equal(out, want) {
				i := 0
				for i < min(len(out), len(want)) && out[i] == want[i] {
					i++
				}
				t.Errorf("seed %d, %+v: FFmpeg has other samples from frame %d of %d on, or %d", seed, c, i/4/c.channels, len(want)/4/c.channels, len(out)/4/c.channels)
			}
		}
	}
	if refused > seeds/4 {
		t.Errorf("FFmpeg refuses %d of %d files", refused, seeds)
	}
}

// TestDamage checks that a broken packet is silence, and reported once.
func TestDamage(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	c := config{frames: 1000, depth: 16, factor: 40, mean: 10, maxParam: 14, channels: 2, rate: 8000}
	pcm := makeSound(r, c, 10000)
	d := &packets{track: media.Track{ID: 1, Codec: media.CodecALAC, CodecPrivate: c.bytes(), Timescale: 8000, Duration: 10000, SampleRate: 8000, Channels: 2}}
	for at := 0; at < 10000; at += 1000 {
		p := media.Packet{Track: 1, PTS: int64(at), Duration: 1000, Data: c.packet(r, pcm[2*at:2*at+2000], true)}
		switch at {
		case 3000, 4000:
			p.Data = p.Data[:3]
		case 7000:
			continue // lost
		}
		d.list = append(d.list, p)
	}
	x, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []int32
	damaged := 0
	buf := make([]int32, 700)
	for {
		n, err := x.ReadInt32(buf)
		got = append(got, buf[:n]...)
		if errors.Is(err, audio.ErrDamaged) {
			damaged++
			continue
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	clear(pcm[6000:10000])
	clear(pcm[14000:16000])
	if damaged != 2 || !slices.Equal(got, pcm) {
		t.Errorf("damage reported %d times, %d samples", damaged, len(got))
	}
}

// packets is a Demuxer of its own.
type packets struct {
	track media.Track
	list  []media.Packet
}

func (d *packets) Tracks() []media.Track { return []media.Track{d.track} }

func (d *packets) ReadPacket() (media.Packet, error) {
	if len(d.list) == 0 {
		return media.Packet{}, io.EOF
	}
	p := d.list[0]
	d.list = d.list[1:]
	return p, nil
}

func TestConfig(t *testing.T) {
	good := config{frames: 4096, depth: 16, factor: 40, mean: 10, maxParam: 14, channels: 2, rate: 44100}
	if c, err := parseConfig(good.bytes()); err != nil || c != good {
		t.Fatal(c, err)
	}
	for _, tt := range []struct {
		change func(c *config, b *[]byte)
		want   error
	}{
		{func(c *config, b *[]byte) { *b = nil }, ErrFormat},
		{func(c *config, b *[]byte) { (*b)[4] = 1 }, ErrUnsupported},
		{func(c *config, b *[]byte) { (*b)[5] = 17 }, ErrUnsupported},
		{func(c *config, b *[]byte) { (*b)[9] = 9 }, ErrUnsupported},
		{func(c *config, b *[]byte) { (*b)[9] = 0 }, ErrFormat},
		{func(c *config, b *[]byte) { (*b)[0] = 200 }, ErrTooLarge},
		{func(c *config, b *[]byte) { clear((*b)[20:]) }, ErrFormat},
	} {
		b := good.bytes()
		tt.change(&good, &b)
		if _, err := parseConfig(b); !errors.Is(err, tt.want) {
			t.Errorf("%v, want %v", err, tt.want)
		}
	}
}

func FuzzPacket(f *testing.F) {
	for seed := range 20 {
		r := rand.New(rand.NewPCG(uint64(seed), 4))
		c := randomConfig(r)
		c.frames = 200
		f.Add(c.bytes(), c.packet(r, makeSound(r, c, 200), false))
	}
	f.Fuzz(func(t *testing.T, setup, p []byte) {
		c, err := parseConfig(setup)
		if err != nil || c.frames > 5000 {
			return
		}
		d := newDecoder(c)
		if n, err := d.Decode(p); err == nil && (n < 1 || n > c.frames) {
			t.Fatal(n)
		}
	})
}

func FuzzFile(f *testing.F) {
	for _, name := range []string{"stereo.m4a", "surround.caf"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b[:min(len(b), 6000)], int64(100))
	}
	f.Fuzz(func(t *testing.T, b []byte, at int64) {
		r, err := NewReader(bytes.NewReader(b), nil)
		if err != nil {
			return
		}
		buf := make([]float32, 8192*r.f.Channels)
		for range 2 {
			for range 200 {
				n, err := r.ReadFloat32(buf)
				if err == nil && n == 0 || n%r.f.Channels != 0 {
					t.Fatal(n, err)
				}
				if err != nil && !errors.Is(err, audio.ErrDamaged) {
					break
				}
			}
			r.SeekFrame(at)
		}
	})
}

// TestSeekRoundedTimes seeks to the last frames of a file whose container
// counts in milliseconds, so that the time of its short last packet is
// rounded down.
func TestSeekRoundedTimes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 5))
	c := config{frames: 4096, depth: 16, factor: 40, mean: 10, maxParam: 14, channels: 1, rate: 44100}
	pcm := makeSound(r, c, 30870)
	f, err := os.Create(filepath.Join(t.TempDir(), "a.mka"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	encodeFile(t, r, c, pcm, matroska.NewWriter(f))
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	d, err := matroska.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	x, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]int32, 200)
	for at := len(pcm) - 100; at < len(pcm); at++ {
		if err := x.SeekFrame(int64(at)); err != nil {
			t.Fatal(err)
		}
		if n, err := x.ReadInt32(buf); err != nil || !slices.Equal(buf[:n], pcm[at:]) {
			t.Fatalf("seek to %d of %d: %d samples, %v", at, len(pcm), n, err)
		}
	}
}
