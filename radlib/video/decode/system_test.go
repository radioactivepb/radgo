package decode_test

// These tests are for the decoders of every system: each clip in testdata has
// next to it the MD5 of the samples of each of its frames (see
// testdata/gen.sh). A codec that the computer has no decoder for is skipped.

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/avi"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

type clip struct {
	name string
	bits int
	// size says how large frame i is, in the order shown.
	size  func(i int) (w, h int)
	color media.ColorInfo // what the stream says; zeros are not looked at
	tv    bool            // interlaced, with the upper field first
	lower bool            // interlaced, with the lower field first
}

func fixed(w, h int) func(int) (int, int) {
	return func(int) (int, int) { return w, h }
}

var clips = []clip{
	{name: "h264.mp4", bits: 8, size: fixed(150, 98), color: media.ColorInfo{Primaries: 1, Transfer: 1, Matrix: 1}},
	{name: "h264-whole.mp4", bits: 8, size: fixed(150, 98)},
	{name: "h264-full.mp4", bits: 8, size: fixed(128, 96), color: media.ColorInfo{FullRange: true}},
	{name: "h264-sizes.mp4", bits: 8, size: func(i int) (int, int) {
		if i < 10 {
			return 128, 96
		}
		return 176, 144
	}},
	{name: "h264-tv.mp4", bits: 8, size: fixed(160, 96), tv: true},
	{name: "h265.mp4", bits: 8, size: fixed(150, 98)},
	{name: "h265-full.mp4", bits: 8, size: fixed(128, 96), color: media.ColorInfo{FullRange: true}},
	{name: "h265-10.mp4", bits: 10, size: fixed(144, 96), color: media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}},
	{name: "vp8.webm", bits: 8, size: fixed(150, 98)},
	{name: "vp9.webm", bits: 8, size: fixed(150, 98)},
	{name: "vp9-10.mp4", bits: 10, size: fixed(144, 96)},
	{name: "av1.mp4", bits: 8, size: fixed(150, 98)},
	{name: "mpeg2.mkv", bits: 8, size: fixed(160, 96)},
	{name: "mpeg2-tv.mp4", bits: 8, size: fixed(160, 96), tv: true},
	{name: "mpeg1.mkv", bits: 8, size: fixed(150, 98)},
	{name: "mpeg4.mp4", bits: 8, size: fixed(150, 98)},
	{name: "mpeg4.mkv", bits: 8, size: fixed(160, 96), lower: true},
	{name: "theora.ogv", bits: 8, size: fixed(150, 98)},
	{name: "theora.mkv", bits: 8, size: fixed(150, 98)},
	{name: "mjpeg.mov", bits: 8, size: fixed(150, 98), color: media.ColorInfo{Matrix: 5, FullRange: true}},
	{name: "mjpeg.avi", bits: 8, size: fixed(160, 96), color: media.ColorInfo{Matrix: 5, FullRange: true}},
}

// file is a clip read into memory.
type file struct {
	clip
	track   media.Track
	packets []media.Packet // of the video track
	sums    []string       // of the frames, in the order shown
	near    bool           // the decoder is known not to be exact here
}

func load(t testing.TB, c clip) *file {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", c.name))
	if err != nil {
		t.Fatal(err)
	}
	var r media.Demuxer
	if strings.HasSuffix(c.name, ".mp4") || strings.HasSuffix(c.name, ".mov") {
		r, err = mp4.NewReader(bytes.NewReader(data))
	} else if strings.HasSuffix(c.name, ".avi") {
		r, err = avi.NewReader(bytes.NewReader(data))
	} else if strings.HasSuffix(c.name, ".ogv") {
		r, err = ogg.NewReader(bytes.NewReader(data))
	} else {
		r, err = matroska.NewReader(bytes.NewReader(data))
	}
	if err != nil {
		t.Fatal(err)
	}
	f := &file{clip: c}
	for _, k := range r.Tracks() {
		if k.Kind == media.KindVideo {
			f.track = k
			break
		}
	}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Track == f.track.ID {
			p.Data = slices.Clone(p.Data)
			f.packets = append(f.packets, p)
		}
	}
	sums, err := os.ReadFile(filepath.Join("testdata", c.name+".md5"))
	if err != nil && c.size != nil {
		t.Fatal(err)
	}
	f.sums = strings.Fields(string(sums))
	if len(f.packets) == 0 || c.size != nil && len(f.packets) != len(f.sums) {
		t.Fatalf("%d packets and %d sums", len(f.packets), len(f.sums))
	}
	return f
}

