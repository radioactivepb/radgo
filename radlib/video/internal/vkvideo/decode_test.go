//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
)

func (f *fake) clip(t *testing.T, name string) *clip {
	t.Helper()
	for _, c := range f.clips {
		if c.name == name {
			return c
		}
	}
	t.Fatalf("no clip %s", name)
	return nil
}

// The tests that package decode has for every system, over the fake driver.
func TestShared(t *testing.T) {
	gotool, err := exec.LookPath("go")
	if err != nil {
		missing(t, "no go command")
	}
	f := newFake(t)
	exe := filepath.Join(t.TempDir(), "decode.test")
	c := exec.Command(gotool, "test", "-c", "-o", exe, ".")
	c.Dir = "../../decode"
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for w, run := range map[string]string{"VK_FAKE_CAPS=1": ".", "VK_FAKE_CAPS=2": "Clips|Seek"} {
		f.use(t, false, w, "VK_FAKE_TRANSFER=1")
		c = exec.Command(exe, "-test.v", "-test.timeout=5m", "-test.run="+run)
		c.Dir = "../../decode"
		out, err := c.CombinedOutput()
		text := string(out)
		if err != nil {
			t.Errorf("%s: %v\n%s", w, err, text)
		}
		for l := range strings.Lines(text) {
			if strings.Contains(l, "no decoder for h") || strings.Contains(l, "no decoder for v") || strings.Contains(l, "fake:") {
				t.Errorf("%s: %s", w, l)
			}
		}
		if n := strings.Count(text, "Vulkan Video (llvmpipe"); n < 9 {
			t.Errorf("%s: only %d clips were decoded with Vulkan\n%s", w, n, text)
		}
	}
}

// Without the fake, Mesa's software driver has no video.
func TestNoVideo(t *testing.T) {
	track, _ := readFile(t, sharedClips+"h264.mp4")
	d, err := Open(track, Options{Name: "llvmpipe"})
	if err == nil {
		d.Close()
		t.Fatal("it decodes")
	}
	if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		if strings.Contains(err.Error(), "loader") {
			missing(t, err.Error())
		}
		t.Error(err)
	}
	t.Log(err)
}

// gather decodes packets and returns how many frames came and the errors.
func gather(t *testing.T, d *Decoder, packets []media.Packet) (frames int, errs []error) {
	t.Helper()
	take := func(f []*video.Frame, err error) {
		if err != nil {
			errs = append(errs, err)
		}
		for _, f := range f {
			if err := f.Check(); err != nil {
				t.Error(err)
			}
			f.Release()
		}
		frames += len(f)
	}
	for _, p := range packets {
		take(d.Decode(p))
	}
	take(d.Drain())
	return frames, errs
}

// When the card says that it couldn't decode a picture, that is an error, and
// the frame comes all the same.
func TestStatus(t *testing.T) {
	f := newFake(t)
	f.use(t, true, "VK_FAKE_FAIL=7", "VK_FAKE_TRANSFER=1")
	c := f.clip(t, "h264.mp4")
	n, errs := gather(t, openFake(t, c, Options{}), c.packets)
	if n != len(c.shown) {
		t.Errorf("%d frames of %d", n, len(c.shown))
	}
	if len(errs) < 3 {
		t.Errorf("%d errors", len(errs))
	}
	for _, err := range errs {
		if !errors.Is(err, ErrData) {
			t.Error(err)
		}
	}
}

// lost checks that d ends with ErrLost and soon.
func lost(t *testing.T, d *Decoder, c *clip) {
	t.Helper()
	start := time.Now()
	_, errs := gather(t, d, c.packets)
	if len(errs) == 0 || !errors.Is(errs[0], ErrLost) {
		t.Fatalf("errors %v", errs)
	}
	t.Log(errs[0])
	for _, err := range errs {
		if !errors.Is(err, ErrLost) {
			t.Error(err)
		}
	}
	if err := d.Reset(); !errors.Is(err, ErrLost) {
		t.Errorf("Reset: %v", err)
	}
	if n := time.Since(start); n > 5*time.Second {
		t.Errorf("it took %v", n)
	}
	d.Close()
	d.Close()
}

func TestHang(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_HANG=9", "VK_FAKE_TRANSFER=1")
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{})
	d.lim.picture = 300 * time.Millisecond
	lost(t, d, c)
}

