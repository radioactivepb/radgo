//go:build linux && (amd64 || arm64)

package vaapi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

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
	f.use(t, "LIBVA_FAKE_FAIL=7")
	c := f.clip(t, "h264.mp4")
	n, errs := gather(t, openFake(t, c, Options{}), c.Packets)
	if n != len(c.Shown) {
		t.Errorf("%d frames of %d", n, len(c.Shown))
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

// lost checks that d ends with ErrLost and soon, after some errors of another
// kind at most.
func lost(t *testing.T, d *Decoder, c *clip, before int) {
	t.Helper()
	start := time.Now()
	_, errs := gather(t, d, c.Packets)
	i := slices.IndexFunc(errs, func(err error) bool { return errors.Is(err, ErrLost) })
	if i < 0 || i > before {
		t.Fatalf("errors %v", errs)
	}
	t.Log(errs[i])
	for _, err := range errs[i:] {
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

func TestLost(t *testing.T) {
	f := newFake(t)
	c := f.clip(t, "h264.mp4")
	for name, w := range map[string]struct {
		env    string
		before int
	}{
		"hang": {"LIBVA_FAKE_HANG=9", 0}, "crash": {"LIBVA_FAKE_CRASH=9", 0}, "refuse": {"LIBVA_FAKE_REFUSE=9", maxRefused - 1},
	} {
		t.Run(name, func(t *testing.T) {
			f.use(t, w.env)
			d := openFake(t, c, Options{})
			d.lim.picture = 300 * time.Millisecond
			d.lim.batch = 300 * time.Millisecond
			lost(t, d, c, w.before)
		})
	}
	t.Run("helper ends", func(t *testing.T) {
		f.use(t)
		d := openFake(t, c, Options{})
		d.p.Stop()
		lost(t, d, c, 0)
	})
}

// A frame that is on the card when the driver fails can't be loaded, and says
// so.
func TestKeepLost(t *testing.T) {
	f := newFake(t)
	f.use(t)
	c := f.clip(t, "h264.mp4")
	draws(t, nodeNumber(node))
	d := openFake(t, c, Options{KeepOnCard: true})
	for _, p := range c.Packets {
		frames, err := d.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(frames) > 0 {
			d.p.Stop()
			if err := frames[0].Load(); !errors.Is(err, ErrLost) {
				t.Errorf("Load: %v", err)
			}
			frames[0].Release()
			return
		}
	}
	t.Fatal("no frame")
}

// What the computer can't decode is ErrUnsupported when the decoder is opened.
func TestUnsupported(t *testing.T) {
	f := newFake(t)
	h264, vp9 := f.clip(t, "h264.mp4"), f.clip(t, "vp9-10.mp4")
	for name, w := range map[string]struct {
		clip *clip
		env  string
		want string
	}{
		"profile":   {h264, "LIBVA_FAKE_PROFILES=,17,", "doesn't decode this kind"},
		"10 bits":   {vp9, "LIBVA_FAKE_PROFILES=,19,", "doesn't decode this kind"},
		"size":      {h264, "LIBVA_FAKE_MAX=64", "a picture of "},
		"no driver": {h264, "LIBVA_DRIVER_NAME=nothing", "no driver"},
	} {
		t.Run(name, func(t *testing.T) {
			f.use(t, w.env)
			d, err := Open(w.clip.Track, Options{Nodes: []string{node}})
			if err == nil {
				d.Close()
				t.Fatal("it opens")
			}
			if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), w.want) {
				t.Error(err)
			}
		})
	}
	f.use(t)
	if _, err := Open(h264.Track, Options{Nodes: []string{}}); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	none := filepath.Join(t.TempDir(), "none")
	if _, err := Open(h264.Track, Options{Nodes: []string{none}}); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	// The next card may do it.
	if d, err := Open(h264.Track, Options{Nodes: []string{none, node}}); err != nil {
		t.Error(err)
	} else {
		d.Close()
	}
	// 4:4:4 and 4:2:2 have no surfaces here.
	for _, name := range []string{"high422.mp4", "high444.mp4"} {
		path := "../h264/testdata/" + name
		if _, err := os.Stat(path); err != nil {
			continue
		}
		track, _ := hwtest.ReadFile(t, path)
		if _, err := Open(track, Options{Nodes: []string{node}}); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Containers may have the two fields of a frame in packets of their own, and the
// second may be missing: the first is shown with each line twice then.
func TestFields(t *testing.T) {
	f := newFake(t)
	f.use(t)
	draws(t, nodeNumber(node))
	c := f.clip(t, "fields-0.mp4")
	var apart, lone []media.Packet
	for _, p := range c.Packets {
		var parts [2][]byte
		k := -1
		for b := p.Data; len(b) >= 4; {
			n := 4 + binary.BigEndian.Uint32(b)
			if t := b[4] & 31; (t == 1 || t == 5) && b[5]&0x80 != 0 { // the first slice of a field
				k++
			}
			parts[max(k, 0)] = append(parts[max(k, 0)], b[:n]...)
			b = b[n:]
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
	for _, o := range []Options{{}, {KeepOnCard: true}} {
		d := openFake(t, c, o)
		hwtest.Play(t, d, c, apart)
		last := media.ToDuration(lone[len(lone)-1].PTS, c.Track.Timescale)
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

// A decoder uses surfaces and memory again, and gives all back when it is closed
// and its frames are released.
func TestMemory(t *testing.T) {
	f := newFake(t)
	f.use(t)
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{})
	for range 3 {
		hwtest.Play(t, d, c, c.Packets)
	}
	if n := len(d.pool.surfaces) + d.pool.out; n > d.s.slots+maxFlying+4 {
		t.Errorf("%d surfaces for %d slots", n, d.s.slots)
	}
	if n := len(d.pool.blocks); n > 8 {
		t.Errorf("%d frames' memory", n)
	}
	// Frames that nobody releases don't keep the pool.
	pool := d.pool
	for _, p := range c.Packets {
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
			t.Fatalf("%d are out", out)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The next frame isn't waited for: Decode returns before the card is done.
func TestNoWait(t *testing.T) {
	f := newFake(t)
	f.use(t, "LIBVA_FAKE_HANG=1")
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{})
	d.lim.picture, d.lim.batch = 200*time.Millisecond, 200*time.Millisecond
	start := time.Now()
	for i, p := range c.Packets[:maxFlying] {
		if n, err := d.Decode(p); err != nil || len(n) != 0 {
			t.Fatalf("packet %d: %d frames, %v", i, len(n), err)
		}
	}
	if n := time.Since(start); n > 150*time.Millisecond {
		t.Errorf("it waited for %v", n)
	}
}

// Damaged packets may not make the decoder tell the driver what makes no sense:
// the fake looks at that.
func TestHostile(t *testing.T) {
	f := newFake(t)
	f.use(t)
	for _, name := range []string{"pyramid.mp4", "tff.mp4", "opengop.mp4", "h265.mp4", "lists.mp4", "altref.ivf", "resize.ivf", "grain.ivf", "tiles.ivf"} {
		for _, c := range f.clips {
			if c.Name != name {
				continue
			}
			t.Run(string(c.Track.Codec)+"/"+name, func(t *testing.T) {
				f.use(t, "LIBVA_FAKE_ANY=1")
				d := openFake(t, c, Options{})
				seed := uint32(1)
				random := func(n int) int {
					seed = seed*1664525 + 1013904223
					return int(seed>>8) % n
				}
				for range 30 {
					packets := slices.Clone(c.Packets)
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
				hwtest.Play(t, d, c, c.Packets)
			})
		}
	}
}

// A stream that changes its size with every picture doesn't have the card hold
// surfaces for each.
func TestSizes(t *testing.T) {
	f := newFake(t)
	f.use(t)
	var keys []media.Packet
	first := f.clip(t, "h264.mp4")
	for _, c := range []*clip{first, f.clip(t, "crop.mp4")} {
		h, err := h264.New(c.Track.CodecPrivate)
		if err != nil {
			t.Fatal(err)
		}
		p := c.Packets[0]
		var sets []byte
		for _, u := range h.Params().Units {
			sets = append(binary.BigEndian.AppendUint32(sets, uint32(len(u))), u...)
		}
		p.Data = append(sets, p.Data...)
		keys = append(keys, p)
	}
	d := openFake(t, first, Options{})
	made := 0
	var last *session
	for i := range 20 {
		frames, err := d.Decode(keys[i%2])
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			f.Release()
		}
		if d.s != last {
			made, last = made+1, d.s
		}
		// What was shown or referred to last may go with the next picture.
		old := d.pool.out
		for _, x := range d.pool.surfaces {
			if x.s != d.s {
				old++
			}
		}
		if old > 6 {
			t.Fatalf("the card holds %d surfaces of other sizes", old)
		}
	}
	if made != 20 {
		t.Errorf("%d sessions for 20 sizes", made)
	}

	// Pictures over the limit never get to the driver, and the others go on.
	if _, err := Open(first.Track, Options{MaxPixels: 256}); !errors.Is(err, ErrTooLarge) {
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

func TestCardName(t *testing.T) {
	for in, want := range map[string]string{
		"Mesa Gallium driver 24.0.5 for AMD Radeon RX 580 Series (radeonsi, polaris10, LLVM 17.0.6, DRM 3.57, 6.8.0)": "AMD Radeon RX 580 Series",
		"Intel iHD driver for Intel(R) Gen Graphics - 24.1.0 ()":                                                      "Intel iHD driver for Intel(R) Gen Graphics",
		"Intel i965 driver for Intel(R) Haswell Mobile - 2.4.1":                                                       "Intel i965 driver for Intel(R) Haswell Mobile",
		"VA-API NVDEC driver [direct backend]":                                                                        "VA-API NVDEC driver [direct backend]",
		"bad\x1b[31m\n":                                                                                               "bad[31m", "": "",
	} {
		if got := cardName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A picture that is too large for the 16 bits of a VP9 picture's size is refused,
// whatever the driver says.
func TestLimit(t *testing.T) {
	for v, want := range map[uint32]int{0: 65535, attribNotSupported: 65535, 1 << 16: 65535, 1 << 20: 65535, 65535: 65535, 4096: 4096} {
		if got := limit(v); got != want {
			t.Errorf("limit(%#x) = %d, want %d", v, got, want)
		}
	}
	c := config{max: image.Pt(limit(0), limit(0))}
	if c.fits(image.Pt(16, 65536)) || c.fits(image.Pt(65536, 16)) || !c.fits(image.Pt(65535, 16)) {
		t.Error("a picture of 65536 pixels in one direction fits")
	}
}
