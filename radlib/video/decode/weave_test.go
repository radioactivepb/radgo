package decode

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video"
)

// fakeFields gives a frame of one field for each packet, in the order of
// their times, as a system's decoder does for such video. Every sample of a
// frame says which picture it is of.
type fakeFields struct {
	height int
	held   []*video.Frame // by Time
	live   int
}

const fakeDepth = 4 // how many frames are held back for the order

func (b *fakeFields) info() Info { return Info{Name: "fake"} }

func (b *fakeFields) decode(p media.Packet) ([]*video.Frame, error) {
	if p.Discard {
		return nil, nil
	}
	f, err := video.NewFrame(video.I420, 8, b.height)
	if err != nil {
		return nil, err
	}
	f.Time, f.Duration, f.Key = timeOf(p.PTS, 1000), timeOf(p.Duration, 1000), p.Key
	for _, plane := range f.Planes {
		for i := range plane {
			plane[i] = byte(p.PTS / p.Duration)
		}
	}
	b.live++
	f.OnRelease = func(*video.Frame) { b.live-- }
	i := len(b.held)
	for i > 0 && b.held[i-1].Time > f.Time {
		i--
	}
	b.held = slices.Insert(b.held, i, f)
	var out []*video.Frame
	for len(b.held) > fakeDepth {
		out, b.held = append(out, b.held[0]), b.held[1:]
	}
	return out, nil
}

func (b *fakeFields) drain() ([]*video.Frame, error) {
	out := b.held
	b.held = nil
	return out, nil
}

func (b *fakeFields) reset() error {
	for _, f := range b.held {
		f.Release()
	}
	b.held = nil
	return nil
}

func (b *fakeFields) close() { b.reset() }

// fieldClip returns the track of a clip of fields and its packets, with their
// times in order counted 20 ms each.
func fieldClip(t testing.TB, name string) (media.Track, []media.Packet) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := mp4.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var packets []media.Packet
	var times []int64
	for {
		p, err := r.ReadPacket()
		if err != nil {
			break
		}
		p.Data = slices.Clone(p.Data)
		packets = append(packets, p)
		times = append(times, p.PTS)
	}
	slices.Sort(times)
	for i := range packets {
		n, _ := slices.BinarySearch(times, packets[i].PTS)
		packets[i].PTS, packets[i].Duration = int64(n)*20, 20
	}
	track := r.Tracks()[0]
	track.Timescale = 1000
	return track, packets
}

// woven is what a frame is made of: the pictures in its first two rows.
type woven struct {
	even, odd      byte
	time, duration time.Duration
	interlaced     bool
	topFirst       bool
}

func openFake(t testing.TB, track media.Track) (*Decoder, *fakeFields) {
	t.Helper()
	s := newFieldScanner(track)
	if s == nil || !s.Fields() {
		t.Fatal("the clip isn't seen to be of fields")
	}
	b := &fakeFields{height: 64}
	d := &Decoder{b: newFields(b, s, track.Timescale, DefaultMaxPixels)}
	t.Cleanup(func() { d.Close() })
	return d, b
}

// run decodes and drains, and says what came out.
func run(t testing.TB, d *Decoder, packets []media.Packet) []woven {
	t.Helper()
	var out []woven
	take := func(frames []*video.Frame, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			if f.Width != 8 || f.Height != 128 {
				t.Fatalf("a frame of %d x %d", f.Width, f.Height)
			}
			if err := f.Check(); err != nil {
				t.Fatal(err)
			}
			// Each plane has the rows of the two in turn.
			for i, plane := range f.Planes {
				_, rows := f.Format.PlaneSize(i, f.Width, f.Height)
				for y := range rows {
					if plane[y*f.Stride[i]] != plane[(y&1)*f.Stride[i]] {
						t.Fatalf("plane %d, row %d", i, y)
					}
				}
			}
			out = append(out, woven{f.Planes[0][0], f.Planes[0][f.Stride[0]], f.Time, f.Duration, f.Interlaced, f.TopFirst})
			f.Release()
		}
	}
	for _, p := range packets {
		take(d.Decode(p))
	}
	take(d.Drain())
	return out
}

// whole is the frame of fields n and n+1.
func whole(n int, top bool) woven {
	w := woven{byte(n), byte(n + 1), time.Duration(n) * 20 * time.Millisecond, 40 * time.Millisecond, true, top}
	if !top {
		w.even, w.odd = w.odd, w.even
	}
	return w
}

// lone is the frame of field n alone.
func lone(n int) woven {
	return woven{byte(n), byte(n), time.Duration(n) * 20 * time.Millisecond, 20 * time.Millisecond, false, false}
}

func TestFieldsWoven(t *testing.T) {
	for name, top := range map[string]bool{"h265-fields-tff.mp4": true, "h265-fields-bff.mp4": false} {
		track, packets := fieldClip(t, name)
		d, b := openFake(t, track)
		var want []woven
		for n := 0; n < len(packets); n += 2 {
			want = append(want, whole(n, top))
		}
		for range 2 { // and again after Drain
			if got := run(t, d, packets); !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", name, got, want)
			}
		}
		if b.live != 0 {
			t.Errorf("%s: %d frames of fields not released", name, b.live)
		}
	}
}

