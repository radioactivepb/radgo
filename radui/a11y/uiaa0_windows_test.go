package a11y

// Gate A0 (UIA_DESIGN.md section 13.1): the COM core and the Windows
// binding of slices 2 and 3 against the real UI Automation core, before
// anything is built on them. A window from package window, a
// hard-coded provider (a root and one slider child, written directly on
// the COM core: no Tree, no Open, no adapter) returned from the
// internal/winhook hook, and a real UIA client (CUIAutomation) on its
// own multithreaded-apartment thread while this goroutine stays in Poll.
//
// TestUIAGateA0 is the automated part, TestUIAGateA0Inspect keeps the
// window open for Inspect, Accessibility Insights or Narrator. Both run
// only with RADUI_E2E=1; the second also needs RADUI_A0_INSPECT=1.
// Everything they find is logged with t.Logf: run with -test.v and
// paste the whole output back.
//
// Build on Linux and run on Windows (one binary per architecture):
//
//	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o a0-amd64.exe ./a11y
//	set RADUI_E2E=1
//	a0-amd64.exe -test.v -test.run "TestUIAGateA0$|TestUIAWindowsAlloc|TestUIATrampolines"
//	set RADUI_A0_INSPECT=1
//	a0-amd64.exe -test.v -test.run "TestUIAGateA0Inspect"
//
// Note for item 1 of table 12.3: package window calls OleInitialize on
// its UI thread for drag and drop (window/dnd_windows.go), so that
// thread is a COM single-threaded apartment here, not uninitialized.

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/winhook"
	"git.radon.win/radon/radgo/radui/window"
)

var (
	a0User32                     = win32.NewDLL("user32.dll")
	a0Ole32                      = win32.NewDLL("ole32.dll")
	procA0GetWindowThreadProcess = a0User32.Proc("GetWindowThreadProcessId")
	procA0CoInitializeEx         = a0Ole32.Proc("CoInitializeEx")
	procA0CoUninitialize         = a0Ole32.Proc("CoUninitialize")
	procA0CoCreateInstance       = a0Ole32.Proc("CoCreateInstance")
	procA0WindowFromPoint        = a0User32.Proc("WindowFromPoint")
	procA0GetAncestor            = a0User32.Proc("GetAncestor")

	clsidCUIAutomation                = guid{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidIUIAutomation                  = guid{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
	iidIUIAutomationRangeValuePattern = guid{0x59213f4f, 0x7346, 0x49e5, [8]byte{0xb1, 0x20, 0x80, 0x55, 0x59, 0x87, 0xa1, 0x48}}
)

// Vtable slots of the client interfaces (uiautomationclient.idl; facts
// only, read from the interface definition, IUnknown's three first).
const (
	slotAutomationElementFromHandle = 6
	slotAutomationElementFromPoint  = 7
	slotAutomationRawViewWalker     = 16
	slotWalkerFirstChild            = 4
	slotWalkerNextSibling           = 6
	slotElementGetCurrentPattern    = 16
	slotElementCurrentControlType   = 21
	slotElementCurrentName          = 23
	slotRangeValueSetValue          = 3
)

const (
	coinitMultithreaded = 0x0
	clsctxInprocServer  = 0x1
	a0ChildName         = "A0 slider"
	a0RootName          = "radui UIA gate A0"
	a0SetValue          = 0.375
)

// a0ChildRect is the child's rectangle in logical window coordinates.
var a0ChildRect = gfx.Rect{X: 40, Y: 80, W: 300, H: 48}

// a0Provider is the hard-coded provider and what it saw.
type a0Provider struct {
	t           testing.TB
	hwnd        uintptr
	uiThread    uint32
	root, child *comObject

	clientThread, adapterThread atomic.Uint32

	mu          sync.Mutex
	present     bool // the child is in the "tree"
	value       float64
	setValues   []float64
	points      [][2]float64
	calls       map[string]map[string]int // method -> thread kind -> calls
	destroyed   bool
	childFromPt int // ElementProviderFromPoint calls that returned the child
}

var a0Current atomic.Pointer[a0Provider]

func threadID() uint32 { return win32.GetCurrentThreadId() }

func (p *a0Provider) kind(tid uint32) string {
	switch tid {
	case p.uiThread:
		return "UI thread"
	case p.clientThread.Load():
		return "client thread"
	case p.adapterThread.Load():
		return "adapter thread"
	}
	return fmt.Sprintf("other thread %d", tid)
}

func (p *a0Provider) trace(i ifaceIndex, slot int) {
	name := comIfaces[i].name + "." + comIfaces[i].methods[slot].name
	k := p.kind(threadID())
	p.mu.Lock()
	if p.calls[name] == nil {
		p.calls[name] = map[string]int{}
	}
	p.calls[name][k]++
	p.mu.Unlock()
}

// threadReport is one line per method: on which threads its calls came.
func (p *a0Provider) threadReport() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var names []string
	for n := range p.calls {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		var ks []string
		for k, c := range p.calls[n] {
			ks = append(ks, fmt.Sprintf("%s %d", k, c))
		}
		sort.Strings(ks)
		fmt.Fprintf(&b, "  %-58s %s\n", n, strings.Join(ks, ", "))
	}
	return b.String()
}

// screenRect turns a logical rectangle of the window into screen pixels
// (UIA_DESIGN.md section 5.3).
func (p *a0Provider) screenRect(r gfx.Rect) uiaRect {
	scale := float64(win32.GetDpiForWindow(win32.HWND(p.hwnd))) / 96
	o := win32.ClientToScreen(win32.HWND(p.hwnd), win32.Point{})
	return uiaRect{float64(o.X) + r.X*scale, float64(o.Y) + r.Y*scale, r.W * scale, r.H * scale}
}

func (p *a0Provider) rootRect() uiaRect {
	cr, err := win32.GetClientRect(win32.HWND(p.hwnd))
	if err != nil {
		return uiaRect{}
	}
	o := win32.ClientToScreen(win32.HWND(p.hwnd), win32.Point{})
	return uiaRect{float64(o.X), float64(o.Y), float64(cr.Right - cr.Left), float64(cr.Bottom - cr.Top)}
}

func (p *a0Provider) childPresent() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.present
}

