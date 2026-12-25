//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// The trial of #509: a second process draws a window with the graphics card.
// How do its frames get into the window?
//
//	inside  no second process, as in 0.6, to compare with
//	A       the helper has a swap chain on the app's window
//	B       the helper has one on a composition surface, which the app shows in
//	        its window with DirectComposition
//
// It isn't meant to be kept.

type op int32

const (
	opOpen      op = iota // the card
	opChain               // on the window, or the surface, in Handle
	opDraw                // a frame of the size W x H, and wait until the card has drawn it
	opSend                // the same without the wait
	opPing                // nothing
	opMemory              // private bytes in N
	opEndDraw             // end the process between drawing a frame and showing it
	opEndResize           // end the process when the buffers have got a new size
	opHang                // for ever
	opClose               // the chain
)

// order is what the app sends to the helper, answer what comes back.
type order struct {
	Op, W, H, Line int32
	Color, Edge    uint32 // premultiplied, blue in the lowest byte
	Handle         uint64
	See, Soft      int32 // see-through; allow the software driver
}

type answer struct {
	N   int64
	Len int32
	Err [500]byte
}

func (a *answer) fail(err error) {
	if err != nil {
		a.Len = int32(copy(a.Err[:], err.Error()))
	}
}

func (a *answer) err() error {
	if a.Len == 0 {
		return nil
	}
	return errors.New(string(a.Err[:a.Len]))
}

// painter carries out orders, in the helper or inside the app.
type painter struct {
	d     *d3d11.Device
	c     *d3d11.Chain
	way   string
	notes []string
}

func (p *painter) do(o order) (a answer) {
	var err error
	size := image.Pt(int(o.W), int(o.H))
	switch op(o.Op) {
	case opOpen:
		p.d, err = d3d11.Open(d3d11.Options{Software: o.Soft != 0})
		if err == nil {
			a.Len = 0
			a.N = int64(copy(a.Err[:], p.d.Info().Name))
			return a
		}
	case opChain:
		if p.way == "B" {
			p.c, err = p.d.NewSurfaceChain(win32.Handle(o.Handle), size, o.See != 0)
		} else {
			d3d11.Trial = func(err error) { p.notes = append(p.notes, err.Error()) }
			p.c, err = p.d.NewChain(win32.HWND(o.Handle), size)
		}
		if err == nil && len(p.notes) > 0 {
			a.N = int64(copy(a.Err[:], strings.Join(p.notes, "; ")))
			p.notes = nil
			return a
		}
	case opDraw, opSend, opEndDraw, opEndResize:
		err = p.draw(o, size)
	case opMemory:
		a.N = memory(^uintptr(0)) // this process
	case opHang:
		for {
			time.Sleep(time.Hour)
		}
	case opClose:
		if p.c != nil {
			p.c.Close()
			p.c = nil
		}
	}
	a.fail(err)
	return a
}

func end() {
	h, _ := syscall.GetCurrentProcess()
	syscall.TerminateProcess(h, 3)
}

// draw makes a frame as draw in main.go does, in the order's colours.
func (p *painter) draw(o order, size image.Point) error {
	if err := p.c.Resize(size); err != nil {
		return err
	}
	if op(o.Op) == opEndResize {
		end()
	}
	f, err := p.d.NewFrame()
	if err != nil {
		return err
	}
	var free []device.Texture
	defer func() {
		for _, t := range free {
			t.Free()
		}
	}()
	fill := func(w, h int, c uint32) (device.Texture, error) {
		t, err := p.d.NewTexture(device.BGRA8, w, h, true)
		if err == nil {
			free = append(free, t)
			f.Pass(t, device.Clear, [4]float32{float32(c>>16&255) / 255, float32(c>>8&255) / 255, float32(c&255) / 255, float32(c>>24) / 255})
		}
		return t, err
	}
	all, n := image.Rectangle{Max: size}, min(int(o.Line), size.X, size.Y)
	t1, err := fill(size.X, size.Y, o.Color)
	if err != nil {
		return err
	}
	t2, err := fill(n, size.Y, o.Edge)
	if err != nil {
		return err
	}
	t3, err := fill(size.X, n, o.Edge)
	if err != nil {
		return err
	}
	p.c.Copy(f, []image.Rectangle{all},
		device.Part{Texture: t1, From: all},
		device.Part{Texture: t2, From: image.Rect(0, 0, n, size.Y), At: image.Pt(size.X-n, 0)},
		device.Part{Texture: t3, From: image.Rect(0, 0, size.X, n), At: image.Pt(0, size.Y-n)})
	if _, err := p.d.Submit(f); err != nil {
		return err
	}
	if op(o.Op) == opEndDraw {
		end()
	}
	if err := p.c.Show(); err != nil {
		return err
	}
	if op(o.Op) == opDraw {
		return p.c.Finish(time.Second)
	}
	return nil
}

