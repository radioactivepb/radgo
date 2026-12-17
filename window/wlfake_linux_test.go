//go:build linux

package window

import (
	"encoding/binary"
	"errors"
	"image"
	"net"
	"os"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

// wlFake is a minimal in-process Wayland compositor for the window
// backend's tests: enough of wl_display, wl_registry, wl_compositor,
// wl_surface, wl_shm, xdg_wm_base, wl_output, zxdg_output_manager_v1 and
// xdg_toplevel_icon_manager_v1 for NewApp, NewWindow, SetSize, SetIcon
// and Monitors. It answers what the client waits for (sync, the first
// configure, output state) and records every request; the test sends
// other events itself. It reaches the client through WAYLAND_SOCKET.
type wlFake struct {
	t    *testing.T
	conn *net.UnixConn

	mu      sync.Mutex
	ifaces  map[uint32]string // object id -> interface
	reqs    []wlReq
	outputs []wlFakeOutput
	icons   bool            // offer xdg_toplevel_icon_manager_v1
	xdgOut  bool            // offer zxdg_output_manager_v1
	conf    map[uint32]bool // surfaces configured
	top     uint32          // the latest xdg_toplevel and its xdg_surface
	xsurf   uint32
	// boundOut is each bound wl_output by object id.
	boundOut map[uint32]wlFakeOutput
	wmu      sync.Mutex // serializes writes
}

type wlReq struct {
	iface string
	id    uint32
	op    uint16
	args  []byte
}

type wlFakeOutput struct {
	name          uint32 // registry name
	w, h, scale   int32
	lx, ly        int32 // logical position
	lw, lh        int32 // logical size
	refresh       int32 // mHz
	model, output string
}

var wle = binary.LittleEndian

const (
	wlFakeCompositor = 1
	wlFakeShm        = 2
	wlFakeWm         = 3
	wlFakeXdgOutMgr  = 4
	wlFakeIconMgr    = 5
)

// newWlFake starts the compositor with the given outputs and points
// WAYLAND_SOCKET at it.
func newWlFake(t *testing.T, icons, xdgOut bool, outs ...wlFakeOutput) *wlFake {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fds[0]), "fake-compositor")
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := &wlFake{t: t, conn: c.(*net.UnixConn), ifaces: map[uint32]string{1: "wl_display"},
		outputs: outs, icons: icons, xdgOut: xdgOut, conf: map[uint32]bool{}}
	t.Setenv("WAYLAND_SOCKET", strconv.Itoa(fds[1]))
	t.Cleanup(func() { s.conn.Close() })
	go s.serve()
	return s
}

func (s *wlFake) send(id uint32, op uint16, args ...any) {
	var body []byte
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			body = wle.AppendUint32(body, v)
		case int32:
			body = wle.AppendUint32(body, uint32(v))
		case string:
			body = wle.AppendUint32(body, uint32(len(v)+1))
			body = append(body, v...)
			body = append(body, 0)
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
		case []uint32:
			body = wle.AppendUint32(body, uint32(4*len(v)))
			for _, x := range v {
				body = wle.AppendUint32(body, x)
			}
		default:
			panic("wlFake: bad arg")
		}
	}
	m := wle.AppendUint32(nil, id)
	m = wle.AppendUint32(m, uint32(8+len(body))<<16|uint32(op))
	m = append(m, body...)
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.conn.Write(m)
}

func (s *wlFake) serve() {
	buf := make([]byte, 0, 1<<16)
	rd := make([]byte, 1<<16)
	oob := make([]byte, 1024)
	for {
		n, oobn, _, _, err := s.conn.ReadMsgUnix(rd, oob)
		if err != nil {
			return
		}
		if oobn > 0 { // fds of wl_shm.create_pool: not needed
			if msgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
				for _, m := range msgs {
					if fds, err := syscall.ParseUnixRights(&m); err == nil {
						for _, fd := range fds {
							syscall.Close(fd)
						}
					}
				}
			}
		}
		buf = append(buf, rd[:n]...)
		for len(buf) >= 8 {
			size := int(wle.Uint32(buf[4:]) >> 16)
			if size < 8 || len(buf) < size {
				break
			}
			id, op := wle.Uint32(buf), uint16(wle.Uint32(buf[4:]))
			s.handle(id, op, append([]byte(nil), buf[8:size]...))
			buf = buf[size:]
		}
	}
}