// a0Give writes o's interface i into an out-parameter with a new
// reference, or leaves it NULL.
func a0Give(a *callArgs, k int, o *comObject, i ifaceIndex) {
	if o != nil && o.addRef() {
		writeWord(a.out(k), o.ptr(i))
	}
}

// a0Methods puts the hard-coded provider's methods into the method table,
// once per test binary, and leaves them there. Each answers for the A0
// provider while a0Current is set and is the core's own method
// otherwise, so the other tests see the table as it was. The entries are
// never written back: UIA may still call a root it holds on its own
// threads after a test ends (review 5992, nit 5). Identity methods stay
// the core's own.
func a0Methods(t testing.TB) {
	a0MethodsOnce.Do(func() { a0MethodsErr = installA0Methods() })
	if a0MethodsErr != nil {
		t.Fatal(a0MethodsErr)
	}
}

var (
	a0MethodsOnce sync.Once
	a0MethodsErr  error
)

func installA0Methods() (err error) {
	set := func(i ifaceIndex, name string, fn func(p *a0Provider, o *comObject, a *callArgs) uintptr) {
		for s := range comIfaces[i].methods {
			m := &comIfaces[i].methods[s]
			if m.name != name {
				continue
			}
			old := m.fn
			m.fn = func(o *comObject, a *callArgs) uintptr {
				p := a0Current.Load()
				if p == nil {
					return old(o, a)
				}
				return fn(p, o, a)
			}
			return
		}
		if err == nil {
			err = fmt.Errorf("no method %s in %s", name, comIfaces[i].name)
		}
	}
	set(uiSimple, "GetPatternProvider", func(p *a0Provider, o *comObject, a *callArgs) uintptr {
		if o == p.child && a.i32(0) == uiaRangeValuePatternID && p.childPresent() {
			a0Give(a, 1, o, uiRangeValue)
		}
		return uintptr(sOK)
	})
	set(uiSimple, "GetPropertyValue", func(p *a0Provider, o *comObject, a *callArgs) uintptr {
		v := (*variant)(ptrAt(a.out(1)))
		str := func(s string) uintptr {
			b := newBSTR(s)
			if b == 0 {
				return uintptr(eOutOfMemory)
			}
			v.setPtr(vtBSTR, b)
			return uintptr(sOK)
		}
		isChild := o == p.child
		switch a.i32(0) {
		case uiaNamePropertyID:
			if isChild {
				return str(a0ChildName)
			}
			return str(a0RootName)
		case uiaControlTypePropertyID:
			if isChild {
				v.setI4(uiaSliderControlTypeID)
			} else {
				v.setI4(uiaWindowControlTypeID)
			}
		case uiaAutomationIDPropertyID:
			if isChild {
				return str("a0-slider")
			}
		case uiaFrameworkIDPropertyID:
			return str("radui")
		case uiaIsEnabledPropertyID, uiaIsControlElementPropertyID, uiaIsContentElementPropertyID:
			v.setBool(true)
		case uiaIsKeyboardFocusablePropertyID:
			v.setBool(isChild)
		}
		return uintptr(sOK)
	})
	set(uiFragment, "Navigate", func(p *a0Provider, o *comObject, a *callArgs) uintptr {
		dir := a.i32(0)
		switch {
		case o == p.root && (dir == navFirstChild || dir == navLastChild) && p.childPresent():
			a0Give(a, 1, p.child, uiFragment)
		case o == p.child && dir == navParent:
			a0Give(a, 1, p.root, uiFragment)
		}
		return uintptr(sOK)
	})
	set(uiFragment, "get_BoundingRectangle", func(p *a0Provider, o *comObject, a *callArgs) uintptr {
		r := p.rootRect()
		if o == p.child {
			r = p.screenRect(a0ChildRect)
		}
		*(*uiaRect)(ptrAt(a.out(0))) = r
		return uintptr(sOK)
	})
	set(uiFragment, "GetEmbeddedFragmentRoots", func(*a0Provider, *comObject, *callArgs) uintptr { return uintptr(sOK) })
	set(uiFragment, "SetFocus", func(*a0Provider, *comObject, *callArgs) uintptr { return uintptr(sOK) })
	set(uiFragmentRoot, "ElementProviderFromPoint", func(p *a0Provider, o *comObject, a *callArgs) uintptr {
		x, y := a.f64(0), a.f64(1)
		r := p.screenRect(a0ChildRect)
		in := x >= r.left && x < r.left+r.width && y >= r.top && y < r.top+r.height
		p.mu.Lock()
		p.points = append(p.points, [2]float64{x, y})
		if in && p.present {
			p.childFromPt++
		}
		present := p.present
		p.mu.Unlock()
		if in && present {
			a0Give(a, 2, p.child, uiFragment)
		}
		return uintptr(sOK)
	})
	set(uiFragmentRoot, "GetFocus", func(*a0Provider, *comObject, *callArgs) uintptr { return uintptr(sOK) })
	set(uiRangeValue, "SetValue", func(p *a0Provider, o *comObject, a *callArgs) uintptr {
		v := a.f64(0)
		p.mu.Lock()
		p.setValues = append(p.setValues, v)
		if v >= 0 && v <= 1 {
			p.value = v
		}
		p.mu.Unlock()
		if v < 0 || v > 1 {
			return uintptr(eInvalidArg)
		}
		return uintptr(sOK)
	})
	f64 := func(get func(p *a0Provider) float64) func(*a0Provider, *comObject, *callArgs) uintptr {
		return func(p *a0Provider, o *comObject, a *callArgs) uintptr {
			*(*float64)(ptrAt(a.out(0))) = get(p)
			return uintptr(sOK)
		}
	}
	set(uiRangeValue, "get_Value", f64(func(p *a0Provider) float64 { p.mu.Lock(); defer p.mu.Unlock(); return p.value }))
	set(uiRangeValue, "get_Maximum", f64(func(*a0Provider) float64 { return 1 }))
	set(uiRangeValue, "get_Minimum", f64(func(*a0Provider) float64 { return 0 }))
	set(uiRangeValue, "get_LargeChange", f64(func(*a0Provider) float64 { return 0.1 }))
	set(uiRangeValue, "get_SmallChange", f64(func(*a0Provider) float64 { return 0.01 }))
	set(uiRangeValue, "get_IsReadOnly", func(*a0Provider, *comObject, *callArgs) uintptr { return uintptr(sOK) }) // FALSE
	return err
}