// serve is the helper.
func serve(way string) error {
	runtime.LockOSThread()
	noThrottle()
	p := &painter{way: way}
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

var (
	kernel32       = win32.NewDLL("kernel32.dll")
	memoryInfo     = kernel32.Proc("K32GetProcessMemoryInfo")
	setProcessInfo = kernel32.Proc("SetProcessInformation")
	counter        = kernel32.Proc("QueryPerformanceCounter")
	frequency      = kernel32.Proc("QueryPerformanceFrequency")
	dcompLib       = win32.NewDLL("dcomp.dll")
	createDComp    = dcompLib.Proc("DCompositionCreateDevice2")
	createSurface  = dcompLib.Proc("DCompositionCreateSurfaceHandle")
)

// stamp is a time; Go's clock moves in steps of half a millisecond.
type stamp int64

func now() (t stamp) {
	counter.Call(uintptr(unsafe.Pointer(&t)))
	return t
}

func since(t stamp) time.Duration {
	var f int64
	frequency.Call(uintptr(unsafe.Pointer(&f)))
	return time.Duration(float64(now()-t) / float64(f) * 1e9)
}

// noThrottle keeps Windows 11 from slowing a process without windows down.
func noThrottle() {
	const powerThrottling, speed = 4, 1
	state := struct{ Version, Control, State uint32 }{1, speed, 0}
	setProcessInfo.Call(^uintptr(0), powerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
}

// memory returns the private bytes of a process.
func memory(process uintptr) int64 {
	var m struct {
		Size, Faults                                                 uint32
		PeakSet, Set, PeakPaged, Paged, PeakNon, Non, Page, PeakPage uintptr
		Private                                                      uintptr
	}
	m.Size = uint32(unsafe.Sizeof(m))
	memoryInfo.Call(process, uintptr(unsafe.Pointer(&m)), unsafe.Sizeof(m))
	return int64(m.Private)
}

// helper is a running one, or a painter inside the app.
type helper struct {
	inside *painter
	cmd    *exec.Cmd
	in     io.WriteCloser
	got    chan answer // closed when the process has ended
}

func start(way string) (*helper, error) {
	if way == "inside" {
		return &helper{inside: &painter{way: way}}, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	h := &helper{cmd: exec.Command(exe, "-serve", way), got: make(chan answer, 64)}
	h.cmd.Stderr = os.Stderr
	h.cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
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
	return h, nil
}

var (
	errEnded = errors.New("the helper has ended")
	errLate  = errors.New("no answer in time")
)

func (h *helper) send(o order) error { return binary.Write(h.in, binary.LittleEndian, &o) }

func (h *helper) do(o order, timeout time.Duration) (answer, error) {
	if h.inside != nil {
		a := h.inside.do(o)
		return a, a.err()
	}
	if err := h.send(o); err != nil {
		return answer{}, errEnded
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
		h.inside.do(order{Op: int32(opClose)})
		if h.inside.d != nil {
			h.inside.d.Close()
		}
		return
	}
	h.cmd.Process.Kill()
	h.cmd.Wait()
}

// give makes a handle of this process one of the helper's.
func (h *helper) give(handle win32.Handle) (uint64, error) {
	const duplicate, same = 0x40, 2
	p, err := syscall.OpenProcess(duplicate, false, uint32(h.cmd.Process.Pid))
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(p)
	me, _ := syscall.GetCurrentProcess()
	var there syscall.Handle
	err = syscall.DuplicateHandle(me, syscall.Handle(handle), p, &there, 0, false, same)
	return uint64(there), err
}

// com is a COM object.
type com uintptr

//go:uintptrescapes
func (o com) try(what string, slot int, args ...uintptr) error {
	table := *win32.FromLParam[uintptr](uintptr(o))
	r, _, _ := syscall.SyscallN(*win32.FromLParam[uintptr](table + uintptr(slot)*unsafe.Sizeof(table)), append([]uintptr{uintptr(o)}, args...)...)
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return fmt.Errorf("%s: %v", what, hr)
	}
	return nil
}

func (o com) release() {
	if o != 0 {
		_ = o.try("Release", 2)
	}
}

// composition is the app's side of way B.
type composition struct {
	device, target, visual, content com
	surface                         win32.Handle
}

func newComposition(h win32.HWND) (*composition, error) {
	id := syscall.GUID{Data1: 0xc37ea93a, Data2: 0xe7aa, Data3: 0x450d, Data4: [8]byte{0xb1, 0x6f, 0x97, 0x46, 0xcb, 0x04, 0x07, 0xf3}}
	c := &composition{}
	// No rendering device: the app itself never opens the card.
	r, _, _ := createDComp.Call(0, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&c.device)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return nil, fmt.Errorf("DCompositionCreateDevice2: %v", hr)
	}
	err := c.device.try("CreateTargetForHwnd", 6, uintptr(h), 1, uintptr(unsafe.Pointer(&c.target)))
	if err == nil {
		err = c.device.try("CreateVisual", 7, uintptr(unsafe.Pointer(&c.visual)))
	}
	if err == nil {
		err = c.target.try("SetRoot", 3, uintptr(c.visual))
	}
	return c, err
}

// newSurface makes the surface that the next helper draws on. It isn't shown
// before the helper has drawn.
func (c *composition) newSurface() error {
	const all = 3
	r, _, _ := createSurface.Call(all, 0, uintptr(unsafe.Pointer(&c.surface)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return fmt.Errorf("DCompositionCreateSurfaceHandle: %v", hr)
	}
	return nil
}

func (c *composition) show() error {
	c.content.release()
	c.content = 0
	err := c.device.try("CreateSurfaceFromHandle", 10, uintptr(c.surface), uintptr(unsafe.Pointer(&c.content)))
	if err == nil {
		err = c.visual.try("SetContent", 15, uintptr(c.content))
	}
	if err == nil {
		err = c.device.try("Commit", 3)
	}
	return err
}

func (c *composition) hide() error {
	err := c.visual.try("SetContent", 15, 0)
	if err == nil {
		err = c.device.try("Commit", 3)
	}
	c.content.release()
	c.content = 0
	win32.CloseHandle(c.surface)
	return err
}

func (c *composition) close() {
	c.content.release()
	c.visual.release()
	c.target.release()
	c.device.release()
}

const (
	blue   = 0xff1428dc // as in draw of main.go
	yellow = 0xffffe600
	red    = 0xffd01010
	half   = 0x800a146e // blue, half see-through
	green  = 0xff00c800
)

type trial struct {
	way      string
	see      bool
	behind   win32.HWND
	h        win32.HWND
	help     *helper
	comp     *composition
	r        report
	line     int32
	resize   bool // draw at every new size
	resizes  int
	late     int
	broken   error
	out      string
	software int32
	under    uint32 // what GDI fills the window with
}

func (t *trial) say(format string, args ...any) {
	kind := "opaque"
	if t.see {
		kind = "see-through"
	}
	fmt.Printf("%-6s %-11s  %s\n", t.way, kind, fmt.Sprintf(format, args...))
}

func (t *trial) size() (int, int) {
	rc, _ := win32.GetClientRect(t.h)
	return int(rc.Width()), int(rc.Height())
}

// gdi fills the window with a premultiplied colour, as the CPU renderer shows
// a frame.
func (t *trial) gdi(dc win32.HDC, c uint32) {
	w, h := t.size()
	if w <= 0 || h <= 0 {
		return
	}
	own := dc == 0
	if own {
		dc = win32.GetDC(t.h)
		defer win32.ReleaseDC(t.h, dc)
	}
	mem, err := win32.CreateCompatibleDC(dc)
	if err != nil {
		return
	}
	defer win32.DeleteDC(mem)
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32,
	}}
	dib, bits, err := win32.CreateDIBSection(mem, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		return
	}
	defer win32.DeleteObject(win32.HGDIOBJ(dib))
	for i := 0; i+4 <= len(bits); i += 4 {
		binary.LittleEndian.PutUint32(bits[i:], c)
	}
	old := win32.SelectObject(mem, win32.HGDIOBJ(dib))
	_ = win32.BitBlt(dc, 0, 0, int32(w), int32(h), mem, 0, 0, win32.SRCCOPY)
	win32.GdiFlush()
	win32.SelectObject(mem, old)
}