func TestLost(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_LOST=9", "VK_FAKE_TRANSFER=1")
	c := f.clip(t, "h264.mp4")
	lost(t, openFake(t, c, Options{}), c)
}

func TestHelperEnds(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_TRANSFER=1")
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{})
	d.p.Stop()
	lost(t, d, c)
}

// units returns the NAL units of a packet of H.264 in MP4.
func units(p media.Packet) (u [][]byte) {
	for b := p.Data; len(b) >= 4; {
		n := binary.BigEndian.Uint32(b)
		u = append(u, b[4:4+n])
		b = b[4+n:]
	}
	return u
}

// Containers may have the two fields of a frame in packets of their own.
func TestFields(t *testing.T) {
	f := newFake(t)
	c := f.clip(t, "fields-0.mp4")
	var apart, lone []media.Packet
	for _, p := range c.packets {
		var parts [2][]byte
		k := -1
		for _, u := range units(p) {
			if t := u[0] & 31; (t == 1 || t == 5) && u[1]&0x80 != 0 { // the first slice of a field
				k++
			}
			at := max(k, 0)
			parts[at] = append(binary.BigEndian.AppendUint32(parts[at], uint32(len(u))), u...)
		}
		for j, b := range parts[:max(k, 0)+1] {
			q := p
			q.Data = b
			apart = append(apart, q)
			if j == 1 {
				lone = slices.Clone(apart[:len(apart)-1])
			}
		}
	}
	if lone == nil {
		t.Fatal("no fields")
	}
	for _, w := range ways {
		t.Run(w.name, func(t *testing.T) {
			f.use(t, true, w.env...)
			d := openFake(t, c, w.o)
			play(t, d, c, apart)
		})
	}
	// A field whose other half is missing is shown with each line twice.
	for _, o := range []Options{{}, {KeepOnCard: true}} {
		f.use(t, true, "VK_FAKE_TRANSFER=1")
		d := openFake(t, c, o)
		last := media.ToDuration(lone[len(lone)-1].PTS, c.track.Timescale)
		found := false
		look := func(frames []*video.Frame, err error) {
			if err != nil {
				t.Error(err)
			}
			for _, f := range frames {
				if f.Time == last {
					if found = true; f.Interlaced {
						t.Error("the lone field is interlaced")
					}
					if err := f.Load(); err != nil {
						t.Fatal(err)
					}
					for y := 0; y+1 < f.Height; y += 2 {
						if !bytes.Equal(f.Planes[0][y*f.Stride[0]:][:f.Width], f.Planes[0][(y+1)*f.Stride[0]:][:f.Width]) {
							t.Fatalf("line %d has no twin", y)
						}
					}
				}
				f.Release()
			}
		}
		for _, p := range lone {
			look(d.Decode(p))
		}
		look(d.Drain())
		if !found {
			t.Error("the lone field isn't shown")
		}
	}
}