// a0Env is the window, the provider and the hook.
type a0Env struct {
	app  *window.App
	win  *window.Window
	p    *a0Provider
	live int // liveCount before the provider's objects
	// quit is set when pump sees a close or Escape, which it does not
	// handle itself, so a loop that called it can still end on them.
	quit bool
}

func needA0(t *testing.T) {
	if os.Getenv("RADUI_E2E") != "1" {
		t.Skip("gate A0 runs on real Windows with RADUI_E2E=1")
	}
	if err := loadUIA(); err != nil {
		t.Fatalf("UI Automation: %v", err)
	}
}

func setupA0(t *testing.T) *a0Env {
	t.Logf("GOARCH %s, Go %s", runtime.GOARCH, runtime.Version())
	a0Methods(t)
	callbackPanic = func(v any, stack []byte) { t.Errorf("panic in a UIA callback: %v\n%s", v, stack) }

	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	w, err := app.NewWindow(window.Options{Title: a0RootName, Width: 480, Height: 220})
	if err != nil {
		app.Close()
		t.Fatal(err)
	}
	e := &a0Env{app: app, win: w, live: liveCount()}
	hwnd := w.Native()
	tid, _, _ := procA0GetWindowThreadProcess.Call(hwnd, 0)
	p := &a0Provider{t: t, hwnd: hwnd, uiThread: uint32(tid), present: true, value: 0.5, calls: map[string]map[string]int{}}
	p.root = newRoot(elemKey{hwnd: hwnd, id: 1, role: RoleWindow}, p)
	p.child = newElement(elemKey{hwnd: hwnd, id: 2, role: RoleSlider}, p.root, p)
	a0Current.Store(p)
	e.p = p
	tr := p.trace
	callTrace.Store(&tr)
	remove := winhook.Set(uiaHook(hookFuncs{
		root: func(h uintptr) *comObject {
			p.mu.Lock()
			defer p.mu.Unlock()
			if h != p.hwnd || p.destroyed {
				return nil
			}
			p.root.addRef()
			return p.root
		},
		destroyed: func(h uintptr) {
			if h != p.hwnd {
				return
			}
			p.mu.Lock()
			p.destroyed = true
			p.mu.Unlock()
			p.root.markDead()
		},
	}))
	t.Cleanup(func() {
		// Close the app first, with the hook still installed, so that the
		// window's WM_DESTROY reaches UIA on a failed run too (review
		// 5992, nit 5). Then the hook goes, and the provider after it.
		app.Close()
		remove()
		callTrace.Store(nil)
		a0Current.Store(nil)
		callbackPanic = func(v any, stack []byte) {
			go panic(fmt.Sprintf("a11y: panic in a UI Automation callback: %v\n\n%s", v, stack))
		}
	})
	t.Logf("window %#x, UI thread %d, test goroutine's thread %d, DPI %d", hwnd, p.uiThread, threadID(), win32.GetDpiForWindow(win32.HWND(hwnd)))
	e.paint()
	return e
}

