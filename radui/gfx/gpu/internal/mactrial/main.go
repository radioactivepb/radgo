//go:build darwin && arm64

// Command mactrial is the trial of #509 on the Mac: a second process draws
// with the graphics card into the pictures that the app's window shows.
//
//	inside  no second process, as in 0.6, to compare with
//	helper  the app makes the pictures (IOSurfaces) and hands each of them to
//	        the helper through a Mach port, once; orders go through a pipe
//
// It isn't meant to be kept.
package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/window"
)

const nameVar = "RADGO_TRIAL_PORT"

func init() { runtime.LockOSThread() } // AppKit wants the first thread

func main() {
	ways := flag.String("ways", "inside,helper", "what to try")
	serving := flag.Bool("serve", false, "be the helper")
	flag.Parse()
	err := objc.Load() // both processes call the system's functions with it
	if err == nil {
		err = objc.Framework("IOSurface")
	}
	if err != nil {
	} else if *serving {
		err = serve()
	} else if list := strings.Split(*ways, ","); len(list) > 1 {
		err = each(list)
	} else {
		err = run(*ways)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mactrial:", err)
		os.Exit(1)
	}
}

// each runs the ways in a process of its own each, so that what one loads
// doesn't count as another's memory.
func each(ways []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for _, way := range ways {
		c := exec.Command(exe, "-ways", way)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			fmt.Printf("%-6s FAILED %v\n", way, err)
		}
	}
	return nil
}

// Mach ports.

type machHeader struct {
	Bits, Size, Remote, Local, Voucher uint32
	ID                                 int32
}

// machMessage is a message with one port and three numbers, and room for the
// trailer that says who sent it.
type machMessage struct {
	machHeader
	Descriptors uint32
	Port        uint32
	_           uint32
	Kind        uint32 // 0, the disposition and the type, in 16, 8 and 8 bits
	Data        [3]int32
	Trailer     [17]uint32
}

const (
	complexBit         = 0x80000000
	copySend, makeSend = 19, 20
	sendMsg, rcvMsg    = 1, 2
	sendTimeout        = 0x10
	rcvTimeout         = 0x100
	auditTrailer       = 3 << 24
	messageSize        = uint32(unsafe.Offsetof(machMessage{}.Trailer))
)

// mach calls a function that returns 0 if all went well.
//
//go:uintptrescapes
func mach(what string, args ...uintptr) error {
	fn := objc.Func(what)
	if fn == 0 {
		return errors.New("no function " + what)
	}
	if r := uint32(ffi.Call(fn, args...)); r != 0 {
		return fmt.Errorf("%s: %#x", what, r)
	}
	return nil
}

func global32(name string) uintptr { return uintptr(uint32(ffi.Deref(objc.Func(name)))) }

func port() (p uint32, err error) {
	const receive = 1
	err = mach("mach_port_allocate", global32("mach_task_self_"), receive, uintptr(unsafe.Pointer(&p)))
	return p, err
}

func dropPort(p uint32) { _ = mach("mach_port_deallocate", global32("mach_task_self_"), uintptr(p)) }

func (m *machMessage) send(to uint32) error {
	m.Bits |= copySend
	m.Size, m.Remote = messageSize, to
	return mach("mach_msg", uintptr(unsafe.Pointer(m)), sendMsg|sendTimeout, uintptr(messageSize), 0, 0, 1000, 0)
}

func (m *machMessage) receive(from uint32, timeout time.Duration) error {
	*m = machMessage{}
	return mach("mach_msg", uintptr(unsafe.Pointer(m)), rcvMsg|rcvTimeout|auditTrailer, 0, unsafe.Sizeof(*m), uintptr(from), uintptr(timeout.Milliseconds()), 0)
}

// sender returns the process that sent a received message. The kernel says so.
func (m *machMessage) sender() int {
	const token, pid = 5, 5 // after five words; the pid is the sixth of its eight
	at := unsafe.Add(unsafe.Pointer(m), m.Size)
	return int(unsafe.Slice((*uint32)(at), token+8)[token+pid])
}

// Orders.

type op int32