// A decoder uses the memory of released frames again, and gives it back when
// all is closed and released.
func TestMemory(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_TRANSFER=1")
	c := f.clip(t, "h264.mp4")
	for _, o := range []Options{{}, {NoImport: true}} {
		d := openFake(t, c, o)
		for range 3 {
			play(t, d, c, c.packets)
		}
		if d.imports == o.NoImport {
			t.Errorf("%+v: the card writes into the app's memory: %v", o, d.imports)
		}
		if n := len(d.pool.free) + d.pool.out; n > maxSlots+maxFlying {
			t.Errorf("%d frames' memory", n)
		}
		if err := d.wait(d.jobs); err != nil {
			t.Fatal(err)
		}
		d.b.Reset()
		d.bury()
		d.run(0)
		if len(d.dying) != 0 {
			t.Errorf("%d objects wait to be destroyed", len(d.dying))
		}
		// Frames that nobody releases don't keep the pool.
		pool := d.pool
		for _, p := range c.packets {
			if _, err := d.Decode(p); err != nil {
				t.Fatal(err)
			}
		}
		d.Close()
		for i := 0; ; i++ {
			runtime.GC()
			pool.mu.Lock()
			out := pool.out
			pool.mu.Unlock()
			if out == 0 {
				break
			}
			if i > 200 {
				t.Fatalf("%d frames are out", out)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// The next frame isn't waited for: Decode returns before the card is done.
func TestNoWait(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_TRANSFER=1", "VK_FAKE_HANG=1")
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{})
	d.lim.picture = time.Second
	start := time.Now()
	for i, p := range c.packets[:maxFlying] {
		if n, err := d.Decode(p); err != nil || len(n) != 0 {
			t.Fatalf("packet %d: %d frames, %v", i, len(n), err)
		}
	}
	if n := time.Since(start); n > 500*time.Millisecond {
		t.Errorf("it waited for %v", n)
	}
}

// Damaged packets may not make the decoder do what the driver isn't made for:
// the fake looks at that.
func TestHostile(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_TRANSFER=1")
	for _, name := range []string{"pyramid.mp4", "tff.mp4", "opengop.mp4", "h265.mp4", "altref.ivf", "grain.ivf", "tiles.ivf"} {
		for _, c := range f.clips {
			if c.name != name {
				continue
			}
			t.Run(string(c.track.Codec)+"/"+name, func(t *testing.T) {
				d := openFake(t, c, Options{})
				seed := uint32(1)
				random := func(n int) int {
					seed = seed*1664525 + 1013904223
					return int(seed>>8) % n
				}
				for range 30 {
					packets := slices.Clone(c.packets)
					for i := range packets {
						if random(4) != 0 {
							continue
						}
						if random(4) == 0 { // it is missing
							packets[i].Data = nil
							continue
						}
						b := bytes.Clone(packets[i].Data)
						for range 1 + random(4) {
							b[random(min(len(b), 64))] ^= 1 << random(8)
						}
						packets[i].Data = b
					}
					packets = slices.DeleteFunc(packets, func(p media.Packet) bool { return len(p.Data) == 0 })
					_, errs := gather(t, d, packets)
					for _, err := range errs {
						if !errors.Is(err, ErrData) && !errors.Is(err, ErrUnsupported) {
							t.Fatal(err)
						}
					}
				}
				play(t, d, c, c.packets)
			})
		}
	}
}

func TestAspect(t *testing.T) {
	for _, c := range []struct{ w, h, sw, sh, x, y int }{
		{720, 576, 16, 15, 768, 576}, {720, 480, 8, 9, 720, 540}, {100, 100, 1, 1, 0, 0}, {100, 100, 0, 3, 0, 0}, {4096, 16, 65535, 1, 65536, 16},
	} {
		if p := aspect(c.w, c.h, c.sw, c.sh); p != image.Pt(c.x, c.y) {
			t.Errorf("%+v: %v", c, p)
		}
	}
}

func TestHints(t *testing.T) {
	for _, c := range []struct {
		driver uint32
		ext    []string
		op     uint32
		want   string
	}{
		{driverRADV, []string{"VK_KHR_video_decode_queue"}, opH264, "freeworld"}, {driverRADV, nil, opH264, "RADV_PERFTEST"},
		{driverANV, nil, opAV1, "ANV_DEBUG"}, {driverNVIDIA, nil, opVP9, "driver from"}, {driverRADV, []string{"VK_KHR_video_decode_queue"}, opAV1, "too old"},
	} {
		if h := (&gpu{driver: c.driver, extensions: c.ext}).hint(c.op); !strings.Contains(h, c.want) {
			t.Errorf("%+v: %q", c, h)
		}
	}
}

// A stream that changes its size with every picture doesn't have the card hold
// a session for each.
func TestSizes(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_TRANSFER=1")
	var keys []media.Packet
	var first *clip
	for _, name := range []string{"h264.mp4", "crop.mp4"} {
		c := f.clip(t, name)
		if first == nil {
			first = c
		}
		h, err := h264.New(c.track.CodecPrivate)
		if err != nil {
			t.Fatal(err)
		}
		p := c.packets[0]
		var sets []byte
		for _, u := range h.Params().Units {
			sets = append(binary.BigEndian.AppendUint32(sets, uint32(len(u))), u...)
		}
		p.Data = append(sets, p.Data...)
		keys = append(keys, p)
	}
	d := openFake(t, first, Options{})
	made := 0
	var last uint64
	for i := range 20 {
		frames, err := d.Decode(keys[i%2])
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			f.Release()
		}
		if d.s.handle != last {
			made, last = made+1, d.s.handle
		}
		for _, x := range d.dying {
			if x.session != 0 {
				t.Fatal("the card holds a session that is no longer used")
			}
		}
	}
	if made != 20 {
		t.Errorf("%d sessions for 20 sizes", made)
	}

	// Pictures over the limit never get to the driver, and the others go on.
	if _, err := Open(first.track, Options{MaxPixels: 256}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Open: %v, want ErrTooLarge", err)
	}
	d.o.MaxPixels = 256
	if _, err := d.Decode(keys[0]); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Decode: %v, want ErrTooLarge", err)
	}
	d.o.MaxPixels = 0
	if _, err := d.Decode(keys[0]); err != nil {
		t.Error(err)
	}
}

func TestSessionExtent(t *testing.T) {
	limit := image.Pt(4096, 4096)
	for _, tc := range []struct {
		driver, op  uint32
		size, limit image.Point
		want        extent2D
	}{
		{driverNVIDIA, opH264, image.Pt(64, 64), limit, extent2D{144, 144}},
		{driverNVIDIA, opH264, image.Pt(128, 720), limit, extent2D{144, 720}},
		{driverNVIDIA, opH264, image.Pt(256, 128), limit, extent2D{256, 144}},
		{driverNVIDIA, opH264, image.Pt(64, 64), image.Pt(128, 96), extent2D{128, 96}},
		{driverNVIDIA, opAV1, image.Pt(64, 64), limit, extent2D{64, 64}},
		{driverRADV, opH264, image.Pt(64, 64), limit, extent2D{64, 64}},
	} {
		if got := sessionExtent(tc.driver, tc.op, tc.size, tc.limit); got != tc.want {
			t.Errorf("sessionExtent(%d, %d, %v, %v) = %v, want %v", tc.driver, tc.op, tc.size, tc.limit, got, tc.want)
		}
	}
}

func TestAV1BitstreamLayout(t *testing.T) {
	for _, tt := range []struct {
		driver, op uint32
		prefix     int
	}{
		{driverNVIDIA, opAV1, 256}, {driverRADV, opAV1, 0}, {driverNVIDIA, opVP9, 0},
	} {
		p := &picture{stream: stream{op: tt.op}, data: [][]byte{make([]byte, 117)}}
		r := recorder{d: &Decoder{gpu: &gpu{driver: tt.driver}}, s: &session{caps: capabilities{offsetAlign: 256, sizeAlign: 256}}, n: 1}
		r.pics[0] = p
		total := r.layoutData()
		if r.start[0] != 0 || int(r.offsets[0][0]) != tt.prefix || total != tt.prefix+256 || r.length[0] != total {
			t.Errorf("%+v: start %d, offsets %v, range %d, total %d", tt, r.start[0], r.offsets[0], r.length[0], total)
		}
	}
}

func TestVP9ImageExtent(t *testing.T) {
	for _, tt := range []struct {
		driver, op, bits uint32
		width            int
	}{
		{driverRADV, opVP9, 10, 192}, {driverRADV, opVP9, 8, 144},
		{driverRADV, opAV1, 10, 144}, {driverNVIDIA, opVP9, 10, 144},
	} {
		v := stream{op: tt.op, bits: tt.bits, size: image.Pt(144, 96)}
		if got := imageExtent(tt.driver, &v, image.Pt(16, 16)); got != image.Pt(tt.width, 96) || v.size != image.Pt(144, 96) {
			t.Errorf("%+v: allocation %v, coded %v", tt, got, v.size)
		}
	}
}

func TestVP9Probe(t *testing.T) {
	tr := media.Track{Width: 144, Height: 96, CodecPrivate: []byte{1, 0, 0, 0, 2, 10, 0xa2, 2, 2, 2, 0, 0}}
	if s := vp9Probe(tr); s == nil || s.size != image.Pt(144, 96) || s.bits != 10 || s.profile != 2 || s.chroma != chroma420 || s.op != opVP9 {
		t.Fatalf("10-bit probe: %v", s)
	}
	tr.CodecPrivate[4] = 0
	if vp9Probe(tr) != nil {
		t.Fatal("trusted contradictory profile and depth")
	}
	tr.CodecPrivate[6] = 0x82
	if s := vp9Probe(tr); s == nil || s.bits != 8 || s.profile != 0 {
		t.Fatal("missing 8-bit probe")
	}
	for i := range tr.CodecPrivate {
		short := tr
		short.CodecPrivate = tr.CodecPrivate[:i]
		if vp9Probe(short) != nil {
			t.Fatalf("trusted %d-byte record", i)
		}
	}
}
