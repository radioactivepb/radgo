//go:build linux || windows || darwin

package window

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// monkey is the state of a run of TestRandomE2E.
type monkey struct {
	t                *testing.T
	a                *App
	p                e2eUser
	r                *rand.Rand
	log              []string
	wins             []*Window
	press            map[*Window]map[Button]bool
	in               map[*Window]bool
	drags            map[*Window]int
	reads            map[int]*Window
	hidden           map[*Window]time.Time // since when, for windows hidden now
	accept, startNow bool
	btn              bool
	keys             map[uint32]bool
	beat             atomic.Int64
	step             atomic.Value
	bad              bool
}

func (m *monkey) note(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	m.log = append(m.log, s)
	if len(m.log) > 200 {
		m.log = m.log[len(m.log)-200:]
	}
}
func (m *monkey) fail(f string, a ...any) {
	m.bad = true
	m.t.Errorf(f, a...)
	for _, l := range m.log {
		m.t.Log("   ", l)
	}
}

func (m *monkey) id(w *Window) string {
	if w == nil {
		return "nil"
	}
	return w.title + fmt.Sprintf("@%p", w)[8:]
}

// e2eUser is the hand on the mouse and the keyboard, with evdev codes. Its
// places are the screen's own pixels, points on macOS.
type e2eUser interface {
	MoveTo(x, y uint32) error
	Button(b uint32, pressed bool) error
	Key(code uint32, pressed bool) error
	Close()
}

func (m *monkey) event(e Event) {
	w := e.Target()
	switch e := e.(type) {
	case PointerEvent:
		if at, ok := m.hidden[w]; ok && time.Since(at) > time.Second && e.Kind != PointerLeave {
			m.fail("the pointer is over %s, which is hidden", m.id(w))
		}
		if m.startNow && e.Kind == PointerMove {
			m.startNow = false
			ok := w.StartDrag(map[string][]byte{"text/plain": []byte("x"), "text/html": bytes.Repeat([]byte("y"), 200000)})
			m.note("  StartDrag %s = %v", m.id(w), ok)
			if ok {
				m.drags[w]++
			}
		}
		return
	case ButtonEvent:
		m.note("  button %v %v on %s (%.0f,%.0f)", e.Button, e.Pressed, m.id(w), e.X, e.Y)
		if m.press[w] == nil {
			m.press[w] = map[Button]bool{}
		}
		if e.Pressed && m.press[w][e.Button] {
			m.fail("button %v pressed=%v twice on %s", e.Button, e.Pressed, m.id(w))
		}
		m.press[w][e.Button] = e.Pressed
	case DropEvent:
		m.note("  drop %v released %v on %s", e.Kind, e.Released, m.id(w))
		if e.Kind != DropLeave && m.accept && !w.closed && e.Kind != DropDrop {
			w.AcceptDrop("text/html")
		}
		if e.Kind == DropDrop && len(e.Data) != 200000 && len(e.Data) != 0 {
			m.fail("drop has %d bytes", len(e.Data))
		}
	case DragEndEvent:
		m.note("  dragend %v %v", e.Action, e.Kind)
		m.drags[w]--
		if m.drags[w] < 0 {
			m.fail("a DragEndEvent too many on %s", m.id(w))
		}
	case ClipboardEvent:
		if m.reads[e.ID] != w {
			m.fail("answer %d not asked for", e.ID)
		}
		delete(m.reads, e.ID)
		if e.Err != nil && e.Err != ErrNoClipboardData {
			m.fail("clipboard: %v", e.Err)
		}
	case FocusEvent, StateEvent, SuspendEvent, ResizeEvent, TitleBarEvent:
		m.note("  %T%+v", e, e)
	case CloseEvent:
		m.note("  close %s%s", m.id(w), m.traceClose(w))
		if w.parent != nil && !w.closed {
			w.Close()
		}
	}
}

// hides keeps m.hidden after a step: windows are also hidden and shown with
// their owner, and by Activate.
func (m *monkey) hides() {
	for _, w := range m.a.windows {
		_, was := m.hidden[w]
		switch {
		case w.hidden && !was:
			m.hidden[w] = time.Now()
			m.note("  %s is hidden", m.id(w))
		case !w.hidden && was:
			delete(m.hidden, w)
			m.note("  %s is shown", m.id(w))
		}
	}
}