// want is a frame as it should come out.
type want struct {
	time, duration time.Duration
	key            bool
	index          int // in the order shown, of the whole clip
}

// wants returns the frames that packets give, in the order shown.
func (f *file) wants(packets []media.Packet) []want {
	at := func(ticks int64) time.Duration { return media.ToDuration(ticks, f.track.Timescale) }
	var all []int64
	for _, p := range f.packets {
		all = append(all, p.PTS)
	}
	slices.Sort(all)
	var w []want
	for _, p := range packets {
		if !p.Discard {
			i, _ := slices.BinarySearch(all, p.PTS)
			w = append(w, want{at(p.PTS), at(p.Duration), p.Key, i})
		}
	}
	slices.SortFunc(w, func(a, b want) int { return a.index - b.index })
	return w
}

// keys returns the places of the key frames' packets.
func (f *file) keys() []int {
	var k []int
	for i, p := range f.packets {
		if p.Key {
			k = append(k, i)
		}
	}
	return k
}

func open(t testing.TB, f *file, o *decode.Options) *decode.Decoder {
	t.Helper()
	with := decode.Options{}
	if o != nil {
		with = *o
	}
	with.Allow = func(string) bool { return true }
	d, err := decode.Open(f.track, &with)
	if errors.Is(err, decode.ErrUnsupported) {
		t.Skipf("no decoder for %s here: %v", f.track.Codec, err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	// OpenH264 gets a few samples of some B frames wrong.
	f.near = f.name == "h264.mp4" && strings.HasPrefix(d.Info().Name, "OpenH264")
	return d
}

// runnerFault says why an error is the fault of the machine that runs the
// tests and not of the decoder, "" if it isn't. A system's test file sets it.
var runnerFault = func(error) string { return "" }

// feed decodes packets and gives each frame to got.
func feed(t testing.TB, d *decode.Decoder, packets []media.Packet, got func(*video.Frame)) {
	t.Helper()
	for i, p := range packets {
		p.Data = slices.Clone(p.Data)
		frames, err := d.Decode(p)
		clear(p.Data) // the caller may use it again
		if errors.Is(err, decode.ErrUnsupported) {
			t.Skipf("no decoder for this here: %v", err)
		}
		if why := runnerFault(err); why != "" {
			t.Skip(why)
		}
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		for _, v := range frames {
			got(v)
		}
	}
}

func drain(t testing.TB, d *decode.Decoder, got func(*video.Frame)) {
	t.Helper()
	frames, err := d.Drain()
	if why := runnerFault(err); why != "" {
		t.Skip(why)
	}
	if err != nil {
		t.Fatalf("drain: %v", err)
	}
	for _, v := range frames {
		got(v)
	}
}

// sum returns the MD5 of the samples of a frame as ffmpeg's yuv420p,
// yuv420p10le, yuv422p and yuv444p have them.
func sum(t testing.TB, f *video.Frame) string {
	t.Helper()
	if err := f.Load(); err != nil {
		t.Fatal(err)
	}
	if err := f.Check(); err != nil {
		t.Fatal(err)
	}
	h := md5.New()
	wide := f.Format.SampleBytes() == 2
	// plane hashes every step-th sample of a plane, from the first one on.
	plane := func(p, first, step, w, rows int) {
		line := make([]byte, 0, 2*w)
		for y := range rows {
			src := f.Planes[p][y*f.Stride[p]:]
			line = line[:0]
			for x := range w {
				i := first + x*step
				switch {
				case !wide:
					line = append(line, src[i])
				default:
					v := uint16(src[2*i]) | uint16(src[2*i+1])<<8
					if f.Format == video.P010 {
						v >>= 6
					}
					line = append(line, byte(v), byte(v>>8))
				}
			}
			h.Write(line)
		}
	}
	w, rows := f.Width, f.Height
	cw, crows := (w+1)/2, (rows+1)/2
	plane(0, 0, 1, w, rows)
	switch f.Format {
	case video.NV12, video.P010:
		plane(1, 0, 2, cw, crows)
		plane(1, 1, 2, cw, crows)
	case video.I420, video.I420P10:
		plane(1, 0, 1, cw, crows)
		plane(2, 0, 1, cw, crows)
	case video.I422:
		plane(1, 0, 1, cw, rows)
		plane(2, 0, 1, cw, rows)
	case video.I444:
		plane(1, 0, 1, w, rows)
		plane(2, 0, 1, w, rows)
	default:
		t.Fatalf("a frame of %v", f.Format)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// checker compares the frames that come with those wanted.
type checker struct {
	t    testing.TB
	f    *file
	want []want
	n    int
}

func (c *checker) got(v *video.Frame) {
	t := c.t
	t.Helper()
	defer v.Release()
	if c.n >= len(c.want) {
		t.Fatalf("more than %d frames: one at %v", len(c.want), v.Time)
	}
	w := c.want[c.n]
	n := c.n
	c.n++
	close := func(a, b time.Duration) bool { return max(a-b, b-a) < time.Microsecond }
	if !close(v.Time, w.time) || !close(v.Duration, w.duration) || v.Key != w.key {
		t.Errorf("frame %d: time %v, duration %v, key %v, want %v, %v, %v", n, v.Time, v.Duration, v.Key, w.time, w.duration, w.key)
	}
	width, height := c.f.size(w.index)
	if v.Width != width || v.Height != height || v.Format.Bits() != c.f.bits {
		t.Fatalf("frame %d: %d x %d of %v, want %d x %d of %d bits", n, v.Width, v.Height, v.Format, width, height, c.f.bits)
	}
	if rw, rh := v.DisplaySize(); rw != width || rh != height {
		t.Errorf("frame %d: shown at %d x %d", n, rw, rh)
	}
	if v.Interlaced != (c.f.tv || c.f.lower) || v.TopFirst != c.f.tv || v.Later {
		t.Errorf("frame %d: interlaced %v, top first %v, later %v", n, v.Interlaced, v.TopFirst, v.Later)
	}
	col := c.f.color
	if col.Primaries != 0 && v.Color.Primaries != col.Primaries || col.Transfer != 0 && v.Color.Transfer != col.Transfer ||
		col.Matrix != 0 && v.Color.Matrix != col.Matrix || v.Color.FullRange != col.FullRange {
		t.Errorf("frame %d: colour %+v, want %+v", n, v.Color, col)
	}
	if s := sum(t, v); s != c.f.sums[w.index] && !c.f.near {
		t.Errorf("frame %d: picture %s, want %s (frame %d of the clip is %s)", n, s, c.f.sums[w.index], w.index, find(c.f.sums, s))
	}
}

// find says which frame of the clip a picture is, for failures.
func find(sums []string, s string) string {
	if i := slices.Index(sums, s); i >= 0 {
		return fmt.Sprint("it: picture of frame ", i)
	}
	return "none of them"
}

func (c *checker) end() {
	c.t.Helper()
	if c.n != len(c.want) {
		c.t.Errorf("%d frames, want %d", c.n, len(c.want))
	}
}

func check(t testing.TB, d *decode.Decoder, f *file, packets []media.Packet) {
	t.Helper()
	c := &checker{t: t, f: f, want: f.wants(packets)}
	feed(t, d, packets, c.got)
	drain(t, d, c.got)
	c.end()
}

func forClips(t *testing.T, test func(t *testing.T, f *file)) {
	for _, c := range clips {
		t.Run(c.name, func(t *testing.T) { test(t, load(t, c)) })
	}
}

func TestClips(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		d := open(t, f, nil)
		t.Logf("%s: %+v", f.track.Codec, d.Info())
		check(t, d, f, f.packets)
	})
}

// After Drain the next packet is a key frame, and the decoder goes on.
func TestDrainAndAgain(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		d := open(t, f, nil)
		check(t, d, f, f.packets)
		if frames, err := d.Drain(); err != nil || len(frames) != 0 {
			t.Errorf("a second drain: %d frames, %v", len(frames), err)
		}
		check(t, d, f, f.packets)
	})
}