func (t *trial) frame(o op, c uint32) order {
	w, h := t.size()
	edge := uint32(yellow)
	if t.see {
		edge = c
	}
	return order{Op: int32(o), W: int32(max(w, 1)), H: int32(max(h, 1)), Line: t.line, Color: c, Edge: edge}
}

func (t *trial) proc(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
	switch {
	case msg == win32.WM_ERASEBKGND:
		return 1
	case msg == win32.WM_PAINT && h == t.behind:
		var ps win32.PaintStruct
		dc := win32.BeginPaint(h, &ps)
		if b, err := win32.CreateSolidBrush(0x00c800); err == nil {
			fill(dc, &ps.Paint, b)
			win32.DeleteObject(win32.HGDIOBJ(b))
		}
		win32.EndPaint(h, &ps)
		return 0
	case msg == win32.WM_PAINT && h == t.h:
		var ps win32.PaintStruct
		dc := win32.BeginPaint(h, &ps)
		// In way B it lies under the card's picture. In the others, that is
		// in the window itself, and it stays.
		if t.way == "B" && t.under != 0 {
			t.gdi(dc, t.under)
		}
		win32.EndPaint(h, &ps)
		return 0
	case msg == win32.WM_SIZE && h == t.h && t.resize && t.broken == nil:
		start := now()
		if t.way == "B" && t.under != 0 {
			t.gdi(0, t.under)
		}
		if _, err := t.help.do(t.frame(opDraw, blue), 500*time.Millisecond); err != nil {
			t.late++
			t.broken = err
		}
		if t.r.dragging.Load() {
			t.resizes++
			t.r.sizes++
			t.r.took[2] = append(t.r.took[2], since(start))
		}
	}
	return win32.DefWindowProc(h, msg, wp, lp)
}