const (
	opOpen    op = iota
	opPicture    // take the next one from the port
	opDraw       // on picture N, and wait until the card has drawn it
	opSend       // the same, but only until the driver has taken the frame over
	opPing
	opEndDraw // end the process after a frame was sent off, before the driver has it for sure
	opHang
)

type order struct {
	Op, N, Line int32
	Color, Edge uint32 // premultiplied, blue in the lowest byte
	_           int32
	Ref         uint64 // inside the app: the IOSurface
}

type answer struct {
	N   int64
	Len int32
	Err [500]byte
}

func (a *answer) err() error {
	if a.Len == 0 {
		return nil
	}
	return errors.New(string(a.Err[:a.Len]))
}

// painter carries out orders, in the helper or inside the app.
type painter struct {
	d        *metal.Device
	port     uint32
	pictures map[int32]device.Texture
}

func (p *painter) do(o order) (a answer) {
	var err error
	switch op(o.Op) {
	case opOpen:
		p.pictures = map[int32]device.Texture{}
		if p.d, err = metal.Open(metal.Options{}); err == nil {
			a.N = int64(copy(a.Err[:], p.d.Info().Name))
		}
	case opPicture:
		err = p.take(o)
	case opDraw, opSend, opEndDraw:
		err = p.draw(o)
	case opHang:
		for {
			time.Sleep(time.Hour)
		}
	}
	if err != nil {
		a.Len = int32(copy(a.Err[:], err.Error()))
	}
	return a
}

// take gets a picture. Only the last few are kept, as the app does.
func (p *painter) take(o order) error {
	ref, n := uintptr(o.Ref), o.N
	if ref == 0 {
		var m machMessage
		if err := m.receive(p.port, 2*time.Second); err != nil {
			return err
		}
		ref = ffi.Call(objc.Func("IOSurfaceLookupFromMachPort"), uintptr(m.Port))
		dropPort(m.Port)
		if ref == 0 {
			return errors.New("the port has no picture")
		}
		defer ffi.Call(objc.Func("CFRelease"), ref) // the texture holds it
		n = m.Data[0]
	}
	get := func(what string) int { return int(ffi.Call(objc.Func("IOSurfaceGet"+what), ref)) }
	t, err := p.d.NewShared(ref, get("Width"), get("Height"))
	if err != nil {
		return err
	}
	for k, old := range p.pictures {
		if k <= n-4 {
			old.Free()
			delete(p.pictures, k)
		}
	}
	p.pictures[n] = t
	return nil
}

func (p *painter) draw(o order) error {
	to := p.pictures[o.N]
	if to == nil {
		return fmt.Errorf("no picture %d", o.N)
	}
	size := to.Size()
	f, err := p.d.NewFrame()
	if err != nil {
		return err
	}
	var used []device.Texture // until the frame is sent off
	defer func() {
		for _, t := range used {
			t.Free()
		}
	}()
	fill := func(at image.Rectangle, c uint32) error {
		t, err := p.d.NewTexture(device.BGRA8, at.Dx(), at.Dy(), true)
		if err != nil {
			return err
		}
		used = append(used, t)
		f.Pass(t, device.Clear, [4]float32{float32(c>>16&255) / 255, float32(c>>8&255) / 255, float32(c&255) / 255, float32(c>>24) / 255})
		f.Copy(to, at.Min, t, image.Rectangle{Max: at.Size()})
		return nil
	}
	n := min(int(o.Line), size.X, size.Y)
	for _, z := range []struct {
		at image.Rectangle
		c  uint32
	}{{image.Rectangle{Max: size}, o.Color}, {image.Rect(size.X-n, 0, size.X, size.Y), o.Edge}, {image.Rect(0, size.Y-n, size.X, size.Y), o.Edge}} {
		if err := fill(z.at, z.c); err != nil {
			p.d.Drop(f)
			return err
		}
	}
	t, err := p.d.Submit(f)
	if err != nil {
		return err
	}
	if op(o.Op) == opEndDraw {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}
	p.d.Scheduled(t)
	if op(o.Op) == opDraw && !t.Wait(5*time.Second) {
		return errors.New("the card takes too long")
	}
	return p.d.Err()
}

