//go:build linux

package wltest

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Screen captures the first output through zwlr_screencopy_manager_v1,
// to check what the compositor really shows.
type Screen struct {
	conn   *wayland.Conn
	shm    *wayland.Shm
	output *wayland.Output
	mgr    *screencopyManager
}

type screencopyManager struct{ wayland.Proxy }

func (*screencopyManager) Dispatch(uint16, *wayland.Decoder) error { return nil }

type screencopyFrame struct {
	wayland.Proxy
	format, w, h, stride uint32
	hasBuffer            bool
	yInvert              bool
	ready, failed        bool
}

func (f *screencopyFrame) Dispatch(op uint16, m *wayland.Decoder) error {
	switch op {
	case 0: // buffer
		f.format, f.w, f.h, f.stride = m.Uint(), m.Uint(), m.Uint(), m.Uint()
		f.hasBuffer = true
	case 1: // flags
		f.yInvert = m.Uint()&1 != 0
	case 2: // ready
		f.ready = true
	case 3: // failed
		f.failed = true
	}
	return nil
}

// NewScreen connects to the compositor in WAYLAND_DISPLAY.
func NewScreen() (*Screen, error) {
	d, err := wayland.Dial()
	if err != nil {
		return nil, err
	}
	c := d.Conn()
	reg, err := d.GetRegistry()
	if err != nil {
		c.Close()
		return nil, err
	}
	if err := c.Roundtrip(); err != nil {
		c.Close()
		return nil, err
	}
	s := &Screen{conn: c, shm: &wayland.Shm{}, output: &wayland.Output{}, mgr: &screencopyManager{}}
	for _, b := range []struct {
		iface string
		p     *wayland.Proxy
		obj   wayland.Object
	}{
		{"zwlr_screencopy_manager_v1", &s.mgr.Proxy, s.mgr},
		{"wl_shm", &s.shm.Proxy, s.shm},
		{"wl_output", &s.output.Proxy, s.output},
	} {
		g, ok := reg.Find(b.iface)
		if !ok {
			c.Close()
			return nil, errors.New("wltest: compositor lacks " + b.iface)
		}
		if err := reg.Bind(g, 1, b.p, b.obj); err != nil {
			c.Close()
			return nil, err
		}
	}
	return s, c.Roundtrip()
}

// Capture returns the output's pixels.
func (s *Screen) Capture() (*gfx.Surface, error) {
	f := &screencopyFrame{}
	s.conn.Register(&f.Proxy, f)
	if err := s.mgr.Send(0, func(e *wayland.Encoder) { e.Uint(f.ID()); e.Int(0); e.Uint(s.output.ID()) }); err != nil {
		return nil, err
	}
	for !f.hasBuffer && !f.failed {
		if err := s.conn.Dispatch(); err != nil {
			return nil, err
		}
	}
	defer f.Send(1, nil)
	if f.failed {
		return nil, errors.New("wltest: screencopy failed")
	}
	if f.format != wayland.FormatARGB8888 && f.format != wayland.FormatXRGB8888 {
		return nil, errors.New("wltest: unexpected screencopy format")
	}
	size := int(f.stride * f.h)
	file, err := memfd.Create("wltest-screen", size)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	pool, err := s.shm.CreatePool(file.FD, int32(size))
	if err != nil {
		return nil, err
	}
	buf, err := pool.CreateBuffer(0, int32(f.w), int32(f.h), int32(f.stride), f.format)
	pool.Destroy()
	if err != nil {
		return nil, err
	}
	defer buf.Destroy()
	if err := f.Send(0, func(e *wayland.Encoder) { e.Uint(buf.ID()) }); err != nil {
		return nil, err
	}
	for !f.ready && !f.failed {
		if err := s.conn.Dispatch(); err != nil {
			return nil, err
		}
	}
	if f.failed {
		return nil, errors.New("wltest: screencopy failed")
	}
	out := gfx.NewSurface(int(f.w), int(f.h))
	for y := 0; y < int(f.h); y++ {
		sy := y
		if f.yInvert {
			sy = int(f.h) - 1 - y
		}
		src := file.Data[sy*int(f.stride) : sy*int(f.stride)+int(f.w)*4]
		copy(out.Pix[y*out.Stride:], src)
		for x := 0; x < int(f.w); x++ {
			out.Pix[y*out.Stride+x*4+3] = 255 // XRGB
		}
	}
	return out, nil
}

// Close closes the connection.
func (s *Screen) Close() { s.conn.Close() }
