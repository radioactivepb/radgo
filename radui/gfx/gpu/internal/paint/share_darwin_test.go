//go:build arm64

package paint

import (
	"image"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// sharing counts what is uploaded to a device.Sharer.
type sharing struct {
	device.Device
	device.Sharer
	bytes, planes int
}

func (d *sharing) Submit(f *device.Frame) (device.Ticket, error) {
	d.bytes += f.Texels.Len()
	return d.Device.Submit(f)
}

func (d *sharing) Planes(handle uintptr, formats [2]device.Format, sizes [2]image.Point) ([2]device.Texture, error) {
	d.planes++
	return d.Sharer.Planes(handle, formats, sizes)
}

// The frames of VideoToolbox go to the screen without a copy, and look as when
// they are uploaded.
func TestShareVideoToolbox(t *testing.T) {
	const w, h = 200, 150
	inner := open(t).(*noRead)
	d := &sharing{Device: inner, Sharer: inner.Device.(device.Sharer)}
	p, plain := New(d, 1<<20), New(inner, 1<<20)
	defer p.Close()
	defer plain.Close()
	c, e := newCanvas(t, p, w, h), newCanvas(t, plain, w, h)
	defer c.Close()
	defer e.Close()
	for _, name := range []string{"h264.mp4", "h265-10.mp4", "h265-full.mp4"} {
		data, err := os.Open("../../../../../radlib/video/decode/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		defer data.Close()
		r, err := mp4.NewReader(data)
		if err != nil {
			t.Fatal(err)
		}
		var track media.Track
		for _, k := range r.Tracks() {
			if k.Kind == media.KindVideo {
				track = k
			}
		}
		dec, err := decode.Open(track, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer dec.Close()
		n := 0
		show := func(fs []*video.Frame, err error) {
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, f := range fs {
				pictures := [2]*gfx.Surface{}
				for i, x := range []*Canvas{c, e} {
					begin(t, x)
					f.Draw(x, gfx.Rect{W: w, H: h})
					end(t, x)
					pictures[i] = gfx.NewSurface(w, h)
					if err := inner.Device.Read(x.Texture(), image.Rect(0, 0, w, h), pictures[i].Pix, 4*w); err != nil {
						t.Fatal(err)
					}
				}
				if k, worst := difference(pictures[0], pictures[1], 0); k > 0 {
					t.Errorf("%s: frame %d: %d pixels, %s", name, n, k, worst)
				}
				f.Release()
				n++
			}
		}
		d.bytes, d.planes = 0, 0
		for {
			k, err := r.ReadPacket()
			if err != nil {
				break
			}
			if k.Track == track.ID {
				show(dec.Decode(k))
			}
		}
		show(dec.Drain())
		if d.bytes != 0 || d.planes == 0 || d.planes > n {
			t.Errorf("%s: %d bytes uploaded for %d frames, %d pairs of planes", name, d.bytes, n, d.planes)
		}
		t.Logf("%s with %+v: %d frames, %d pairs of planes", name, dec.Info(), n, d.planes)
	}
}