func (e *a0Env) paint() {
	if e.win.Closed() {
		return
	}
	fb := e.win.Framebuffer()
	fb.Clear(gfx.RGB(250, 250, 250))
	s := e.win.Scale()
	r := a0ChildRect
	if e.p.childPresent() {
		fb.FillRect(gfx.Rect{X: r.X * s, Y: r.Y * s, W: r.W * s, H: r.H * s}, gfx.RGB(60, 110, 200))
	}
	e.win.Present()
}

// pump keeps this goroutine in Poll until done is true or d passes. It
// repaints on resizes and notes a close or Escape in e.quit.
func (e *a0Env) pump(d time.Duration, done func() bool) bool {
	end := time.Now().Add(d)
	for !done() {
		if time.Now().After(end) {
			return false
		}
		for ev := range e.app.PollTimeout(10 * time.Millisecond) {
			switch ev := ev.(type) {
			case window.ResizeEvent:
				e.paint()
			case window.CloseEvent:
				e.quit = true
			case window.KeyEvent:
				if ev.Pressed && ev.Key == window.KeyEscape {
					e.quit = true
				}
			}
		}
	}
	return true
}

// await pumps until a value arrives on ch, or fails the test after d.
func await[T any](t *testing.T, e *a0Env, d time.Duration, what string, ch <-chan T) T {
	t.Helper()
	var v T
	got := false
	if !e.pump(d, func() bool {
		select {
		case v = <-ch:
			got = true
		default:
		}
		return got
	}) {
		t.Fatalf("timed out after %v waiting for %s", d, what)
	}
	return v
}

// onMTAThread runs f on a new OS thread initialized as a multithreaded
// apartment, and reports its thread ID to tid first.
func onMTAThread(tid *atomic.Uint32, f func()) {
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid.Store(threadID())
		hr, _, _ := procA0CoInitializeEx.Call(0, coinitMultithreaded)
		if int32(hr) >= 0 {
			defer procA0CoUninitialize.Call()
		}
		f()
	}()
}