var procFillRect = user32.Proc("FillRect")

func fill(dc win32.HDC, r *win32.Rect, b win32.HBRUSH) {
	procFillRect.Call(uintptr(dc), uintptr(unsafe.Pointer(r)), uintptr(b))
}

// pump handles messages for a while.
func pump(d time.Duration) {
	for end := time.Now().Add(d); ; {
		var m win32.Msg
		for win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
			win32.TranslateMessage(&m)
			win32.DispatchMessage(&m)
		}
		if !time.Now().Before(end) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// photo returns what the screen shows of the window's content.
func (t *trial) photo() *gfx.Surface {
	w, h := t.size()
	at := win32.ClientToScreen(t.h, win32.Point{})
	screen := win32.GetDC(0)
	defer win32.ReleaseDC(0, screen)
	s := gfx.NewSurface(max(w, 1), max(h, 1))
	dc, err := win32.CreateCompatibleDC(screen)
	if err != nil {
		return s
	}
	defer win32.DeleteDC(dc)
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(s.W), Height: -int32(s.H), Planes: 1, BitCount: 32,
	}}
	dib, bits, err := win32.CreateDIBSection(dc, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		return s
	}
	defer win32.DeleteObject(win32.HGDIOBJ(dib))
	old := win32.SelectObject(dc, win32.HGDIOBJ(dib))
	defer win32.SelectObject(dc, old)
	_ = win32.BitBlt(dc, 0, 0, int32(s.W), int32(s.H), screen, at.X, at.Y, win32.SRCCOPY)
	win32.GdiFlush()
	copy(s.Pix, bits)
	for i := 3; i < len(s.Pix); i += 4 {
		s.Pix[i] = 255
	}
	return s
}