func str(b []byte) (string, []byte) {
	n := int(wle.Uint32(b))
	pad := (n + 3) &^ 3
	return string(b[4 : 4+n-1]), b[4+pad:]
}

func (s *wlFake) setIface(id uint32, iface string) {
	s.ifaces[id] = iface
}

func (s *wlFake) handle(id uint32, op uint16, a []byte) {
	s.mu.Lock()
	iface := s.ifaces[id]
	s.reqs = append(s.reqs, wlReq{iface, id, op, a})
	s.mu.Unlock()
	u := func(i int) uint32 { return wle.Uint32(a[4*i:]) }
	switch iface {
	case "wl_display":
		switch op {
		case 0: // sync
			s.send(u(0), 0, uint32(0))
		case 1: // get_registry
			s.mu.Lock()
			s.setIface(u(0), "wl_registry")
			s.mu.Unlock()
			reg := u(0)
			s.send(reg, 0, uint32(wlFakeCompositor), "wl_compositor", uint32(6))
			s.send(reg, 0, uint32(wlFakeShm), "wl_shm", uint32(1))
			s.send(reg, 0, uint32(wlFakeWm), "xdg_wm_base", uint32(6))
			if s.xdgOut {
				s.send(reg, 0, uint32(wlFakeXdgOutMgr), "zxdg_output_manager_v1", uint32(3))
			}
			if s.icons {
				s.send(reg, 0, uint32(wlFakeIconMgr), "xdg_toplevel_icon_manager_v1", uint32(1))
			}
			for _, o := range s.outputs {
				s.send(reg, 0, o.name, "wl_output", uint32(4))
			}
		}
	case "wl_registry": // bind(name, interface, version, id)
		name := u(0)
		ifc, rest := str(a[4:])
		nid := wle.Uint32(rest[4:])
		s.mu.Lock()
		s.setIface(nid, ifc)
		s.mu.Unlock()
		if ifc == "wl_output" {
			for _, o := range s.outputs {
				if o.name == name {
					s.sendOutput(nid, o)
				}
			}
		}
	case "wl_compositor":
		if op == 0 {
			s.mu.Lock()
			s.setIface(u(0), "wl_surface")
			s.mu.Unlock()
		}
	case "xdg_wm_base":
		if op == 2 {
			s.mu.Lock()
			s.setIface(u(0), "xdg_surface")
			s.mu.Unlock()
		}
	case "xdg_surface":
		if op == 1 {
			s.mu.Lock()
			s.setIface(u(0), "xdg_toplevel")
			s.top, s.xsurf = u(0), id
			s.mu.Unlock()
		}
	case "wl_surface":
		if op == 6 { // commit: the first one gets a configure
			s.mu.Lock()
			first := !s.conf[id]
			s.conf[id] = true
			top, xs := s.top, s.xsurf
			s.mu.Unlock()
			if first {
				s.send(top, 0, int32(0), int32(0), []uint32{})
				s.send(xs, 0, uint32(1))
			}
		}
	case "wl_shm":
		if op == 0 {
			s.mu.Lock()
			s.setIface(u(0), "wl_shm_pool")
			s.mu.Unlock()
		}
	case "wl_shm_pool":
		if op == 0 {
			s.mu.Lock()
			s.setIface(u(0), "wl_buffer")
			s.mu.Unlock()
		}
	case "zxdg_output_manager_v1":
		if op == 1 { // get_xdg_output(id, output)
			s.mu.Lock()
			s.setIface(u(0), "zxdg_output_v1")
			out := s.boundOut[u(1)]
			s.mu.Unlock()
			s.send(u(0), 0, out.lx, out.ly)
			s.send(u(0), 1, out.lw, out.lh)
			s.send(u(1), 2) // wl_output.done (v3 xdg-output)
		}
	case "xdg_toplevel_icon_manager_v1":
		if op == 1 {
			s.mu.Lock()
			s.setIface(u(0), "xdg_toplevel_icon_v1")
			s.mu.Unlock()
		}
	}
}