// removeChild is the adapter-thread path of slice 5, by hand: the child
// leaves the tree, ChildRemoved is raised on the root with the child's
// runtime ID, and the child is disconnected and then marked dead.
func (e *a0Env) removeChild(t *testing.T) (raise, disc hresult) {
	type res struct{ raise, disc hresult }
	ch := make(chan res, 1)
	p := e.p
	p.mu.Lock()
	p.present = false
	p.mu.Unlock()
	e.paint()
	onMTAThread(&p.adapterThread, func() {
		r := raiseStructureChanged(p.root, structureChangeChildRemoved, p.child.rid)
		d := retire(p.child)
		ch <- res{r, d}
	})
	r := await(t, e, 10*time.Second, "the removal on the adapter thread", ch)
	return r.raise, r.disc
}

// teardown closes the window and waits, with the loop running, until
// UIA has let go of the child; it logs and returns the counts.
func (e *a0Env) teardown(t *testing.T) (child, root int32) {
	p := e.p
	e.win.Close()
	e.pump(2*time.Second, func() bool { return p.child.refs.Load() <= 1 })
	child, root = p.child.refs.Load(), p.root.refs.Load()
	t.Logf("after WM_DESTROY and up to 2 s of Poll: child %d references (the provider holds 1), root %d (the provider holds 1, the child 1)", child, root)
	before := liveCount()
	p.child.release()
	p.root.release()
	t.Logf("after the provider let go: %d of its 2 objects still live (held by UIA)", liveCount()-(before-2))
	return child, root
}

func (e *a0Env) report(t *testing.T) {
	p := e.p
	p.mu.Lock()
	t.Logf("SetValue received %d times: %v", len(p.setValues), firstN(p.setValues, 8))
	t.Logf("ElementProviderFromPoint received %d times (%d returned the child): %v", len(p.points), p.childFromPt, firstN(p.points, 8))
	p.mu.Unlock()
	t.Logf("provider calls by thread (UI thread %d, client %d, adapter %d):\n%s", p.uiThread, p.clientThread.Load(), p.adapterThread.Load(), p.threadReport())
	t.Logf("bad this %d, refcount underflows %d, AddRef at zero %d, stale frees %d", badThisCalls.Load(), refUnderflows.Load(), refFromZero.Load(), staleFrees.Load())
}

func firstN[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// The client. Every call goes through the interface's vtable
// (comcall_windows_test.go), as a C client's would.

func releaseIf(p uintptr) {
	if p != 0 {
		clientRelease(p)
	}
}

// outCall calls a method whose last parameter is an out pointer. Out
// memory is outside the Go heap (testMem), so no Go pointer travels as
// a uintptr.
func outCall(p uintptr, slot int, args ...uintptr) (uintptr, hresult) {
	out := testMem.alloc(ptrSize)
	hr := hresult(uint32(comCall(p, slot, append(args, out)...)))
	return readWord(out), hr
}

func elementName(el uintptr) (string, hresult) {
	b, hr := outCall(el, slotElementCurrentName)
	if hr != sOK {
		return "", hr
	}
	s, _ := bstrString(b, maxInUnits)
	outside.freeBSTR(b)
	return s, sOK
}

func elementControlType(el uintptr) (int32, hresult) {
	out := testMem.alloc(4)
	hr := hresult(uint32(comCall(el, slotElementCurrentControlType, out)))
	return *(*int32)(ptrAt(out)), hr
}

// children lists the raw-view children of el with their names; the
// caller releases them.
func children(walker, el uintptr) (els []uintptr, names []string) {
	c, hr := outCall(walker, slotWalkerFirstChild, el)
	for hr == sOK && c != 0 {
		n, _ := elementName(c)
		ct, _ := elementControlType(c)
		els = append(els, c)
		names = append(names, fmt.Sprintf("%q (control type %d)", n, ct))
		c, hr = outCall(walker, slotWalkerNextSibling, c)
	}
	return els, names
}

// setRangeValue calls IUIAutomationRangeValuePattern::SetValue(double).
// syscall.SyscallN passes the double right on amd64 (it fills the XMM
// registers too) and on 386 (two stack words), not on arm64, where it
// loads no floating-point register: there the value is set from Inspect.
func setRangeValue(p uintptr, v float64) (hresult, bool) {
	b := math.Float64bits(v)
	switch runtime.GOARCH {
	case "amd64":
		return hresult(uint32(comCall(p, slotRangeValueSetValue, uintptr(b)))), true
	case "386":
		return hresult(uint32(comCall(p, slotRangeValueSetValue, uintptr(uint32(b)), uintptr(uint32(b>>32))))), true
	}
	return 0, false
}

// a0ElementFromPoint calls IUIAutomation::ElementFromPoint(POINT): the
// 8-byte POINT is one register on 64-bit and two stack words on 386.
func a0ElementFromPoint(auto uintptr, x, y int32) (uintptr, hresult) {
	if ptrSize == 4 {
		return outCall(auto, slotAutomationElementFromPoint, uintptr(x), uintptr(y))
	}
	return outCall(auto, slotAutomationElementFromPoint, uintptr(uint64(uint32(x))|uint64(uint32(y))<<32))
}

// a0Covered and a0Uncovered count the client's ElementFromPoint queries
// made while another program's window was at the point, and the others.
var a0Covered, a0Uncovered atomic.Int32

// a0OtherProcess reports whether window h belongs to another process.
func a0OtherProcess(h uintptr) bool {
	var pid uint32
	procA0GetWindowThreadProcess.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid != 0 && pid != uint32(os.Getpid())
}

// a0TopWindowAt is the top-level window at screen point (x, y)
// (WindowFromPoint, then GetAncestor GA_ROOT). The POINT is passed as
// a0ElementFromPoint passes it.
func a0TopWindowAt(x, y int32) uintptr {
	var h uintptr
	if ptrSize == 4 {
		h, _, _ = procA0WindowFromPoint.Call(uintptr(x), uintptr(y))
	} else {
		h, _, _ = procA0WindowFromPoint.Call(uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32))
	}
	if h == 0 {
		return 0
	}
	const gaRoot = 2
	r, _, _ := procA0GetAncestor.Call(h, gaRoot)
	return r
}