// shows reports whether the screen has the colour in the middle of the
// window, and what it has there.
func (t *trial) shows(want uint32) (bool, string) {
	s := t.photo()
	p := s.Pix[s.H/2*s.Stride+s.W/2*4:]
	got := [3]int{int(p[2]), int(p[1]), int(p[0])}
	ok := true
	for i, g := range got {
		if d := g - int(want>>(16-8*i)&255); d > 6 || d < -6 {
			ok = false
		}
	}
	return ok, fmt.Sprintf("rgb%v", got)
}

func (t *trial) check(what string, want uint32) bool {
	ok, got := t.shows(want)
	if ok {
		t.say("ok    %s", what)
	} else {
		t.say("WRONG %s: the screen shows %s, want rgb[%d %d %d]", what, got, want>>16&255, want>>8&255, want&255)
	}
	return ok
}

func (t *trial) save(name string, s *gfx.Surface) {
	if t.out == "" {
		return
	}
	f, err := os.Create(filepath.Join(t.out, name))
	if err == nil {
		err = png.Encode(f, s)
		f.Close()
	}
	if err != nil {
		t.say("picture: %v", err)
	}
}

// load returns a picture that save has written, or nil.
func load(name string) *gfx.Surface {
	f, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	p, err := png.Decode(f)
	if err != nil {
		return nil
	}
	b := p.Bounds()
	s := gfx.NewSurface(b.Dx(), b.Dy())
	for y := range s.H {
		for x := range s.W {
			r, g, b, _ := p.At(x, y).RGBA()
			copy(s.Pix[y*s.Stride+4*x:], []uint8{uint8(b >> 8), uint8(g >> 8), uint8(r >> 8), 255})
		}
	}
	return s
}

// connect starts a helper, or what stands for it, and has it draw the first
// frame.
func (t *trial) connect(c uint32, quiet bool) error {
	begin := now()
	var err error
	if t.help, err = start(t.way); err != nil {
		return err
	}
	a, err := t.help.do(order{Op: int32(opOpen), Soft: t.software}, 30*time.Second)
	if err != nil {
		return fmt.Errorf("opening the card: %w", err)
	}
	opened := since(begin)
	name := string(a.Err[:a.N])
	o := t.frame(opChain, c)
	o.Handle = uint64(t.h)
	if t.see {
		o.See = 1
	}
	if t.way == "B" {
		if t.comp == nil {
			if t.comp, err = newComposition(t.h); err != nil {
				return err
			}
		}
		if err := t.comp.newSurface(); err != nil {
			return err
		}
		if o.Handle, err = t.help.give(t.comp.surface); err != nil {
			return fmt.Errorf("DuplicateHandle: %w", err)
		}
	}
	a, err = t.help.do(o, 5*time.Second)
	if err != nil {
		return fmt.Errorf("the swap chain: %w", err)
	}
	if a.N > 0 && !quiet {
		t.say("note  went on after %s", a.Err[:a.N])
	}
	if _, err = t.help.do(t.frame(opDraw, c), 5*time.Second); err != nil {
		return fmt.Errorf("the first frame: %w", err)
	}
	if t.way == "B" {
		t.under = c
		if t.see {
			t.under = 0
		}
		t.gdi(0, t.under) // it was the CPU's picture
		if err := t.comp.show(); err != nil {
			return err
		}
	}
	if !quiet {
		t.say("      %s; card open after %d ms, first frame after %d ms", name, opened.Milliseconds(), since(begin).Milliseconds())
	}
	return nil
}