// serve is the helper. It makes no window and never talks to AppKit.
func serve() error {
	name := append([]byte(os.Getenv(nameVar)), 0)
	var app uint32
	if err := mach("bootstrap_look_up", global32("bootstrap_port"), uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&app))); err != nil {
		return err
	}
	mine, err := port()
	if err != nil {
		return err
	}
	hello := &machMessage{machHeader: machHeader{Bits: makeSend << 8, Local: mine, ID: 1}}
	if err := hello.send(app); err != nil {
		return err
	}
	p := &painter{port: mine}
	for {
		var o order
		if err := binary.Read(os.Stdin, binary.LittleEndian, &o); err != nil {
			return nil // the app has ended
		}
		a := p.do(o)
		if err := binary.Write(os.Stdout, binary.LittleEndian, &a); err != nil {
			return nil
		}
	}
}

// helper is a running one, or a painter inside the app.
type helper struct {
	inside *painter
	cmd    *exec.Cmd
	in     io.WriteCloser
	got    chan answer
	port   uint32 // to send pictures to
}

var (
	errEnded = errors.New("the helper has ended")
	errLate  = errors.New("no answer in time")
	doorName = fmt.Sprintf("win.radon.radgo.trial.%d", os.Getpid())
	door     uint32 // where helpers say hello
)

func start(way string) (*helper, error) {
	if way == "inside" {
		return &helper{inside: &painter{}}, nil
	}
	if door == 0 {
		name := append([]byte(doorName), 0)
		if err := mach("bootstrap_check_in", global32("bootstrap_port"), uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&door))); err != nil {
			return nil, err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	h := &helper{cmd: exec.Command(exe, "-serve"), got: make(chan answer, 64)}
	h.cmd.Stderr = os.Stderr
	h.cmd.Env = append(os.Environ(), nameVar+"="+doorName)
	if h.in, err = h.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := h.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := h.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		defer close(h.got)
		for {
			var a answer
			if binary.Read(out, binary.LittleEndian, &a) != nil {
				return
			}
			h.got <- a
		}
	}()
	var m machMessage
	if err := m.receive(door, 5*time.Second); err != nil {
		return nil, fmt.Errorf("no hello from the helper: %w", err)
	}
	if got := m.sender(); got != h.cmd.Process.Pid {
		return nil, fmt.Errorf("hello from process %d, the helper is %d", got, h.cmd.Process.Pid)
	}
	h.port = m.Remote
	return h, nil
}

func (h *helper) send(o order) error {
	if binary.Write(h.in, binary.LittleEndian, &o) != nil {
		return errEnded
	}
	return nil
}

func (h *helper) do(o order, timeout time.Duration) (answer, error) {
	if h.inside != nil {
		a := h.inside.do(o)
		return a, a.err()
	}
	if err := h.send(o); err != nil {
		return answer{}, err
	}
	select {
	case a, ok := <-h.got:
		if !ok {
			return a, errEnded
		}
		return a, a.err()
	case <-time.After(timeout):
		return answer{}, errLate
	}
}

func (h *helper) stop() {
	if h.inside != nil {
		if h.inside.d != nil {
			h.inside.d.Close()
		}
		return
	}
	_ = h.cmd.Process.Kill()
	_ = h.cmd.Wait()
	dropPort(h.port)
}

// give hands a picture over.
func (h *helper) give(s *darwin.Surface, n int32) error {
	o := order{Op: int32(opPicture), N: n}
	if h.inside != nil {
		o.Ref = uint64(s.Ref)
		_, err := h.do(o, 0)
		return err
	}
	p := uint32(ffi.Call(darwin.Func("IOSurfaceCreateMachPort"), s.Ref))
	if p == 0 {
		return errors.New("no port for the picture")
	}
	defer dropPort(p)
	m := &machMessage{machHeader: machHeader{Bits: complexBit, ID: 2}, Descriptors: 1, Port: p, Kind: copySend << 16, Data: [3]int32{n}}
	if err := m.send(h.port); err != nil {
		return err
	}
	_, err := h.do(o, 5*time.Second)
	return err
}

// The app.

const (
	blue   = 0xff1428dc
	yellow = 0xffffe600
	red    = 0xffd01010
	half   = 0x800a146e // blue, half see-through
	line   = 12
)

type picture struct {
	*darwin.Surface
	n     int32
	shown int
}

