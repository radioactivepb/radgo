package paint

import (
	"image"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// lender is a device that can draw from the memory of the frames in it, which
// it has copied. What it returns as tickets are done when it is told.
type lender struct {
	device.Device
	t       *testing.T
	frames  map[uintptr]*video.Frame
	planes  int // calls of Planes
	hold    bool
	uploads int
	refills int
}

type held struct {
	device.Ticket
	d *lender
}

func (h held) Done() bool { return !h.d.hold && h.Ticket.Done() }

func (d *lender) Submit(f *device.Frame) (device.Ticket, error) {
	d.uploads = f.Texels.Len()
	t, err := d.Device.Submit(f)
	return held{t, d}, err
}

func (d *lender) Planes(s vidframe.Shared, formats [2]device.Format) (ts [2]device.Texture, err error) {
	d.planes++
	v, sizes := d.frames[s.Handle], s.Sizes
	f, err := d.Device.NewFrame()
	if err != nil {
		return ts, err
	}
	for i := range ts {
		if ts[i], err = d.Device.NewTexture(formats[i], sizes[i].X, sizes[i].Y, false); err != nil {
			d.t.Fatal(err)
		}
		copyPlane(f.Upload(ts[i], image.Rectangle{Max: sizes[i]}, false), v.Planes[i], v.Stride[i], sizes[i].Y, 0)
	}
	_, err = d.Device.Submit(f)
	return ts, err
}

func (d *lender) Refilled([2]device.Texture) { d.refills++ }

// Frames in a decoder's memory are drawn from there, and are kept until the
// card is done with them.
func TestShare(t *testing.T) {
	const w, h = 60, 40
	before := vidframe.SharedOf
	defer func() { vidframe.SharedOf = before }()
	shared := map[*video.Frame]vidframe.Shared{}
	vidframe.SharedOf = func(f any) (vidframe.Shared, bool) {
		s, ok := shared[f.(*video.Frame)]
		return s, ok
	}
	d := &lender{Device: open(t), t: t, frames: map[uintptr]*video.Frame{}}
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	var released atomic.Int32 // by the timer of takeBack too
	for i, f := range []video.Format{video.NV12, video.P010} {
		// The picture is a part of what the decoder has.
		all := newFrame(t, f, w+16, h+8, uint64(i))
		at := image.Pt(6, 4)
		v := &video.Frame{Width: w - 1, Height: h - 1, Format: f, Stride: all.Stride, OnRelease: func(*video.Frame) { released.Add(1) }}
		v.Planes[0] = all.Planes[0][at.Y*all.Stride[0]+at.X*f.SampleBytes():]
		v.Planes[1] = all.Planes[1][at.Y/2*all.Stride[1]+at.X*f.SampleBytes():]
		handle := uintptr(i + 1)
		d.frames[handle] = all
		s := vidframe.Shared{Card: d.Info().Card, Handle: handle, ID: uint64(i), At: at, Sizes: [2]image.Point{{w + 16, h + 8}, {w/2 + 8, h/2 + 4}}}
		draw := func(v *video.Frame) *gfx.Surface {
			begin(t, c)
			v.Draw(c, gfx.Rect{W: w, H: h})
			v.Draw(c, gfx.Rect{X: 10, W: w, H: h})
			end(t, c)
			got := gfx.NewSurface(w, h)
			if err := d.Device.(*noRead).Device.Read(c.Texture(), image.Rect(0, 0, w, h), got.Pix, got.Stride); err != nil {
				t.Fatal(err)
			}
			return got
		}
		want := draw(v)
		if d.uploads == 0 || d.planes != i {
			t.Fatalf("%v: %d bytes uploaded, %d pairs of planes", f, d.uploads, d.planes)
		}
		other := s
		other.Card[0] ^= 1
		shared[v] = other
		if n, _ := difference(draw(v), want, 0); n != 0 || d.planes != i || p.unshared {
			t.Fatalf("foreign frame changed %d pixels or interfered with sharing", n)
		}
		shared[v] = s
		d.hold = true
		for range 3 {
			if n, worst := difference(draw(v), want, 0); n > 0 {
				t.Errorf("%v: %d pixels, %s", f, n, worst)
			}
		}
		// Its two pictures, if it is interlaced, come from the same memory.
		v.Interlaced, v.TopFirst = true, true
		later := v.Split()
		for _, x := range []*video.Frame{v, later} {
			copied := &video.Frame{Width: v.Width, Height: v.Height, Format: f, Planes: v.Planes, Stride: v.Stride, Interlaced: true, TopFirst: x == v}
			fromMemory := draw(x)
			if d.uploads != 0 {
				t.Errorf("%v: %d bytes uploaded of a part of a frame", f, d.uploads)
			}
			if n, worst := difference(fromMemory, draw(copied), 0); n > 0 {
				t.Errorf("%v, top %v: %d pixels, %s", f, x == v, n, worst)
			}
		}
		draw(v)
		later.Release()
		if d.uploads != 0 || d.planes != i+1 {
			t.Errorf("%v: %d bytes uploaded, %d pairs of planes", f, d.uploads, d.planes)
		}
		if d.refills != i+1 {
			t.Errorf("%v: %d frames in the memory", f, d.refills)
		}
		v.Release()
		if int(released.Load()) != i {
			t.Errorf("%v: released while the card draws with it", f)
		}
		p.takeBack()
		p.mu.Lock()
		d.hold = false
		p.mu.Unlock()
		back := func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.lent) == 0 }
		for end := time.Now().Add(5 * time.Second); !back() && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond) // it comes by itself
		}
		if !back() {
			t.Errorf("%v: still kept", f)
		}
	}
	for range 70 {
		begin(t, c)
		end(t, c)
	}
	if len(p.shared) != 0 {
		t.Errorf("%d decoder's memories are kept", len(p.shared))
	}
}