// takeOver has the CPU draw the window after the helper has ended.
func (t *trial) takeOver(c uint32) error {
	t.gdi(0, c)
	if t.way == "B" {
		t.under = c
		return t.comp.hide()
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
	for _, k := range []struct {
		what string
		op   op
		n    int
	}{{"nothing, there and back", opPing, 2000}, {"a frame, sent off", opSend, 300}, {"a frame, drawn", opDraw, 300}} {
		var l []time.Duration
		for i := range k.n {
			o := t.frame(k.op, blue)
			begin := now()
			_, err := t.help.do(o, 5*time.Second)
			if err != nil {
				return fmt.Errorf("%s: %w", k.what, err)
			}
			l = append(l, since(begin))
			if k.op != opPing {
				pump(0)
				time.Sleep(4 * time.Millisecond) // as an app that animates
			} else if i%100 == 0 {
				pump(0)
			}
		}
		t.say("time  %s: %s", k.what, times(l))
	}
	return nil
}

func (t *trial) memory(before int64) {
	mine := memory(^uintptr(0))
	t.say("mem   app %.1f MB (%.1f before it drew)", float64(mine)/1e6, float64(before)/1e6)
	if t.help.inside == nil {
		if a, err := t.help.do(order{Op: int32(opMemory)}, time.Second); err == nil {
			t.say("mem   helper %.1f MB", float64(a.N)/1e6)
		}
	}
}

func (t *trial) drag(length time.Duration) error {
	t.resize, t.broken = true, nil
	t.r = report{scale: t.r.scale}
	done := make(chan error, 1)
	go func() { done <- t.r.drag(t.behind, t.h, length) }()
	for {
		pump(5 * time.Millisecond)
		select {
		case err := <-done:
			t.resize = false
			if err != nil {
				return err
			}
			t.r.print(t.resizes, length)
			if t.broken != nil {
				return fmt.Errorf("while resizing: %w", t.broken)
			}
			return t.r.save(filepath.Join(t.out, "edge-"+t.way))
		default:
		}
	}
}

// crashes ends the helper in several ways and sees whether the window lives.
func (t *trial) crashes() error {
	for _, k := range []struct {
		what string
		op   op
	}{
		{"killed at rest", -1}, {"killed while it draws", -2}, {"ends between drawing and showing", opEndDraw},
		{"ends while resizing", opEndResize}, {"hangs", opHang},
	} {
		begin := now()
		var err error
		switch k.op {
		case -1:
			t.help.cmd.Process.Kill()
			_, err = t.help.do(order{Op: int32(opPing)}, 2*time.Second)
		case -2:
			for range 30 {
				if err = t.help.send(t.frame(opSend, blue)); err != nil {
					break
				}
			}
			time.Sleep(3 * time.Millisecond)
			t.help.cmd.Process.Kill()
			begin = now()
			for err = nil; err == nil; {
				_, err = t.help.do(order{Op: int32(opPing)}, 2*time.Second)
			}
		default:
			o := t.frame(k.op, blue)
			if k.op == opEndResize {
				o.W += 20
			}
			_, err = t.help.do(o, 300*time.Millisecond)
		}
		known := since(begin)
		if err == nil {
			t.say("WRONG %s: the helper lives", k.what)
		}
		t.help.stop()
		if k.op == opHang && !errors.Is(err, errLate) || k.op != opHang && !errors.Is(err, errEnded) {
			t.say("note  %s: %v", k.what, err)
		}
		pump(100 * time.Millisecond)
		t.check(fmt.Sprintf("%s: known after %.1f ms, and the last picture stays", k.what, known.Seconds()*1e3), blue)
		if err := t.takeOver(red); err != nil {
			return err
		}
		pump(100 * time.Millisecond)
		t.check(k.what+": the CPU draws", red)
		if err := t.connect(blue, true); err != nil {
			return fmt.Errorf("after %s: %w", k.what, err)
		}
		pump(100 * time.Millisecond)
		t.check(k.what+": a new helper draws", blue)
	}
	return nil
}

// blocked has the helper draw while the app's thread takes no messages.
func (t *trial) blocked() {
	begin := now()
	n := 0
	for i := range 20 {
		o := t.frame(opDraw, blue)
		o.W -= int32(i % 2 * 16) // the buffers change their size too
		if _, err := t.help.do(o, 2*time.Second); err != nil {
			t.say("WRONG a frame while the app is busy: %v", err)
			return
		}
		n++
	}
	t.say("ok    %d frames of changing size while the app takes no messages, in %d ms", n, since(begin).Milliseconds())
	t.help.do(t.frame(opDraw, blue), time.Second)
	pump(50 * time.Millisecond)
}

func (t *trial) window(blur bool) error {
	style := uint32(win32.WS_OVERLAPPEDWINDOW)
	dpi := win32.GetDpiForSystem()
	k := float64(dpi) / 96
	t.r.scale, t.line = k, int32(math.Round(line*k))
	var err error
	t.h, err = win32.CreateWindowEx(0, "radgo-trial", "radgo trial "+t.way, style, int32(100*k), int32(100*k), int32(560*k), int32(400*k), t.behind, 0, win32.GetModuleHandle(), 0)
	if err != nil {
		return err
	}
	if t.see {
		if err := win32.DwmSetClientAlpha(t.h, true); err != nil {
			t.say("note  DwmSetClientAlpha: %v", err)
		}
	}
	if blur {
		err := win32.DwmSetWindowAttribute(t.h, win32.DWMWA_SYSTEMBACKDROP_TYPE, win32.DWMSBT_TRANSIENTWINDOW)
		if err == nil {
			err = win32.DwmExtendFrameIntoClientArea(t.h, win32.Margins{Left: -1, Right: -1, Top: -1, Bottom: -1})
		}
		if err != nil {
			t.say("note  no blur: %v", err)
		}
	}
	win32.ShowWindow(t.h, win32.SW_SHOWNA)
	for _, h := range []win32.HWND{t.behind, t.h} {
		_ = win32.SetWindowPos(h, win32.HWND_TOPMOST, 0, 0, 0, 0, win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE)
	}
	win32.SetForegroundWindow(t.h)
	t.gdi(0, red)
	pump(500 * time.Millisecond)
	return nil
}

func (t *trial) close() {
	if t.help != nil {
		t.help.stop()
		t.help = nil
	}
	if t.comp != nil {
		t.comp.close()
		t.comp = nil
	}
	if t.h != 0 {
		_ = win32.DestroyWindow(t.h)
		t.h = 0
	}
	t.under = 0
	pump(100 * time.Millisecond)
}

func (t *trial) opaque(length time.Duration) error {
	defer t.close()
	before := memory(^uintptr(0))
	if err := t.window(false); err != nil {
		return err
	}
	t.check("the CPU draws first", red)
	if err := t.connect(blue, false); err != nil {
		return err
	}
	pump(200 * time.Millisecond)
	t.check("the card draws", blue)
	if err := t.speed(); err != nil {
		return err
	}
	t.memory(before)
	if t.help.inside == nil {
		t.blocked()
		t.check("after that", blue)
	}
	if length > 0 {
		if err := t.drag(length); err != nil {
			t.say("WRONG drag: %v", err)
			if t.broken != nil {
				return err
			}
		}
	}
	if t.help.inside == nil {
		return t.crashes()
	}
	return nil
}

func (t *trial) through(blur bool) error {
	defer t.close()
	if err := t.window(blur); err != nil {
		return err
	}
	if err := t.connect(half, true); err != nil {
		return err
	}
	pump(400 * time.Millisecond)
	s := t.photo()
	if blur {
		t.save("blur-"+t.way+".png", s)
		if first := load(filepath.Join(t.out, "blur-inside.png")); first != nil && t.way != "inside" {
			t.say("blur  differs from the way inside by %d of 255 at most", differ(first, s))
		}
	} else {
		t.check("half see-through over green", 0xff0a786e)
		t.save("see-through-"+t.way+".png", s)
	}
	if t.help.inside == nil {
		t.help.stop()
		if err := t.takeOver(red); err != nil {
			return err
		}
		pump(100 * time.Millisecond)
		t.check("the CPU draws", red)
		if err := t.connect(half, true); err != nil {
			return err
		}
		pump(200 * time.Millisecond)
		if d := differ(s, t.photo()); d > 6 {
			t.say("WRONG a new helper draws: differs by %d", d)
		} else {
			t.say("ok    a new helper draws")
		}
	}
	return nil
}

// differ returns by how much the pictures differ at most, away from the edges.
func differ(a, b *gfx.Surface) int {
	if a.W != b.W || a.H != b.H {
		return 255
	}
	most := 0
	for y := 10; y < a.H-10; y++ {
		for x := 4 * 10; x < 4*(a.W-10); x++ {
			d := int(a.Pix[y*a.Stride+x]) - int(b.Pix[y*b.Stride+x])
			most = max(most, d, -d)
		}
	}
	return most
}

// runTrial runs everything. An error of one way doesn't stop the others.
func runTrial(ways, out string, length time.Duration, software bool) error {
	if list := strings.Split(ways, ","); len(list) > 1 {
		return each(list, out, length, software)
	}
	runtime.LockOSThread()
	_ = win32.SetProcessDpiAwarenessContext(win32.DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	if out != "" {
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
	}
	t := &trial{out: out}
	if software {
		t.software = 1
	}
	class := win32.WndClassEx{WndProc: win32.NewWndProc(t.proc), Instance: win32.GetModuleHandle(), ClassName: win32.UTF16Ptr("radgo-trial")}
	if _, err := win32.RegisterClassEx(&class); err != nil {
		return err
	}
	var err error
	t.behind, err = win32.CreateWindowEx(0, "radgo-trial", "radgo trial, behind", win32.WS_POPUP, 0, 0,
		win32.GetSystemMetrics(0), win32.GetSystemMetrics(1), 0, 0, win32.GetModuleHandle(), 0)
	if err != nil {
		return err
	}
	win32.ShowWindow(t.behind, win32.SW_SHOWNA)
	pump(300 * time.Millisecond)
	defer win32.DestroyWindow(t.behind)
	t.way = ways
	time.AfterFunc(length+90*time.Second, func() {
		t.say("FAILED it takes too long")
		buf := make([]byte, 64<<10)
		os.Stdout.Write(buf[:runtime.Stack(buf, true)])
		os.Exit(1)
	})
	if err := t.opaque(length); err != nil {
		t.say("FAILED %v", err)
	}
	t.see = true
	if err := t.through(false); err != nil {
		t.say("FAILED %v", err)
	}
	if err := t.through(true); err != nil {
		t.say("FAILED blur: %v", err)
	}
	return nil
}

// each runs the ways in a process of its own each, so that what one loads
// doesn't count as another's memory.
func each(ways []string, out string, length time.Duration, software bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for _, way := range ways {
		c := exec.Command(exe, "-trial", way, "-out", out, "-time", length.String(), fmt.Sprintf("-software=%v", software))
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			fmt.Printf("%-6s FAILED %v\n", way, err)
		}
	}
	return nil
}