type a0Msg struct {
	step string
	err  string
	data any
}

// TestUIAGateA0 is the automated part of gate A0.
func TestUIAGateA0(t *testing.T) {
	needA0(t)
	e := setupA0(t)
	p := e.p
	e.pump(500*time.Millisecond, func() bool { return false }) // let the window show

	cr := p.screenRect(a0ChildRect)
	px, py := int32(cr.left+cr.width/2), int32(cr.top+cr.height/2)
	t.Logf("child on screen at %+v; ElementFromPoint will ask for (%d, %d)", cr, px, py)

	msgs := make(chan a0Msg)
	ack := make(chan struct{})
	onMTAThread(&p.clientThread, func() { a0Client(p.hwnd, px, py, msgs, ack) })

	type counts struct{ child, root int32 }
	var reps []counts
	var kept bool
	for {
		m := await(t, e, 30*time.Second, "the UIA client", msgs)
		if m.err != "" {
			t.Errorf("client, %s: %s", m.step, m.err)
		}
		switch m.step {
		case "fatal":
			e.report(t)
			t.FailNow()
		case "children":
			t.Logf("raw-view children of the window: %v", m.data)
			continue
		case "rep":
			reps = append(reps, counts{p.child.refs.Load(), p.root.refs.Load()})
			ack <- struct{}{}
			continue
		case "kept":
			kept = true
			t.Logf("references with the client holding the child: child %d, root %d", p.child.refs.Load(), p.root.refs.Load())
			raise, disc := e.removeChild(t)
			t.Logf("removal: UiaRaiseStructureChangedEvent(ChildRemoved) = %#x, UiaDisconnectProvider = %#x", raise, disc)
			if disc != sOK {
				t.Errorf("UiaDisconnectProvider of the child = %#x, want S_OK", disc)
			}
			ack <- struct{}{}
			continue
		case "after removal":
			t.Logf("after the removal: %v", m.data)
			continue
		case "done":
		default:
			t.Logf("client: %s %v", m.step, m.data)
			continue
		}
		break
	}
	if !kept {
		t.Error("the client never reached the removal")
	}
	t.Logf("references after each of the %d walks (child, root): %v", len(reps), reps)
	// A leak grows with every walk; a core that releases late moves the
	// counts up and down (3, 4, 3). So the last walk is compared with the
	// highest of walks 2 to 4 (walk 1 warms the core's caches), not each
	// walk with the one before (review 5992, nit 4). Every count is
	// logged above for a person to judge.
	if len(reps) >= 3 {
		base := reps[1]
		for _, r := range reps[2:min(4, len(reps))] {
			base.child, base.root = max(base.child, r.child), max(base.root, r.root)
		}
		if last := reps[len(reps)-1]; last.child > base.child || last.root > base.root {
			t.Errorf("references grew over the walks: the last walk has %v, walks 2 to 4 at most %v", last, base)
		}
	}
	e.report(t)

	p.mu.Lock()
	sv, pts := slices.Clone(p.setValues), slices.Clone(p.points)
	p.mu.Unlock()
	if runtime.GOARCH != "arm64" {
		if len(sv) == 0 {
			t.Error("SetValue never reached the provider")
		}
		for _, v := range sv {
			if v != a0SetValue {
				t.Errorf("SetValue received %v (bits %#x), want exactly %v", v, math.Float64bits(v), a0SetValue)
				break
			}
		}
	}
	if len(pts) == 0 {
		if a0Covered.Load() > 0 && a0Uncovered.Load() == 0 {
			// GitHub's Windows arm64 runners have another program's
			// window over the test window: UIA asks that window.
			t.Logf("ElementProviderFromPoint never reached the provider: another program's window was at (%d, %d) at each query", px, py)
		} else {
			t.Error("ElementProviderFromPoint never reached the provider")
		}
	}
	for _, pt := range pts {
		if pt != [2]float64{float64(px), float64(py)} {
			t.Errorf("ElementProviderFromPoint received (%v, %v), want exactly (%d, %d)", pt[0], pt[1], px, py)
			break
		}
	}

	child, _ := e.teardown(t)
	if child > 1 {
		t.Errorf("the child still has %d references 2 s after WM_DESTROY, want 1 (the provider's own)", child)
	}
}