func (s *wlFake) sendOutput(id uint32, o wlFakeOutput) {
	s.mu.Lock()
	if s.boundOut == nil {
		s.boundOut = map[uint32]wlFakeOutput{}
	}
	s.boundOut[id] = o
	s.mu.Unlock()
	s.send(id, 0, int32(0), int32(0), int32(600), int32(340), int32(0), "Fake", o.model, int32(0))
	s.send(id, 1, uint32(3), o.w, o.h, o.refresh) // current | preferred
	s.send(id, 3, o.scale)
	s.send(id, 4, o.output)
	s.send(id, 2)
}

// requests returns the requests recorded so far on interface iface.
func (s *wlFake) requests(iface string) []wlReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []wlReq
	for _, r := range s.reqs {
		if r.iface == iface {
			out = append(out, r)
		}
	}
	return out
}

// acked reports whether the client acknowledged configure serial.
func (s *wlFake) acked(serial uint32) bool {
	for _, r := range s.requests("xdg_surface") {
		if r.op == 4 && wle.Uint32(r.args) == serial {
			return true
		}
	}
	return false
}

// boundOutput returns the client's object id for the output with
// registry name name.
func (s *wlFake) boundOutput(name uint32) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, o := range s.boundOut {
		if o.name == name {
			return id
		}
	}
	return 0
}

// pump polls the app until ok returns true or a second passes.
func wlPump(t *testing.T, a *App, what string, ok func() bool) []Event {
	t.Helper()
	var evs []Event
	for end := time.Now().Add(2 * time.Second); ; {
		for e := range a.PollTimeout(10 * time.Millisecond) {
			evs = append(evs, e)
		}
		if ok() {
			return evs
		}
		if time.Now().After(end) {
			t.Fatalf("%s: timed out; events %#v", what, evs)
		}
	}
}

