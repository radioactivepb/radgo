//go:build windows

// Command edgetest drags the corner of a window with the mouse and watches
// the screen meanwhile: does what the app draws keep up with the window's
// edge?
//
//	edgetest
//	edgetest -cpu
//
// The window is blue with a yellow line along its right edge, in front of a
// green one. On a line across the screen there should be blue, the yellow
// line, the thin frame and green, at all times. The program counts how often
// there is something between the yellow line and the frame, or the line is
// too thick, and by how much. It takes the mouse for the time of the drag;
// pressing any key ends it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/window"
)

const line = 6 // width of the yellow line, in logical units

func main() {
	cpu := flag.Bool("cpu", false, "use the CPU renderer")
	length := flag.Duration("time", 5*time.Second, "how long to drag")
	load := flag.Duration("load", 0, "extra time that the app takes for each frame")
	out := flag.String("out", "", "directory for pictures of the worst moments")
	trial := flag.String("trial", "", "the trial of #509: ways to run, such as inside,A,B")
	soft := flag.Bool("software", false, "for -trial: allow the software driver")
	way := flag.String("serve", "", "for -trial: be the helper")
	flag.Parse()
	if *way != "" {
		if err := serve(*way); err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			os.Exit(1)
		}
		return
	}
	if *trial != "" {
		if err := runTrial(*trial, *out, *length, *soft); err != nil {
			fmt.Fprintln(os.Stderr, "edgetest:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*cpu, *length, *load, *out); err != nil {
		fmt.Fprintln(os.Stderr, "edgetest:", err)
		os.Exit(1)
	}
}

func run(cpu bool, length, load time.Duration, out string) error {
	app := window.NewApp()
	defer app.Close()
	behind, err := app.NewWindow(window.Options{Title: "edgetest, behind", Width: 1300, Height: 900})
	if err != nil {
		return err
	}
	behind.SetMaximized(true)
	o := window.Options{Title: "edgetest", Width: 640, Height: 420, Owner: behind, Renderer: window.CPURenderer()}
	if !cpu {
		o.Renderer = gpu.New(nil)
	}
	w, err := app.NewWindow(o)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	var r report
	started, frames := false, 0
	begin := time.Now()
	for app.Running() {
		for e := range app.PollTimeout(20 * time.Millisecond) {
			switch e.(type) {
			case window.CloseEvent:
				return nil
			}
		}
		select {
		case err := <-done:
			if err != nil {
				return errors.Join(err, r.save(out))
			}
			r.print(frames, length)
			return r.save(out)
		default:
		}
		if behind.NeedsFrame() && !behind.FramePending() {
			behind.Framebuffer().Clear(gfx.RGB(0, 200, 0))
			behind.Present()
		}
		if w.FramePending() {
			continue
		}
		time.Sleep(load)
		times := [4]time.Time{time.Now()}
		var c gfx.Canvas = w.BeginFrame()
		if c == nil {
			c = w.Framebuffer()
		}
		times[1] = time.Now()
		draw(c, w)
		times[2] = time.Now()
		w.Present()
		times[3] = time.Now()
		if r.dragging.Load() {
			frames++
			fw, fh := w.FramebufferSize()
			if size := image.Pt(fw, fh); size != r.size {
				r.size = size
				r.sizes++
			}
			for i := range r.took {
				r.took[i] = append(r.took[i], times[i+1].Sub(times[i]))
			}
		}
		if i := w.RendererInfo(); !started && time.Since(begin) > 1500*time.Millisecond && (cpu || i.GPU) {
			started = true
			fmt.Printf("graphics card: %v %q, scale %g\n", i.GPU, i.Card, w.Scale())
			r.scale = w.Scale()
			h := win32.HWND(w.Native())
			go func() { done <- r.drag(win32.HWND(behind.Native()), h, length) }()
		} else if !started && time.Since(begin) > 20*time.Second {
			return fmt.Errorf("the card doesn't draw: %v", i.Err)
		}
	}
	return app.Err()
}

// draw goes by the screen's pixels: at a scale of 1.5 an edge in logical units
// can end in the middle of one, and look would take that for a fault.
func draw(c gfx.Canvas, w *window.Window) {
	fw, fh := w.FramebufferSize()
	n := math.Round(line * w.Scale())
	c.Clear(gfx.RGB(20, 40, 220))
	c.FillRect(gfx.Rect{X: float64(fw) - n, W: n, H: float64(fh)}, gfx.RGB(255, 230, 0))
	c.FillRect(gfx.Rect{Y: float64(fh) - n, W: float64(fw), H: n}, gfx.RGB(255, 230, 0))
}

// look is one look at the screen.
type look struct {
	line, frame int // pixels of yellow, and between that and the green
	pic         *gfx.Surface
}

type report struct {
	scale    float64
	dragging atomic.Bool
	still    look
	looks    []look
	size     image.Point        // of the last frame
	sizes    int                // how often that changed, so how often the mouse was heard
	took     [3][]time.Duration // by the frames to begin, to draw and to present
	worst    []look
}

var (
	user32    = win32.NewDLL("user32.dll")
	sendInput = user32.Proc("SendInput")
	keyState  = user32.Proc("GetAsyncKeyState")
)

type mouseInput struct {
	Type  uint32
	_     [unsafe.Sizeof(uintptr(0)) - 4]byte
	X, Y  int32
	Data  uint32
	Flags uint32
	Time  uint32
	Extra uintptr
}

func mouse(x, y int32, flags uint32) error {
	const absolute, move = 0x8000, 1
	// The whole screen has 65536 units.
	sw, sh := win32.GetSystemMetrics(0), win32.GetSystemMetrics(1)
	in := mouseInput{X: int32((int64(x)*65536 + 32768) / int64(sw)), Y: int32((int64(y)*65536 + 32768) / int64(sh)), Flags: flags | absolute | move}
	n, _, err := sendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	if n != 1 {
		return fmt.Errorf("SendInput: %w", err)
	}
	return nil
}

func keyPressed() bool {
	for k := uintptr(8); k < 255; k++ {
		if s, _, _ := keyState.Call(k); s&0x8000 != 0 {
			return true
		}
	}
	return false
}

func (r *report) drag(behind, h win32.HWND, length time.Duration) error {
	runtime.LockOSThread() // GDI's objects belong to a thread
	defer runtime.UnlockOSThread()
	// Windows doesn't let a program that was started in the background take
	// the foreground, but its windows may stay in front of all others.
	for _, h := range []win32.HWND{behind, h} {
		if err := win32.SetWindowPos(h, win32.HWND_TOPMOST, 0, 0, 0, 0, win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE); err != nil {
			return err
		}
	}
	win32.SetForegroundWindow(h)
	time.Sleep(500 * time.Millisecond)
	at := win32.ClientToScreen(h, win32.Point{})
	rc, err := win32.GetClientRect(h)
	if err != nil {
		return err
	}
	const grow = 260
	x, y := at.X+rc.Width(), at.Y+rc.Height() // just outside of the content
	row := at.Y + rc.Height()/4
	wide := min(int(rc.Width())+2*grow, int(win32.GetSystemMetrics(0)-at.X))
	c, err := newCamera(wide)
	if err != nil {
		return err
	}
	defer c.close()
	see := func() (look, error) { return c.look(at.X, row) }
	if r.still, err = see(); err != nil {
		return err
	}
	if r.still.line == 0 {
		r.worst = []look{r.still}
		return fmt.Errorf("the window isn't to be seen on the screen, or something is in front of it: %+v, first pixels %v", r.still, r.still.pic.Pix[:24])
	}
	old, _ := win32.GetCursorPos()
	const down, up = 2, 4
	if err := mouse(x+2, y+2, 0); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	if err := mouse(x+2, y+2, down); err != nil {
		return err
	}
	r.dragging.Store(true)
	end := make(chan struct{})
	moved := make(chan error, 1)
	go func() {
		defer close(end)
		for begin := time.Now(); time.Since(begin) < length && !keyPressed(); time.Sleep(4 * time.Millisecond) {
			a := time.Since(begin).Seconds() * 2.5
			d := int32(grow * math.Sin(a) * 0.9)
			if err := mouse(x+2+d, y+2+d/2, 0); err != nil {
				moved <- err
				break
			}
		}
		mouse(x+2, y+2, up)
		mouse(old.X, old.Y, 0)
	}()
	for {
		select {
		case <-end:
			r.dragging.Store(false)
			select {
			case err := <-moved:
				return err
			default:
				return nil
			}
		default:
		}
		l, err := see()
		if err != nil {
			return err
		}
		r.looks = append(r.looks, l)
		if l.line != r.still.line || l.frame != r.still.frame {
			r.worst = append(r.worst, l)
			slices.SortFunc(r.worst, func(a, b look) int { return r.off(b) - r.off(a) })
			r.worst = r.worst[:min(len(r.worst), 5)]
		}
	}
}

// off is by how many pixels a look differs from how the window looks at
// rest.
func (r *report) off(l look) int {
	return max(l.line-r.still.line, 0) + max(l.frame-r.still.frame, 0) + max(r.still.line-l.line, 0)
}

func (r *report) print(frames int, length time.Duration) {
	var off []int
	n, much := 0, 0
	for _, l := range r.looks {
		k := r.off(l)
		off = append(off, k)
		if k > 1 { // the frame's shade varies
			n++
		}
		if k > 16 {
			much++
		}
	}
	for i, what := range []string{"to begin a frame", "to draw it", "to present it"} {
		if l := r.took[i]; len(l) > 0 {
			slices.Sort(l)
			fmt.Printf("%s: median %.2f ms, 95 %% %.2f ms, longest %.2f ms\n", what,
				l[len(l)/2].Seconds()*1e3, l[len(l)*95/100].Seconds()*1e3, l[len(l)-1].Seconds()*1e3)
		}
	}
	slices.Sort(off)
	if len(off) == 0 {
		fmt.Println("no looks")
		return
	}
	fmt.Printf("at rest: the line has %d pixels, the frame %d\n", r.still.line, r.still.frame)
	fmt.Printf("%.1f sizes a second\n", float64(r.sizes)/length.Seconds())
	fmt.Printf("%.1f frames a second; %d looks at the screen, %d (%.1f %%) with the edge off, %d by more than 16 pixels; median %d, 90 %% %d, worst %d\n",
		float64(frames)/length.Seconds(), len(off), n, 100*float64(n)/float64(len(off)), much, off[len(off)/2], off[len(off)*9/10], off[len(off)-1])
}

func (r *report) save(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i, l := range r.worst {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("worst-%d-off-by-%d.png", i, r.off(l))))
		if err != nil {
			return err
		}
		if err := png.Encode(f, l.pic); err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	return nil
}

