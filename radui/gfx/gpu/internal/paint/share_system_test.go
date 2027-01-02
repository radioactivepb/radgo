//go:build (darwin && arm64) || (linux && (amd64 || arm64)) || windows

package paint

import (
	"bytes"
	"errors"
	"image"
	"os"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/internal/vidframe"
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
	t             *testing.T
	bytes, planes int
}

func (d *sharing) Submit(f *device.Frame) (device.Ticket, error) {
	d.bytes += f.Texels.Len()
	return d.Device.Submit(f)
}

func (d *sharing) Planes(s vidframe.Shared, formats [2]device.Format) ([2]device.Texture, error) {
	d.planes++
	ts, err := d.Sharer.Planes(s, formats)
	if err != nil {
		d.t.Errorf("%v: %v; the device is %x", s, err, d.Info().Card)
	}
	return ts, err
}

// The frames of the system's decoder go to the screen without a copy, and look
// as when they are uploaded.
func TestShareSystem(t *testing.T) {
	const w, h = 200, 150
	inner := open(t).(*noRead)
	sharer, ok := inner.Device.(device.Sharer)
	if !ok {
		t.Skip("the device can't draw from the memory of others")
	}
	d := &sharing{Device: inner, Sharer: sharer}
	id := inner.Info().Card
	defer vidframe.DrawsWith.Store(vidframe.DrawsWith.Swap(&id))
	drawsOn(id)
	p, plain := New(d, 1<<20), New(inner, 1<<20)
	defer p.Close()
	defer plain.Close()
	c, e := newCanvas(t, p, w, h), newCanvas(t, plain, w, h)
	defer c.Close()
	defer e.Close()
	names := []string{"h264.mp4", "h265-10.mp4", "h265-full.mp4", "av1.mp4", "vp9-10.mp4"}
	if runtime.GOOS == "windows" {
		// Without a video unit only the decoder of AV1 uses the card.
		vidframe.AnyCard = true
		defer func() { vidframe.AnyCard = false }()
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) { testShareSystem(t, name, d, inner, c, e) })
	}
}

func testShareSystem(t *testing.T, name string, d *sharing, inner *noRead, c, e *Canvas) {
	const w, h = 200, 150
	d.t = t
	track, packets := readVideo(t, "../../../../../radlib/video/decode/testdata/"+name)
	// The same frames in ordinary memory.
	var uploaded []*video.Frame
	decodeAll(t, track, packets, nil, func(f *video.Frame) { uploaded = append(uploaded, f) })
	foreign := false
	why := "nothing was said" // Windows says it
	note := func(s string) { why = s }
	defer vidframe.NotKept.Store(vidframe.NotKept.Swap(&note))
	n := 0
	d.bytes, d.planes = 0, 0
	info := decodeAll(t, track, packets, &decode.Options{KeepOnCard: true}, func(f *video.Frame) {
		// Only matching cards can share. Reading back a foreign frame
		// can make the decoder supply subsequent frames in memory.
		s, ok := vidframe.SharedOf(f)
		if n == 0 && ok {
			foreign = s.Card != d.Info().Card
		}
		if !ok && !foreign {
			everywhere := strings.HasPrefix(name, "h26") && runtime.GOOS != "windows"
			if !everywhere && n == 0 {
				t.Skip("not decoded on the card")
			}
			t.Fatalf("%s: frame %d can't be shared: %s", name, n, why)
		}
		pictures := [2]*gfx.Surface{}
		for i, x := range []*Canvas{c, e} {
			begin(t, x)
			[]*video.Frame{f, uploaded[n]}[i].Draw(x, gfx.Rect{W: w, H: h})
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
		uploaded[n].Release()
		n++
	})
	if foreign {
		if d.bytes == 0 || d.planes != 0 || n != len(uploaded) {
			t.Errorf("cross-device draw: %d bytes uploaded for %d frames of %d, %d imports", d.bytes, n, len(uploaded), d.planes)
		}
		t.Logf("cross-device upload: %s with %+v: %d frames", name, info, n)
		return
	}
	if d.bytes != 0 || d.planes == 0 || d.planes > n || n != len(uploaded) {
		t.Errorf("%s: %d bytes uploaded for %d frames of %d, %d pairs of planes", name, d.bytes, n, len(uploaded), d.planes)
	}
	t.Logf("shared: %s with %+v: %d frames, %d pairs of planes", name, info, n, d.planes)
}

func readVideo(t *testing.T, path string) (track media.Track, packets []media.Packet) {
	t.Helper()
	data, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	r, err := mp4.NewReader(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range r.Tracks() {
		if k.Kind == media.KindVideo {
			track = k
		}
	}
	for {
		p, err := r.ReadPacket()
		if err != nil {
			return track, packets
		}
		if p.Track == track.ID {
			p.Data = bytes.Clone(p.Data)
			packets = append(packets, p)
		}
	}
}

// runnerFault says why an error is the fault of the machine that runs the
// tests, "" if it isn't. A system's test file sets it.
var runnerFault = func(error) string { return "" }

// drawsOn tells decoders that know cards by another name which one draws.
var drawsOn = func(card [32]byte) {}

// decodeAll gives all frames to show. It skips the test without a decoder of
// the system's.
func decodeAll(t *testing.T, track media.Track, packets []media.Packet, o *decode.Options, show func(*video.Frame)) decode.Info {
	t.Helper()
	// The decoders that the tests TestKeepDraw of radlib/video/internal/vkvideo
	// and vaapi bring.
	for from, to := range map[string]string{"SHARE_TEST_LAYERS": "VK_INSTANCE_LAYERS", "SHARE_TEST_LIBRARIES": "LD_LIBRARY_PATH"} {
		if v := os.Getenv(from); v != "" {
			defer os.Setenv(to, os.Getenv(to))
			os.Setenv(to, v)
		}
	}
	d, err := decode.Open(track, o)
	if errors.Is(err, decode.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	take := func(fs []*video.Frame, err error) {
		t.Helper()
		if why := runnerFault(err); why != "" {
			t.Skip(why)
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range fs {
			show(f)
		}
	}
	for _, p := range packets {
		take(d.Decode(p))
	}
	take(d.Drain())
	return d.Info()
}