// a0Client is the UIA client, on its own MTA thread. It reports each
// step on msgs and waits on ack where the test must act in between.
func a0Client(hwnd uintptr, px, py int32, msgs chan<- a0Msg, ack <-chan struct{}) {
	fatal := func(step string, hr hresult) {
		msgs <- a0Msg{step: "fatal", err: fmt.Sprintf("%s failed: %#x", step, hr)}
	}
	out := testMem.alloc(ptrSize)
	r, _, _ := procA0CoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIUIAutomation)), out)
	auto := readWord(out)
	if hr := hresult(uint32(r)); hr != sOK {
		fatal("CoCreateInstance(CUIAutomation)", hr)
		return
	}
	defer releaseIf(auto)
	walker, hr := outCall(auto, slotAutomationRawViewWalker)
	if hr != sOK {
		fatal("get_RawViewWalker", hr)
		return
	}
	defer releaseIf(walker)

	// findChild walks the window's raw view for the slider; the caller
	// releases it.
	findChild := func(report bool) (uintptr, hresult) {
		root, hr := outCall(auto, slotAutomationElementFromHandle, hwnd)
		if hr != sOK {
			return 0, hr
		}
		defer releaseIf(root)
		if report {
			n, hr := elementName(root)
			ct, _ := elementControlType(root)
			msgs <- a0Msg{step: "root", data: fmt.Sprintf("ElementFromHandle: name %q (%#x), control type %d", n, hr, ct)}
		}
		els, names := children(walker, root)
		if report {
			msgs <- a0Msg{step: "children", data: names}
		}
		var found uintptr
		for _, c := range els {
			if n, _ := elementName(c); n == a0ChildName && found == 0 {
				found = c
				continue
			}
			releaseIf(c)
		}
		return found, sOK
	}

	for rep := range 20 {
		child, hr := findChild(rep == 0)
		if hr != sOK || child == 0 {
			fatal(fmt.Sprintf("walk %d: finding the child", rep+1), hr)
			return
		}
		if rep == 0 {
			ct, hr := elementControlType(child)
			msgs <- a0Msg{step: "child", data: fmt.Sprintf("control type %d (%#x), want %d", ct, hr, uiaSliderControlTypeID)}
		}
		unk, hr := outCall(child, slotElementGetCurrentPattern, uiaRangeValuePatternID)
		if hr != sOK || unk == 0 {
			msgs <- a0Msg{step: "pattern", err: fmt.Sprintf("GetCurrentPattern(RangeValue) = %#x, %#x", unk, hr)}
		} else {
			rv, hr := outCall(unk, 0, uintptr(unsafe.Pointer(&iidIUIAutomationRangeValuePattern))) // QueryInterface
			releaseIf(unk)
			if hr != sOK {
				msgs <- a0Msg{step: "pattern", err: fmt.Sprintf("QueryInterface(IUIAutomationRangeValuePattern) = %#x", hr)}
			} else {
				if shr, ok := setRangeValue(rv, a0SetValue); ok && shr != sOK {
					msgs <- a0Msg{step: "SetValue", err: fmt.Sprintf("SetValue(%v) = %#x", a0SetValue, shr)}
				}
				releaseIf(rv)
			}
		}
		if top := a0TopWindowAt(px, py); top != 0 && top != hwnd && a0OtherProcess(top) {
			a0Covered.Add(1)
		} else {
			a0Uncovered.Add(1)
		}
		pt, hr := a0ElementFromPoint(auto, px, py)
		if hr != sOK || pt == 0 {
			msgs <- a0Msg{step: "ElementFromPoint", err: fmt.Sprintf("= %#x, %#x", pt, hr)}
		} else {
			if rep == 0 {
				n, _ := elementName(pt)
				msgs <- a0Msg{step: "ElementFromPoint", data: fmt.Sprintf("found %q", n)}
			}
			releaseIf(pt)
		}
		releaseIf(child)
		msgs <- a0Msg{step: "rep"}
		<-ack
	}

	kept, hr := findChild(false)
	if hr != sOK || kept == 0 {
		fatal("finding the child to keep", hr)
		return
	}
	msgs <- a0Msg{step: "kept"}
	<-ack // the test removes the child
	n, nhr := elementName(kept)
	releaseIf(kept)
	after, _ := findChild(true)
	msgs <- a0Msg{step: "after removal", data: fmt.Sprintf("kept pointer: get_CurrentName = %q, %#x (UIA_E_ELEMENTNOTAVAILABLE is %#x); fresh walk finds the child: %v",
		n, nhr, uiaEElementNotAvailable, after != 0)}
	if nhr == sOK && n == a0ChildName {
		msgs <- a0Msg{step: "after removal", err: "the kept pointer still reads the removed child's name"}
	}
	if after != 0 {
		msgs <- a0Msg{step: "after removal", err: "a fresh walk still finds the removed child"}
		releaseIf(after)
	}
	msgs <- a0Msg{step: "done"}
}