type trial struct {
	way      string
	app      *window.App
	w        *window.Window
	help     *helper
	pictures []*picture
	n        int32 // of the last one made
	shows    int
	waits    int // for the screen to give a picture back
	most     int // pictures at once
	lost     int // pictures that the screen didn't give back
}

func (t *trial) say(format string, args ...any) {
	fmt.Printf("%-6s  %s\n", t.way, fmt.Sprintf(format, args...))
}

// pump handles events for a while.
func (t *trial) pump(d time.Duration) {
	for end := time.Now().Add(d); ; {
		for range t.app.PollTimeout(max(min(time.Until(end), 5*time.Millisecond), 0)) {
		}
		if !time.Now().Before(end) {
			return
		}
	}
}

func (t *trial) layer() darwin.ID { return darwin.ID(t.w.Native()).Send("layer") }

// next returns a picture of the window's size that the screen doesn't use.
func (t *trial) next() (*picture, error) {
	fw, fh := t.w.FramebufferSize()
	t.pictures = slices.DeleteFunc(t.pictures, func(p *picture) bool {
		if p.W == fw && p.H == fh {
			return false
		}
		p.Release()
		return true
	})
	for until := time.Now().Add(200 * time.Millisecond); ; {
		for _, p := range t.pictures {
			if p.shown != t.shows && !p.InUse() {
				return p, nil
			}
		}
		if len(t.pictures) < 3 {
			break
		}
		if time.Now().After(until) {
			// As the renderer does: leave the oldest to the screen.
			old := slices.MinFunc(t.pictures, func(a, b *picture) int { return a.shown - b.shown })
			old.Release()
			t.pictures = slices.DeleteFunc(t.pictures, func(p *picture) bool { return p == old })
			t.lost++
			break
		}
		t.waits++
		t.pump(time.Millisecond)
	}
	s, err := darwin.NewSurface(fw, fh)
	if err != nil {
		return nil, err
	}
	t.n++
	p := &picture{Surface: s, n: t.n, shown: -1}
	if err := t.help.give(s, p.n); err != nil {
		s.Release()
		return nil, err
	}
	t.pictures = append(t.pictures, p)
	t.most = max(t.most, len(t.pictures))
	return p, nil
}

func (t *trial) show(p *picture) {
	tx := darwin.Class("CATransaction")
	tx.Send("begin")
	tx.Send("setDisableActions:", true)
	t.layer().Send("setContentsScale:", t.w.Scale())
	t.layer().Send("setContents:", darwin.ID(p.Ref))
	tx.Send("commit")
	t.shows++
	p.shown = t.shows
}

// frame has the card draw a frame, and shows it.
func (t *trial) frame(o op, c uint32) error {
	p, err := t.next()
	if err != nil {
		return err
	}
	edge := uint32(yellow)
	if c == half {
		edge = half
	}
	if _, err := t.help.do(order{Op: int32(o), N: p.n, Line: line, Color: c, Edge: edge}, 5*time.Second); err != nil {
		return err
	}
	t.show(p)
	return nil
}

// cpu has the CPU renderer draw a frame.
func (t *trial) cpu(c gfx.Color) {
	t.w.Framebuffer().Clear(c)
	t.w.Present()
}

// check looks at what the window's layer shows.
func (t *trial) check(what string, want uint32, edge bool) {
	fw, fh := t.w.FramebufferSize()
	got, err := t.look()
	switch {
	case err != nil:
		t.say("WRONG %s: %v", what, err)
	case got.W != fw || got.H != fh:
		t.say("WRONG %s: a picture of %d x %d in a window of %d x %d", what, got.W, got.H, fw, fh)
	case !near(got, fw/2, fh/2, want) || edge && (!near(got, fw-line/2, fh/2, yellow) || !near(got, fw/2, fh-line/2, yellow)):
		t.say("WRONG %s: %v in the middle, %v at the right edge", what, pixel(got, fw/2, fh/2), pixel(got, fw-line/2, fh/2))
	default:
		t.say("ok    %s", what)
	}
}

func pixel(s *gfx.Surface, x, y int) [4]byte { return [4]byte(s.Pix[y*s.Stride+4*x:]) }

