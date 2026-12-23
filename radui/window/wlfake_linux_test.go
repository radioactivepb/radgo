//go:build linux

package window

import (
	"encoding/binary"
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
	o       wlFakeOptions
	outputs []wlFakeOutput
	fds     []int           // received with requests, not yet taken
	nextID  uint32          // the next server-side object id
	conf    map[uint32]bool // surfaces configured
	top     uint32          // the latest xdg_toplevel and its xdg_surface
	xsurf   uint32
	// boundOut is each bound wl_output by object id.
	boundOut map[uint32]wlFakeOutput
	wmu      sync.Mutex // serializes writes
}

// wlFakeOptions say what the fake compositor offers.
type wlFakeOptions struct {
	Icons     bool // xdg_toplevel_icon_manager_v1
	XdgOutput bool // zxdg_output_manager_v1
	Outputs   []wlFakeOutput
	// Globals are announced too: names from 100 up, in order.
	Globals []wlFakeGlobal
	// Hook sees each request first, on the server's goroutine, and
	// returns true when it handled it. It may call send, bind, newID and
	// takeFD.
	Hook func(s *wlFake, iface string, id uint32, op uint16, args []byte) bool
}

// wlFakeGlobal is one more global for the registry.
type wlFakeGlobal struct {
	Interface string
	Version   uint32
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
	// The panel's wl_output.subpixel and the output's transform.
	subpixel, transform int32
}

var wle = binary.LittleEndian

const (
	wlFakeCompositor = 1
	wlFakeShm        = 2
	wlFakeWm         = 3
	wlFakeXdgOutMgr  = 4
	wlFakeIconMgr    = 5
)

// newWlFake starts the compositor and points WAYLAND_SOCKET at it.
func newWlFake(t *testing.T, o wlFakeOptions) *wlFake {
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
		o: o, outputs: o.Outputs, conf: map[uint32]bool{}, nextID: 0xff000000}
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
		if oobn > 0 { // fds go with the requests that take them, in order
			if msgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
				for _, m := range msgs {
					if fds, err := syscall.ParseUnixRights(&m); err == nil {
						s.mu.Lock()
						s.fds = append(s.fds, fds...)
						s.mu.Unlock()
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

// bind records that object id has interface iface.
func (s *wlFake) bind(id uint32, iface string) {
	s.mu.Lock()
	s.setIface(id, iface)
	s.mu.Unlock()
}

// newID allocates a server-side object id of interface iface.
func (s *wlFake) newID(iface string) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextID
	s.nextID++
	s.setIface(id, iface)
	return id
}

// takeFD returns the oldest fd received and not yet taken, or -1.
func (s *wlFake) takeFD() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.fds) == 0 {
		return -1
	}
	fd := s.fds[0]
	s.fds = s.fds[1:]
	return fd
}

func (s *wlFake) handle(id uint32, op uint16, a []byte) {
	s.mu.Lock()
	iface := s.ifaces[id]
	s.reqs = append(s.reqs, wlReq{iface, id, op, a})
	s.mu.Unlock()
	if s.o.Hook != nil && s.o.Hook(s, iface, id, op, a) {
		return
	}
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
			if s.o.XdgOutput {
				s.send(reg, 0, uint32(wlFakeXdgOutMgr), "zxdg_output_manager_v1", uint32(3))
			}
			if s.o.Icons {
				s.send(reg, 0, uint32(wlFakeIconMgr), "xdg_toplevel_icon_manager_v1", uint32(1))
			}
			for _, o := range s.outputs {
				s.send(reg, 0, o.name, "wl_output", uint32(4))
			}
			for i, g := range s.o.Globals {
				s.send(reg, 0, uint32(100+i), g.Interface, g.Version)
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
			s.bind(u(0), "wl_shm_pool")
			if fd := s.takeFD(); fd >= 0 {
				syscall.Close(fd) // the pool's memory is not read
			}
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
	s.send(id, 0, int32(0), int32(0), int32(600), int32(340), o.subpixel, "Fake", o.model, o.transform)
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