// TestUIAGateA0Inspect keeps the A0 window open for Inspect,
// Accessibility Insights or Narrator (UIA_DESIGN.md section 13.1, the
// part by hand). Press R in the window to remove the child, Escape or
// close the window to end. It ends by itself after 15 minutes.
func TestUIAGateA0Inspect(t *testing.T) {
	needA0(t)
	if os.Getenv("RADUI_A0_INSPECT") != "1" {
		t.Skip("set RADUI_A0_INSPECT=1 to keep the A0 window open for Inspect")
	}
	e := setupA0(t)
	t.Logf("window %q is open: inspect it, set the slider's value, hover it; press R in the window to remove the child; Escape or close to end", a0RootName)
	end := time.Now().Add(15 * time.Minute)
	nextReport := time.Now().Add(10 * time.Second)
	removed := false
loop:
	for time.Now().Before(end) && !e.quit {
		remove := false
		for ev := range e.app.PollTimeout(50 * time.Millisecond) {
			switch ev := ev.(type) {
			case window.CloseEvent:
				break loop
			case window.ResizeEvent:
				e.paint()
			case window.KeyEvent:
				if !ev.Pressed {
					continue
				}
				switch {
				case ev.Key == window.KeyEscape:
					break loop
				case ev.Key == window.KeyR && !removed:
					remove = true
				}
			}
		}
		// Outside the Poll loop: removeChild pumps, and pump notes a close
		// or Escape that comes meanwhile in e.quit (review 5992, nit 6).
		if remove {
			removed = true
			raise, disc := e.removeChild(t)
			fmt.Fprintf(os.Stderr, "A0: child removed: ChildRemoved %#x, UiaDisconnectProvider %#x\n", raise, disc)
			t.Logf("removal: UiaRaiseStructureChangedEvent(ChildRemoved) = %#x, UiaDisconnectProvider = %#x", raise, disc)
		}
		if time.Now().After(nextReport) {
			nextReport = time.Now().Add(10 * time.Second)
			e.p.mu.Lock()
			fmt.Fprintf(os.Stderr, "A0: %d calls so far; last SetValue %v; last point %v; child refs %d, root refs %d\n",
				callsTotal(e.p.calls), lastOf(e.p.setValues), lastOf(e.p.points), e.p.child.refs.Load(), e.p.root.refs.Load())
			e.p.mu.Unlock()
		}
	}
	e.report(t)
	e.teardown(t)
}

func callsTotal(m map[string]map[string]int) int {
	n := 0
	for _, k := range m {
		for _, c := range k {
			n += c
		}
	}
	return n
}

func lastOf[T any](s []T) any {
	if len(s) == 0 {
		return "none"
	}
	return s[len(s)-1]
}