func (m *monkey) pump(d time.Duration) {
	for end := time.Now().Add(d); ; {
		for e := range m.a.PollTimeout(5 * time.Millisecond) {
			m.event(e)
		}
		m.beat.Store(time.Now().UnixNano())
		for _, w := range append([]*Window(nil), m.a.windows...) {
			if !w.closed && !w.FramePending() && (w.NeedsFrame() || m.r.IntN(10) == 0) {
				fw, fh := w.FramebufferSize()
				s := w.Framebuffer()
				if s.W == 0 || s.H == 0 {
					m.fail("empty framebuffer for %s, %dx%d", m.id(w), fw, fh)
				}
				s.Clear(gfx.RGB(200, 200, uint8(m.r.IntN(255))))
				if m.r.IntN(2) == 0 {
					w.PresentDamage(gfx.Rect{W: 20, H: 20})
				} else {
					w.Present()
				}
			}
		}
		if err := m.a.Err(); err != nil && !m.bad {
			m.fail("app failed: %v", err)
			return
		}
		if time.Now().After(end) {
			return
		}
	}
}

// settle lets go of the button, waits until all is quiet and checks that the
// app and the desktop agree.
func (m *monkey) settle() {
	if m.btn {
		m.p.Button(0x110, false)
		m.btn = false
	}
	m.step.Store("settle")
	m.note("settle")
	m.p.MoveTo(640, 400) // macOS tells of a lost release at the next motion
	m.pump(randomSettle * time.Millisecond)
	m.awaitDrags()
	if m.bad {
		return
	}
	foc := 0
	for _, w := range m.a.windows {
		if w.focused {
			foc++
		}
		if w.hidden && w.focused {
			m.fail("%s hidden and focused", m.id(w))
		}
		for b, down := range m.press[w] {
			if down {
				m.fail("%s never heard of the release of button %v", m.id(w), b)
			}
		}
		if n := m.drags[w]; n != 0 {
			m.fail("%d drags of %s have not ended", n, m.id(w))
		}
		m.settledWindow(w)
	}
	if foc > 1 {
		m.fail("%d windows focused", foc)
	}
	m.settledDesktop()
}

// awaitDrags gives drags the time to end that X11 allows a target which has
// stopped answering: one of the app's own popups may have closed under it.
func (m *monkey) awaitDrags() {
	for end := time.Now().Add(3 * time.Second); !m.bad && time.Now().Before(end); m.pump(20 * time.Millisecond) {
		open := false
		for w, n := range m.drags {
			open = open || n != 0 && !w.closed
		}
		if !open {
			return
		}
	}
}

// TestRandomE2E uses windows, popups, drags, the clipboard, the mouse and the
// keyboard at random for RADUI_E2E_RANDOM seconds, and checks what must always
// hold: the connection lives, every press has one release, every drag one
// end, every clipboard request one answer, and once all is quiet the app and
// the compositor agree on sizes, states and focus. It is for hunting, not for
// CI: a failure prints the last steps, and RADUI_E2E_SEED repeats a run as far
// as the compositor's timing allows. It takes the pointer, so give it a
// hidden desktop: sway, KWin (KWIN_WAYLAND_NO_PERMISSION_CHECKS=1), Mutter
// (wltest.MutterBusEnv) or Xvfb with a window manager. Windows and macOS have
// no hidden desktop: there it takes the real pointer, for a machine that
// nobody uses meanwhile. It presses only on its own windows, lets drags go
// only over them, and leaves the clipboard alone:
//
//	WAYLAND_DISPLAY=wayland-1 RADUI_E2E_RANDOM=20 go test -run TestRandomE2E ./window
func TestRandomE2E(t *testing.T) {
	secs, _ := strconv.Atoi(os.Getenv("RADUI_E2E_RANDOM"))
	if secs == 0 {
		t.Skip("set RADUI_E2E_RANDOM to the seconds it may take, on a hidden desktop")
	}
	seed, _ := strconv.ParseUint(os.Getenv("RADUI_E2E_SEED"), 10, 64)
	if seed == 0 {
		seed = uint64(time.Now().UnixNano()) % 1e6
	}
	t.Log("seed", seed)
	before := runtime.NumGoroutine()
	m := &monkey{t: t, r: rand.New(rand.NewPCG(seed, 1)), press: map[*Window]map[Button]bool{}, in: map[*Window]bool{},
		drags: map[*Window]int{}, reads: map[int]*Window{}, hidden: map[*Window]time.Time{}, keys: map[uint32]bool{}}
	onAppThread(func() { m.run(secs) })
	time.Sleep(300 * time.Millisecond)
	if g := runtime.NumGoroutine(); g > before+3 {
		buf := make([]byte, 1<<16)
		t.Errorf("%d goroutines, %d before\n%s", g, before, buf[:runtime.Stack(buf, true)])
	}
}