// A field whose other half is not shown comes out alone, and the next ones are
// not put together crosswise.
func TestFieldsAlone(t *testing.T) {
	for name, top := range map[string]bool{"h265-fields-tff.mp4": true, "h265-fields-bff.mp4": false} {
		track, packets := fieldClip(t, name)
		for _, gone := range []int64{0, 1, 4, 5, int64(len(packets) - 1)} {
			d, b := openFake(t, track)
			some := slices.Clone(packets)
			for i := range some {
				some[i].Discard = some[i].PTS/20 == gone
			}
			var want []woven
			for n := 0; n < len(packets); n += 2 {
				switch gone {
				case int64(n):
					want = append(want, lone(n+1))
				case int64(n + 1):
					want = append(want, lone(n))
				default:
					want = append(want, whole(n, top))
				}
			}
			if got := run(t, d, some); !slices.Equal(got, want) {
				t.Errorf("%s without field %d: %v, want %v", name, gone, got, want)
			}
			if b.live != 0 {
				t.Errorf("%s without field %d: %d frames not released", name, gone, b.live)
			}
		}
	}
}

// Reset forgets the field that waits.
func TestFieldsReset(t *testing.T) {
	track, packets := fieldClip(t, "h265-fields-tff.mp4")
	d, b := openFake(t, track)
	for cut := 1; cut < 14; cut++ {
		for _, p := range packets[:cut] {
			frames, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range frames {
				f.Release()
			}
		}
		if err := d.Reset(); err != nil {
			t.Fatal(err)
		}
		if b.live != 0 {
			t.Fatalf("after %d packets: %d frames not released", cut, b.live)
		}
	}
	if got := run(t, d, packets); len(got) != len(packets)/2 || got[0] != whole(0, true) {
		t.Errorf("after Reset: %v", got)
	}
}

// A woven frame keeps to MaxPixels, which each of its fields is within.
func TestFieldsTooLarge(t *testing.T) {
	track, packets := fieldClip(t, "h265-fields-tff.mp4")
	b := &fakeFields{height: 64}
	d := &Decoder{b: newFields(b, newFieldScanner(track), track.Timescale, 8*64)}
	defer d.Close()
	var errs error
	take := func(frames []*video.Frame, err error) {
		errs = errors.Join(errs, err)
		for _, f := range frames {
			t.Errorf("a frame of %d x %d", f.Width, f.Height)
			f.Release()
		}
	}
	for _, p := range packets {
		take(d.Decode(p))
	}
	take(d.Drain())
	if !errors.Is(errs, ErrTooLarge) {
		t.Errorf("error %v", errs)
	}
	if b.live != 0 {
		t.Errorf("%d frames not released", b.live)
	}
}

func TestWovenRender(t *testing.T) {
	for _, c := range []struct {
		w, h, rw, rh int // of the field
		outW, outH   int // of the frame
	}{
		{1920, 540, 0, 0, 0, 0},            // square, said of the frame
		{1920, 540, 960, 540, 0, 0},        // square, said of the field
		{1440, 540, 1920, 540, 1920, 1080}, // 4:3, of the frame
		{1440, 540, 960, 540, 1920, 1080},  // 2:3, of the field
		{720, 288, 1049, 288, 1049, 576},   // PAL 16:9, of the frame
		{704, 288, 512, 288, 1024, 576},    // 8:11, of the field
		{720, 240, 655, 240, 655, 480},     // NTSC 10:11, of the frame
	} {
		w, h := wovenRender(&video.Frame{Width: c.w, Height: c.h, RenderWidth: c.rw, RenderHeight: c.rh})
		if w != c.outW || h != c.outH {
			t.Errorf("%dx%d shown at %dx%d: %dx%d, want %dx%d", c.w, c.h, c.rw, c.rh, w, h, c.outW, c.outH)
		}
	}
}

// Video with whole frames goes through as it was.
func TestFieldsLeaveProgressive(t *testing.T) {
	data, err := os.ReadFile("testdata/h265.mp4")
	if err != nil {
		t.Fatal(err)
	}
	r, err := mp4.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	track := r.Tracks()[0]
	s := newFieldScanner(track)
	if s == nil || s.Fields() {
		t.Fatal("seen to be of fields")
	}
	b := &fakeFields{height: 98}
	d := &Decoder{b: newFields(b, s, track.Timescale, DefaultMaxPixels)}
	defer d.Close()
	n := 0
	take := func(frames []*video.Frame, err error) {
		for _, f := range frames {
			if f.Height != 98 || f.Interlaced {
				t.Errorf("frame %d: height %d, interlaced %v", n, f.Height, f.Interlaced)
			}
			f.Release()
			n++
		}
	}
	for {
		p, err := r.ReadPacket()
		if err != nil {
			break
		}
		p.Duration = max(p.Duration, 1)
		take(d.Decode(p))
	}
	take(d.Drain())
	if n != 40 {
		t.Errorf("%d frames", n)
	}
}