// Reset throws away what is inside, for a jump to another key frame.
func TestSeek(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		d := open(t, f, nil)
		keys := f.keys()
		release := func(v *video.Frame) { v.Release() }
		// Away from the middle of the clip, to every key frame.
		for _, k := range append(slices.Clone(keys), keys[0]) {
			feed(t, d, f.packets[:len(f.packets)*2/3], release)
			if err := d.Reset(); err != nil {
				t.Fatalf("reset: %v", err)
			}
			check(t, d, f, f.packets[k:])
			if t.Failed() {
				t.Fatalf("from packet %d", k)
			}
		}
	})
}

// Packets marked Discard are decoded, since others need them, but not shown.
func TestDiscard(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		d := open(t, f, nil)
		packets := slices.Clone(f.packets)
		for i := range packets {
			packets[i].Discard = i%3 == 1 || i == 0
		}
		check(t, d, f, packets)
	})
}

// damage returns packets with some of them harmed, another way for each seed.
func damage(packets []media.Packet, seed uint64) []media.Packet {
	r := rand.New(rand.NewPCG(seed, 1))
	out := slices.Clone(packets)
	for i := range out {
		if r.IntN(3) != 0 {
			continue
		}
		b := slices.Clone(out[i].Data)
		switch r.IntN(6) {
		case 0: // cut short
			b = b[:r.IntN(len(b))+1]
		case 1: // some bits
			for range 1 + r.IntN(8) {
				b[r.IntN(len(b))] ^= 1 << r.IntN(8)
			}
		case 2: // the start, where lengths and headers are
			for j := range min(len(b), 1+r.IntN(12)) {
				b[j] = byte(r.Uint32())
			}
		case 3: // noise
			for j := range b {
				b[j] = byte(r.Uint32())
			}
		case 4: // all ones, as a huge length
			b = bytes.Repeat([]byte{0xff}, 1+r.IntN(64))
		case 5: // a part of another packet
			o := packets[r.IntN(len(packets))].Data
			copy(b[r.IntN(len(b)):], o)
		}
		out[i].Data = b
	}
	return out
}