// run is the test on the thread the App wants.
func (m *monkey) run(secs int) {
	m.a = NewApp()
	defer m.a.Close()
	if m.a.Err() != nil {
		m.t.Error(m.a.Err())
		return
	}
	m.a.SetKeepRunning(true)
	var err error
	if m.p, err = newRandomUser(m); err != nil {
		m.t.Error(err)
		return
	}
	defer m.p.Close()
	m.beat.Store(time.Now().UnixNano())
	m.step.Store("start")
	quit := make(chan bool)
	defer close(quit)
	go func() {
		for {
			select {
			case <-quit:
				return
			case <-time.After(time.Second):
			}
			if time.Since(time.Unix(0, m.beat.Load())) > 6*time.Second {
				buf := make([]byte, 1<<16)
				fmt.Printf("HANG in %v\n%s\n", m.step.Load(), buf[:runtime.Stack(buf, true)])
				for _, l := range m.log {
					fmt.Println("  ", l)
				}
				if u, ok := m.p.(interface{ letGo() }); ok {
					u.letGo()
				}
				os.Exit(3)
			}
		}
	}()
	n := 0
	counts := map[string]int{}
	for end := time.Now().Add(time.Duration(secs) * time.Second); time.Now().Before(end) && !m.bad; n++ {
		tops := []*Window{}
		for _, w := range m.a.windows {
			if w.parent == nil {
				tops = append(tops, w)
			}
		}
		op := m.r.IntN(34)
		if len(tops) == 0 {
			op = 0
		}
		if (op >= 19 && op <= 22 || op == 32) && !randomClipboard() {
			continue
		}
		var w *Window
		if len(tops) > 0 {
			w = tops[m.r.IntN(len(tops))]
		}
		do := func(name string, f func()) {
			counts[name]++
			m.step.Store(name)
			m.note("%d %s %s", n, name, m.id(w))
			f()
			m.hides()
		}
		switch op {
		case 0:
			if len(tops) < 4 {
				o := Options{Title: fmt.Sprintf("w%d", n), Width: 200 + m.r.IntN(500), Height: 150 + m.r.IntN(400),
					CustomTitleBar: m.r.IntN(3) == 0, PreferSystemTitleBar: m.r.IntN(2) == 0, Undecorated: m.r.IntN(6) == 0,
					Maximized: m.r.IntN(6) == 0, Translucent: m.r.IntN(4) == 0}
				if m.r.IntN(5) == 0 {
					o.MinWidth, o.MinHeight = 180, 140
				}
				if w != nil && !w.hidden && m.r.IntN(2) == 0 {
					o.Owner, o.Modal = w, m.r.IntN(2) == 0
				}
				do(fmt.Sprintf("new %+v", o), func() {
					nw, err := m.a.NewWindow(o)
					if err != nil {
						m.fail("NewWindow: %v", err)
						return
					}
					nw.SetTitleBarAreas(TitleBarArea{gfx.Rect{W: 5000, H: 30}, TitleBarDrag})
				})
				counts["new"]++
			}
		case 1:
			if m.r.IntN(3) == 0 {
				do("close", func() { delete(m.drags, w); w.Close() })
			}
		case 2:
			do("hide", w.Hide)
		case 3, 4:
			do("show", w.Show)
		case 5:
			on := m.r.IntN(2) == 0
			do(fmt.Sprint("maximized ", on), func() { w.SetMaximized(on) })
		case 6:
			on := m.r.IntN(3) == 0
			do(fmt.Sprint("fullscreen ", on), func() { w.SetFullscreen(on) })
		case 7:
			on := m.r.IntN(2) == 0
			do(fmt.Sprint("decorated ", on), func() { w.SetDecorated(on) })
		case 8:
			sw, sh := 100+m.r.IntN(800), 100+m.r.IntN(600)
			do(fmt.Sprint("size ", sw, sh), func() { w.SetSize(sw, sh) })
		case 9:
			do("minimize", w.Minimize)
		case 10, 11:
			do("activate", func() { w.Activate("") })
		case 12, 13, 14:
			par := w
			for len(par.children) > 0 && m.r.IntN(3) > 0 {
				par = par.children[len(par.children)-1]
			}
			if par.closed || w.hidden || len(par.children) > 0 {
				break
			}
			grab := m.r.IntN(2) == 0 || par.parent != nil && randomGrabAll()
			do(fmt.Sprint("popup grab ", grab), func() {
				p, err := par.NewPopup(PopupOptions{Anchor: gfx.Rect{X: float64(m.r.IntN(300)), Y: float64(m.r.IntN(300)), W: 40, H: 20},
					Side: PopupSide(m.r.IntN(6)), Width: 80 + m.r.IntN(200), Height: 40 + m.r.IntN(900), Margin: m.r.IntN(12), Grab: grab, Passive: !grab && m.r.IntN(3) == 0})
				if err != nil {
					m.fail("NewPopup: %v", err)
				} else {
					p.title = "pop"
					m.note("  is %s, parent %s", m.id(p), m.id(par))
				}
			})
		case 15:
			for len(w.children) > 0 {
				w = w.children[len(w.children)-1]
			}
			if w.parent != nil {
				do("close popup", w.Close)
			}
		case 16:
			do("translucent", func() { w.SetTranslucent(m.r.IntN(2) == 0) })
		case 17:
			do("blur", func() { w.SetBlur(m.r.IntN(2) == 0) })
		case 18:
			do("limits", func() { w.SetMinSize(m.r.IntN(300), m.r.IntN(300)) })
		case 19:
			do("copy", func() { m.a.SetClipboard(fmt.Sprint("copy", n)) })
		case 20:
			do("copy rich", func() {
				m.a.SetClipboardData(map[string][]byte{MimeText: []byte("a"), "text/html": []byte("<b>a")})
			})
		case 21, 22:
			do("request", func() {
				id := w.RequestClipboard(ClipboardRequest{Types: []string{"text/html", MimeText}, Primary: m.r.IntN(4) == 0})
				m.reads[id] = w
			})
		case 23, 24:
			x, y := uint32(m.r.IntN(1280)), uint32(m.r.IntN(800))
			do(fmt.Sprint("move ", x, y), func() { m.p.MoveTo(x, y) })
		case 25, 26, 27:
			m.btn = !m.btn
			do(fmt.Sprint("left ", m.btn), func() { m.p.Button(0x110, m.btn) })
		case 28, 29:
			// A whole drag.
			if m.btn {
				m.p.Button(0x110, false)
				m.btn = false
			}
			x, y := 200+m.r.IntN(800), 150+m.r.IntN(500)
			x2, y2 := 200+m.r.IntN(800), 150+m.r.IntN(500)
			m.accept = m.r.IntN(4) > 0
			do(fmt.Sprintf("drag %d,%d to %d,%d accept %v", x, y, x2, y2, m.accept), func() {
				m.p.MoveTo(uint32(x), uint32(y))
				m.pump(20 * time.Millisecond)
				m.p.Button(0x110, true)
				m.pump(20 * time.Millisecond)
				m.startNow = true
				for i := 1; i <= 4; i++ {
					m.p.MoveTo(uint32(x+(x2-x)*i/4), uint32(y+(y2-y)*i/4))
					m.pump(10 * time.Millisecond)
				}
				if m.r.IntN(3) > 0 {
					m.p.Button(0x110, false)
				} else {
					m.btn = true
				}
				m.startNow = false
			})
		case 30, 31:
			k := []uint32{28, 30, 1, 42, 29}[m.r.IntN(5)] // Enter, A, Escape, Shift, Ctrl
			if k == 1 && !m.keys[k] && (m.keys[29] || m.keys[42]) {
				break // Ctrl+Escape and the like belong to the desktop
			}
			if (k == 29 || k == 42) && m.keys[1] {
				break
			}
			m.keys[k] = !m.keys[k]
			do(fmt.Sprint("key ", k, m.keys[k]), func() { m.p.Key(k, m.keys[k]) })
		case 32:
			do("clipboard", func() { m.a.Clipboard() })
		case 33:
			do("portal handle", func() { w.PortalHandle() })
		}
		if n%40 == 39 {
			m.settle()
		} else if m.r.IntN(3) > 0 {
			m.pump(time.Duration(m.r.IntN(60)) * time.Millisecond)
		} else {
			m.pump(0)
		}
	}
	for k, v := range m.keys {
		if v {
			m.p.Key(k, false)
		}
	}
	if m.btn {
		m.p.Button(0x110, false)
	}
	m.step.Store("end")
	m.pump(500 * time.Millisecond)
	m.awaitDrags()
	for w, c := range m.drags {
		if c != 0 && !w.closed && !m.bad {
			m.fail("%d drags of %s never ended", c, m.id(w))
		}
	}
	for id, w := range m.reads {
		if !w.closed && !m.bad {
			m.fail("clipboard read %d of %s never answered", id, m.id(w))
		}
	}
	m.t.Log(n, "steps")
}