func TestWaylandFakeSizeIconMonitors(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	s := newWlFake(t, true, true,
		wlFakeOutput{name: 20, w: 3840, h: 2160, scale: 2, lw: 2560, lh: 1440, refresh: 60000, model: "Wide", output: "DP-1"},
		wlFakeOutput{name: 21, w: 1920, h: 1080, scale: 1, lx: 2560, lw: 1920, lh: 1080, refresh: 144000, model: "Fast", output: "HDMI-A-1"},
	)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	ms, err := a.Monitors()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Name != "DP-1" || !ms[0].Primary || ms[0].Scale != 1.5 || ms[0].Bounds.W != 2560 ||
		ms[1].Name != "HDMI-A-1" || ms[1].Bounds.X != 2560 || ms[1].RefreshHz != 144 {
		t.Fatalf("monitors %+v", ms)
	}
	w, err := a.NewWindow(Options{Title: "fake", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow) // client-side decorations: the fake has no decoration manager
	if _, ok := w.Monitor(); ok {
		t.Error("monitor before wl_surface.enter")
	}
	s.send(ww.surface.ID(), 0, s.boundOutput(21)) // wl_surface.enter
	wlPump(t, a, "enter", func() bool { _, ok := w.Monitor(); return ok })
	if m, _ := w.Monitor(); m.Name != "HDMI-A-1" {
		t.Errorf("window monitor %+v", m)
	}

	// The compositor picks a size first.
	configure := func(width, height int32, serial uint32) {
		s.send(s.top, 0, width, height, []uint32{4}) // activated
		s.send(s.xsurf, 0, serial)
	}
	configure(640, 480, 2)
	wlPump(t, a, "first size", func() bool { gw, _ := w.Size(); return gw == 640 })

	// SetSize: a new window geometry and a ResizeEvent.
	for range a.PollTimeout(0) {
	}
	if err := w.SetSize(500, 400); err != nil {
		t.Fatal(err)
	}
	if gw, gh := w.Size(); gw != 500 || gh != 400 {
		t.Fatalf("size %dx%d", gw, gh)
	}
	evs := wlPump(t, a, "geometry", func() bool {
		for _, r := range s.requests("xdg_surface") {
			if r.op == 3 && int32(wle.Uint32(r.args[8:])) == 500 {
				return true
			}
		}
		return false
	})
	if len(evs) == 0 {
		t.Error("no ResizeEvent after SetSize")
	} else if r, ok := evs[0].(ResizeEvent); !ok || r.Width != 500 || r.Height != 400 {
		t.Errorf("first event %#v", evs[0])
	}
	// The compositor repeats its last size (on a focus change): kept.
	configure(640, 480, 3)
	wlPump(t, a, "repeated configure", func() bool { return s.acked(3) })
	if gw, gh := w.Size(); gw != 500 || gh != 400 {
		t.Errorf("size %dx%d after a repeated configure, want 500x400", gw, gh)
	}
	// An interactive resize wins.
	configure(700, 520, 4)
	wlPump(t, a, "resize", func() bool { gw, _ := w.Size(); return gw == 700 })
	// Maximized: SetSize is dropped.
	s.send(s.top, 0, int32(1000), int32(800), []uint32{1, 4})
	s.send(s.xsurf, 0, uint32(5))
	wlPump(t, a, "maximize", func() bool { return w.State().Maximized })
	if err := w.SetSize(300, 300); err != nil {
		t.Fatal(err)
	}
	if gw, _ := w.Size(); gw != 1000 {
		t.Errorf("maximized window resized to width %d", gw)
	}

	// SetIcon: create_icon, two add_buffers, set_icon.
	if err := w.SetIcon(demoIconImage(16), demoIconImage(32)); err != nil {
		t.Fatal(err)
	}
	wlPump(t, a, "icon", func() bool {
		return len(s.requests("xdg_toplevel_icon_v1")) >= 3 && len(s.requests("xdg_toplevel_icon_manager_v1")) >= 2
	})
	var adds int
	for _, r := range s.requests("xdg_toplevel_icon_v1") {
		if r.op == 2 {
			adds++
		}
	}
	if adds != 2 {
		t.Errorf("%d add_buffer requests", adds)
	}

	// The output goes away: a MonitorEvent, and the window's monitor goes.
	for range a.PollTimeout(0) {
	}
	s.send(2, 1, uint32(21)) // wl_registry.global_remove; the registry is id 2
	evs = wlPump(t, a, "removal", func() bool { ms, _ := a.Monitors(); return len(ms) == 1 })
	var list, win bool
	for _, e := range evs {
		if me, ok := e.(MonitorEvent); ok {
			list = list || me.Window == nil
			win = win || me.Window == w
		}
	}
	if !list || !win {
		t.Errorf("events %#v", evs)
	}
	if _, ok := w.Monitor(); ok {
		t.Error("window still on the removed output")
	}
}

func TestWaylandFakeNoIconProtocol(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	newWlFake(t, false, false, wlFakeOutput{name: 9, w: 2048, h: 1536, scale: 2, output: "eDP-1"})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetIcon(demoIconImage(16)); !errors.Is(err, ErrIconUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("SetIcon without xdg-toplevel-icon: %v", err)
	}
	// wl_output only: the mode over the scale.
	ms, _ := a.Monitors()
	if len(ms) != 1 || ms[0].Bounds.W != 1024 || ms[0].Bounds.H != 768 || ms[0].Scale != 2 {
		t.Errorf("monitors %+v", ms)
	}
}

func demoIconImage(n int) image.Image { return image.NewNRGBA(image.Rect(0, 0, n, n)) }