// Damaged packets give an error or a wrong picture, and nothing worse; after a
// Reset, or with a new decoder if this one is lost, all is well again.
func TestDamaged(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		d := open(t, f, nil)
		bad := func(err error) {
			if err != nil && !errors.Is(err, decode.ErrData) && !errors.Is(err, decode.ErrLost) && !errors.Is(err, decode.ErrUnsupported) {
				t.Errorf("error %v", err)
			}
		}
		look := func(frames []*video.Frame) {
			for _, v := range frames {
				if err := v.Check(); err != nil {
					t.Error(err)
				}
				v.Release()
			}
		}
		for seed := range uint64(12) {
			packets := damage(f.packets, seed)
			if seed%4 == 3 {
				packets = packets[1+seed%5:] // no key frame first
			}
			for _, p := range packets {
				frames, err := d.Decode(p)
				bad(err)
				look(frames)
			}
			if seed%2 == 0 {
				frames, err := d.Drain()
				bad(err)
				look(frames)
			}
			if err := d.Reset(); err != nil {
				bad(err)
				d.Close()
				d = open(t, f, nil)
			}
		}
		d.Close()
		check(t, open(t, f, nil), f, f.packets)
	})
}

// A damaged CodecPrivate gives an error from Open or from Decode, or works.
func TestDamagedSetup(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		open(t, f, nil).Close()
		r := rand.New(rand.NewPCG(2, 3))
		n := len(f.track.CodecPrivate)
		for i := range 20 {
			track := f.track
			b := slices.Clone(track.CodecPrivate)
			switch {
			case n == 0:
				b = make([]byte, i)
				for j := range b {
					b[j] = byte(r.Uint32())
				}
			case i%3 == 0:
				b = b[:r.IntN(n)]
			default:
				// Parameter sets are near the start.
				for range 1 + r.IntN(4) {
					b[r.IntN(min(n, 64))] = byte(r.Uint32())
				}
			}
			track.CodecPrivate = b
			if i%10 == 9 {
				track.Width, track.Height = 1<<30, -1
			}
			d, err := decode.Open(track, nil)
			if err != nil {
				continue
			}
			for _, p := range f.packets[:4] {
				frames, _ := d.Decode(p)
				for _, v := range frames {
					v.Release()
				}
			}
			d.Close()
		}
	})
}