// camera copies a strip of the screen.
type camera struct {
	screen, dc win32.HDC
	dib, old   win32.HGDIOBJ
	bits       []byte
	w          int
}

const high = 40 // of the strip

func newCamera(w int) (*camera, error) {
	c := &camera{w: w, screen: win32.GetDC(0)}
	var err error
	if c.dc, err = win32.CreateCompatibleDC(c.screen); err != nil {
		return nil, err
	}
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(w), Height: -high, Planes: 1, BitCount: 32,
	}}
	dib, bits, err := win32.CreateDIBSection(c.dc, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		return nil, err
	}
	c.bits, c.dib = bits, win32.HGDIOBJ(dib)
	c.old = win32.SelectObject(c.dc, c.dib)
	return c, nil
}

func (c *camera) close() {
	win32.SelectObject(c.dc, c.old)
	win32.DeleteObject(c.dib)
	win32.DeleteDC(c.dc)
	win32.ReleaseDC(0, c.screen)
}

func (c *camera) look(x, y int32) (look, error) {
	if err := win32.BitBlt(c.dc, 0, 0, int32(c.w), high, c.screen, x, y, win32.SRCCOPY); err != nil {
		return look{}, fmt.Errorf("copying the screen: %w", err)
	}
	win32.GdiFlush()
	s := gfx.NewSurfaceFrom(slices.Clone(c.bits[:4*c.w*high]), c.w, high, 4*c.w)
	for i := 3; i < len(s.Pix); i += 4 {
		s.Pix[i] = 255
	}
	l := look{pic: s}
	row := s.Pix[high/2*s.Stride:][:4*c.w]
	at := func(i int) (b, g, r int) { return int(row[4*i]), int(row[4*i+1]), int(row[4*i+2]) }
	i := 0
	for ; i < c.w; i++ { // to the end of the blue
		if b, g, r := at(i); b < 150 || g > 100 || r > 100 {
			break
		}
	}
	for ; i < c.w; i++ {
		if b, g, r := at(i); b > 80 || g < 180 || r < 200 {
			break
		}
		l.line++
	}
	for ; i < c.w; i++ { // to the green, which the window's shadow makes darker
		if b, g, r := at(i); g > 40 && b*4 < g && r*4 < g {
			break
		}
		l.frame++
	}
	return l, nil
}