func near(s *gfx.Surface, x, y int, c uint32) bool {
	for i, b := range pixel(s, x, y) {
		if d := int(b) - int(c>>(8*i)&255); d > 2 || d < -2 {
			return false
		}
	}
	return true
}

func (t *trial) look() (*gfx.Surface, error) {
	ref := uintptr(t.layer().Send("contents"))
	if ref == 0 {
		return nil, errors.New("the window's layer is empty")
	}
	get := func(what string) int { return int(ffi.Call(darwin.Func("IOSurfaceGet"+what), ref)) }
	s := &darwin.Surface{Ref: ref, W: get("Width"), H: get("Height"), Stride: get("BytesPerRow")}
	pix, err := s.Lock() // waits for the card
	if err != nil {
		return nil, err
	}
	defer s.Unlock()
	return gfx.NewSurfaceFrom(slices.Clone(pix), s.W, s.H, s.Stride), nil
}

// connect starts a helper and has it draw the first frame.
func (t *trial) connect(quiet bool) error {
	begin := time.Now()
	for _, p := range t.pictures {
		p.Release()
	}
	t.pictures = nil
	var err error
	if t.help, err = start(t.way); err != nil {
		return err
	}
	ready := time.Since(begin)
	a, err := t.help.do(order{Op: int32(opOpen)}, 30*time.Second)
	if err != nil {
		return fmt.Errorf("opening the card: %w", err)
	}
	opened := time.Since(begin)
	if err := t.frame(opDraw, blue); err != nil {
		return fmt.Errorf("the first frame: %w", err)
	}
	if !quiet {
		t.say("      %s; helper there after %d ms, card open after %d ms, first frame after %d ms",
			a.Err[:a.N], ready.Milliseconds(), opened.Milliseconds(), time.Since(begin).Milliseconds())
	}
	return nil
}

func times(l []time.Duration) string {
	if len(l) == 0 {
		return "none"
	}
	slices.Sort(l)
	ms := func(d time.Duration) float64 { return d.Seconds() * 1e3 }
	return fmt.Sprintf("median %.3f ms, 95 %% %.3f ms, longest %.3f ms", ms(l[len(l)/2]), ms(l[len(l)*95/100]), ms(l[len(l)-1]))
}

func (t *trial) speed() error {
	var l []time.Duration
	for range 2000 {
		begin := time.Now()
		if _, err := t.help.do(order{Op: int32(opPing)}, time.Second); err != nil {
			return err
		}
		l = append(l, time.Since(begin))
	}
	t.say("time  nothing, there and back: %s", times(l))
	for _, k := range []struct {
		what string
		op   op
	}{{"a frame, taken over by the driver", opSend}, {"a frame, drawn", opDraw}} {
		l, t.waits, t.most, t.lost = nil, 0, 0, 0
		for range 240 {
			begin := time.Now()
			if err := t.frame(k.op, blue); err != nil {
				return fmt.Errorf("%s: %w", k.what, err)
			}
			l = append(l, time.Since(begin))
			t.pump(max(time.Second/60-time.Since(begin), 0)) // as an app that animates
		}
		t.say("time  %s: %s; at most %d pictures, waited %d times for one, %d never came back", k.what, times(l), t.most, t.waits, t.lost)
	}
	// Every size needs new pictures.
	l = nil
	wrong := 0
	for i := range 60 {
		if err := t.w.SetSize(400+i%30*8, 300+i%30*5); err != nil {
			return err
		}
		t.pump(5 * time.Millisecond)
		begin := time.Now()
		if err := t.frame(opSend, blue); err != nil {
			return fmt.Errorf("resizing: %w", err)
		}
		l = append(l, time.Since(begin))
		fw, fh := t.w.FramebufferSize()
		if s, err := t.look(); err != nil || s.W != fw || s.H != fh || !near(s, fw-line/2, fh/2, yellow) {
			wrong++
		}
	}
	t.say("time  a frame of a new size: %s; %d of %d wrong", times(l), wrong, len(l))
	return nil
}

// memory returns what the system counts as a process's memory.
func memory(pid int) float64 {
	var buf [64]uint64
	if mach("proc_pid_rusage", uintptr(pid), 0, uintptr(unsafe.Pointer(&buf))) != nil {
		return 0
	}
	return float64(buf[9]) / 1e6 // ri_phys_footprint
}