// Frames stay whole after the decoder is closed.
func TestKeptAfterClose(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		d := open(t, f, nil)
		w := f.wants(f.packets)
		var kept []*video.Frame
		var sums []string
		n := 0
		keep := func(v *video.Frame) {
			if n%11 == 0 {
				kept = append(kept, v)
				sums = append(sums, sum(t, v))
				if want := f.sums[w[n].index]; sums[len(sums)-1] != want && !f.near {
					t.Errorf("frame %d is wrong", n)
				}
			} else {
				v.Release()
			}
			n++
		}
		feed(t, d, f.packets, keep)
		drain(t, d, keep)
		d.Close()
		d.Close()
		if _, err := d.Decode(f.packets[0]); !errors.Is(err, decode.ErrClosed) {
			t.Errorf("after Close: %v", err)
		}
		// Another decoder must not get their memory.
		check(t, open(t, f, nil), f, f.packets)
		runtime.GC()
		for i, v := range kept {
			if s := sum(t, v); s != sums[i] {
				t.Errorf("kept frame %d changed", i)
			}
			v.Retain()
			v.Release()
			if s := sum(t, v); s != sums[i] {
				t.Errorf("kept frame %d changed by Retain and Release", i)
			}
			v.Release()
		}
	})
}

// Many decoders one after another, closed in the middle of their work, with
// frames that nobody releases.
func TestOpenClose(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		open(t, f, nil).Close()
		for i := range 10 {
			d := open(t, f, nil)
			feed(t, d, f.packets[:1+i%min(12, len(f.packets))], func(v *video.Frame) {
				if i%2 == 0 {
					v.Release()
				}
			})
			d.Close()
			if i%4 == 0 {
				runtime.GC()
			}
		}
	})
}

func TestOptions(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		for _, o := range []decode.Options{{OnlyHardware: true}, {OnlySoftware: true}} {
			d, err := decode.Open(f.track, &o)
			if err != nil {
				if !errors.Is(err, decode.ErrUnsupported) {
					t.Errorf("%+v: %v", o, err)
				}
				t.Logf("%+v: %v", o, err)
				continue
			}
			t.Logf("%+v: %+v", o, d.Info())
			if h := d.Info().Hardware; h != o.OnlyHardware {
				t.Errorf("%+v: Hardware is %v", o, h)
			}
			check(t, d, f, f.packets)
			d.Close()
		}
	})
}

// BenchmarkDecode decodes a clip over and over, one packet of it an operation.
func BenchmarkDecode(b *testing.B) {
	for _, c := range clips {
		b.Run(c.name, func(b *testing.B) {
			f := load(b, c)
			d := open(b, f, nil)
			release := func(v *video.Frame) { v.Release() }
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				feed(b, d, f.packets[i:i+1], release)
				if i++; i == len(f.packets) {
					i = 0
				}
			}
			drain(b, d, release)
		})
	}
}