// crashes ends the helper in several ways and sees whether the window lives.
func (t *trial) crashes() error {
	for _, k := range []struct {
		what string
		op   op
	}{{"killed at rest", -1}, {"killed while it draws", -2}, {"ends right after sending a frame off", opEndDraw}, {"hangs", opHang}} {
		if len(t.pictures) == 0 { // a failure before this
			if err := t.frame(opSend, blue); err != nil {
				return err
			}
		}
		begin := time.Now()
		last := order{Op: int32(opSend), N: t.pictures[len(t.pictures)-1].n, Line: line, Color: blue, Edge: yellow}
		var err error
		switch k.op {
		case -1:
			_ = t.help.cmd.Process.Kill()
			_, err = t.help.do(order{Op: int32(opPing)}, 2*time.Second)
		case -2:
			for range 30 {
				if err = t.help.send(last); err != nil {
					break
				}
			}
			time.Sleep(3 * time.Millisecond)
			begin = time.Now()
			_ = t.help.cmd.Process.Kill()
			for err = nil; err == nil; {
				_, err = t.help.do(order{Op: int32(opPing)}, 2*time.Second)
			}
		default:
			last.Op = int32(k.op)
			_, err = t.help.do(last, 300*time.Millisecond)
		}
		known := time.Since(begin)
		if err == nil {
			t.say("WRONG %s: the helper lives", k.what)
		} else if k.op == opHang && !errors.Is(err, errLate) || k.op != opHang && !errors.Is(err, errEnded) {
			t.say("note  %s: %v", k.what, err)
		}
		t.help.stop()
		t.pump(100 * time.Millisecond)
		t.check(fmt.Sprintf("%s: known after %.1f ms, and the last picture stays", k.what, known.Seconds()*1e3), blue, false)
		t.cpu(gfx.RGB(0xd0, 0x10, 0x10))
		t.pump(100 * time.Millisecond)
		t.check(k.what+": the CPU draws", red, false)
		if err := t.connect(true); err != nil {
			return fmt.Errorf("after %s: %w", k.what, err)
		}
		t.pump(100 * time.Millisecond)
		t.check(k.what+": a new helper draws", blue, true)
	}
	return nil
}

func run(way string) error {
	t := &trial{way: way}
	time.AfterFunc(90*time.Second, func() {
		t.say("FAILED it takes too long")
		buf := make([]byte, 64<<10)
		os.Stdout.Write(buf[:runtime.Stack(buf, true)])
		if h := t.help; h != nil && h.cmd != nil {
			_ = h.cmd.Process.Kill()
		}
		os.Exit(1)
	})
	t.app = window.NewApp()
	defer t.app.Close()
	var err error
	t.w, err = t.app.NewWindow(window.Options{Title: "radgo trial, " + way, Width: 560, Height: 400, Renderer: window.CPURenderer()})
	if err != nil {
		return err
	}
	t.pump(300 * time.Millisecond)
	t.cpu(gfx.RGB(0xd0, 0x10, 0x10))
	t.pump(200 * time.Millisecond)
	t.check("the CPU draws first", red, false)
	before := memory(os.Getpid())
	if err := t.connect(false); err != nil {
		t.say("FAILED %v", err)
		return nil
	}
	defer func() { t.help.stop() }()
	t.pump(200 * time.Millisecond)
	t.check("the card draws", blue, true)
	if err := t.speed(); err != nil {
		t.say("FAILED %v", err)
	}
	t.say("mem   app %.1f MB (%.1f before the card was open)", memory(os.Getpid()), before)
	if t.help.cmd != nil {
		t.say("mem   helper %.1f MB", memory(t.help.cmd.Process.Pid))
		if err := t.crashes(); err != nil {
			t.say("FAILED %v", err)
			return nil
		}
	}
	// See-through: the window's own matter, as long as the alpha arrives.
	t.w.SetTranslucent(true)
	t.cpu(gfx.RGB(0xd0, 0x10, 0x10))
	if err := t.frame(opDraw, half); err != nil {
		t.say("FAILED see-through: %v", err)
	}
	t.pump(time.Second)
	t.check("half see-through", half, false)
	return t.app.Err()
}
