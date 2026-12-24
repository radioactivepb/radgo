package window

import (
	"image"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

type fakeBackend struct {
	app   *App
	waits []time.Duration
	feed  func(a *App)
	wakes atomic.Int32
	mons  []Monitor
}

func (f *fakeBackend) newWindow(w *Window, o Options) (windowBackend, error) {
	return &fakeWindow{w: w}, nil
}
func (f *fakeBackend) newPopup(w, parent *Window, o PopupOptions) (windowBackend, error) {
	fw := &fakeWindow{w: w}
	fw.reposition(o)
	return fw, nil
}
func (f *fakeBackend) wait(t time.Duration) error {
	f.waits = append(f.waits, t)
	if f.feed != nil {
		f.feed(f.app)
	}
	return nil
}
func (f *fakeBackend) close()                        {}
func (f *fakeBackend) wake()                         { f.wakes.Add(1) }
func (f *fakeBackend) setClipboard(bool, string)     {}
func (f *fakeBackend) clipboard(bool) (string, bool) { return "", false }
func (f *fakeBackend) monitorList() []Monitor        { return slices.Clone(f.mons) }

type fakeWindow struct {
	w        *Window
	presents int
	waiting  func() // called by framebuffer
	closed   bool
	limits   [4]int
	icons    []*image.NRGBA
	mon      *Monitor
	subpix   Subpixel
	// shown records hide (false) and show (true) calls, activated the
	// tokens of activate calls, above the last setKeepAbove.
	shown     []bool
	activated []string
	above     bool
	attention int  // requestAttention calls
	capture   bool // the last setShortcutCapture
}

func (f *fakeWindow) setSize(w, h int) error {
	f.w.width, f.w.height = w, h
	fw, fh := f.w.FramebufferSize()
	f.w.app.push(ResizeEvent{f.w, w, h, fw, fh})
	return nil
}
func (f *fakeWindow) setSizeLimits(a, b, c, d int) error { f.limits = [4]int{a, b, c, d}; return nil }
func (f *fakeWindow) setIcon(icons []*image.NRGBA) error { f.icons = icons; return nil }
func (f *fakeWindow) subpixel() Subpixel                 { return f.subpix }
func (f *fakeWindow) monitor() (Monitor, bool) {
	if f.mon == nil {
		return Monitor{}, false
	}
	return *f.mon, true
}

func (f *fakeWindow) framebuffer() (*gfx.Surface, error) {
	fw, fh := f.w.FramebufferSize()
	if f.waiting != nil {
		f.waiting()
	}
	return gfx.NewSurface(fw, fh), nil
}
func (f *fakeWindow) present([]gfx.Rect) error    { f.presents++; return nil }
func (f *fakeWindow) previousFrame() *gfx.Surface { return nil }
func (f *fakeWindow) framebufferAge() int         { return 0 }
func (f *fakeWindow) setTitle(string)             {}
func (f *fakeWindow) setCursor(Cursor)            {}
func (f *fakeWindow) setMaximized(on bool)        { f.w.setState(WindowState{Maximized: on}) }
func (f *fakeWindow) setFullscreen(on bool)       { f.w.setState(WindowState{Fullscreen: on}) }
func (f *fakeWindow) minimize()                   {}
func (f *fakeWindow) hide()                       { f.shown = append(f.shown, false) }
func (f *fakeWindow) show()                       { f.shown = append(f.shown, true) }
func (f *fakeWindow) activate(token string) bool {
	f.activated = append(f.activated, token)
	return true
}
func (f *fakeWindow) setKeepAbove(on bool) bool { f.above = on; return true }
func (f *fakeWindow) requestAttention() bool    { f.attention++; return true }
func (f *fakeWindow) setShortcutCapture(on bool) bool {
	f.capture = on
	return true
}
func (f *fakeWindow) reposition(o PopupOptions) bool {
	// Below the anchor, never constrained.
	f.w.setPosition(int(o.Anchor.X)-o.Margin, int(o.Anchor.Y+o.Anchor.H)-o.Margin)
	return true
}
func (f *fakeWindow) close()                           { f.closed = true }
func (f *fakeWindow) pending() bool                    { return false }
func (f *fakeWindow) acceptDrop(string, bool)          {}
func (f *fakeWindow) textInput(*TextInputSpec)         {}
func (f *fakeWindow) startDrag(map[string][]byte) bool { return false }
func (f *fakeWindow) exportHandle() string             { return "" }
func (f *fakeWindow) native() uintptr                  { return 0 }

func newFakeApp() (*App, *fakeBackend) {
	a := &App{}
	fb := &fakeBackend{app: a}
	a.be = fb
	return a, fb
}

func TestPollAndRunning(t *testing.T) {
	a, fb := newFakeApp()
	if a.Running() {
		t.Error("Running with no windows")
	}
	w, err := a.NewWindow(Options{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Running() || w.Title() != "t" {
		t.Fatal("window not open")
	}
	if fw, fh := w.FramebufferSize(); fw != 640 || fh != 480 {
		t.Errorf("default size %dx%d", fw, fh)
	}
	w.scale = 1.5
	if fw, fh := w.FramebufferSize(); fw != 960 || fh != 720 {
		t.Errorf("scaled size %dx%d", fw, fh)
	}

	// Queued events are returned without blocking; breaking out early
	// keeps the rest for the next Poll.
	a.push(FocusEvent{w, true})
	a.push(CloseEvent{w})
	a.push(FocusEvent{w, false})
	for ev := range a.Poll() {
		if _, ok := ev.(FocusEvent); !ok {
			t.Fatalf("first event %T", ev)
		}
		break
	}
	if fb.waits[len(fb.waits)-1] != 0 {
		t.Error("Poll blocked with events pending")
	}
	var got []Event
	for ev := range a.Poll() {
		got = append(got, ev)
	}
	if len(got) != 2 {
		t.Fatalf("kept %d events, want 2", len(got))
	}
	if _, ok := got[0].(CloseEvent); !ok {
		t.Errorf("order: %T", got[0])
	}

	// With nothing pending and no frame due, Poll waits.
	fb.feed = func(a *App) { a.push(FocusEvent{w, true}) }
	n := 0
	for range a.PollTimeout(time.Second) {
		n++
	}
	if n != 1 || fb.waits[len(fb.waits)-1] != time.Second {
		t.Errorf("waited %v, got %d events", fb.waits[len(fb.waits)-1], n)
	}

	// A due frame makes Poll return at once, once.
	fb.feed = nil
	w.frameReady = true
	before := len(fb.waits)
	for range a.Poll() {
	}
	if fb.waits[before] != 0 || w.frameReady {
		t.Error("frame-ready handling wrong")
	}

	if w.NeedsFrame() {
		t.Error("needs a frame because the last one is done")
	}
	w.wantFrame()
	for range a.Poll() {
	}
	for range a.PollTimeout(0) {
	}
	if !w.NeedsFrame() {
		t.Error("NeedsFrame forgotten before the present")
	}
	w.PresentDamage()
	if w.NeedsFrame() {
		t.Error("NeedsFrame after a present")
	}

	// A resize that came while Framebuffer waited is not in this frame.
	w.be.(*fakeWindow).waiting = w.wantFrame
	w.Framebuffer()
	w.Present()
	if !w.NeedsFrame() {
		t.Error("a frame that was too old satisfied NeedsFrame")
	}
	// Nor when Framebuffer is called again before the present.
	w.Framebuffer()
	w.be.(*fakeWindow).waiting = nil
	w.Framebuffer()
	w.Present()
	if !w.NeedsFrame() {
		t.Error("a second Framebuffer call forgot that the frame is too old")
	}
	w.wantFrame()
	w.Framebuffer()
	if !w.NeedsFrame() {
		t.Error("NeedsFrame false before the present")
	}
	w.Present()
	if w.NeedsFrame() {
		t.Error("NeedsFrame after the second frame")
	}

	// A resize after Framebuffer isn't in the frame either (#343).
	w.Framebuffer()
	w.width++
	w.wantFrame()
	w.PresentDamage()
	if !w.NeedsFrame() {
		t.Error("a frame of the old size satisfied NeedsFrame")
	}
	w.Framebuffer()
	w.PresentDamage()
	if w.NeedsFrame() {
		t.Error("NeedsFrame after a frame of the new size")
	}

	w.Close()
	if a.Running() || !w.Closed() || !w.be.(*fakeWindow).closed {
		t.Error("close did not stop the app")
	}
	w.Present() // no-op after close
	if p := w.be.(*fakeWindow).presents; p != 6 {
		t.Errorf("presents = %d", p)
	}
}

// Which events the app was given: a backend asks at StartDrag whether the
// release is still to come (#172).
func TestUnseen(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	for range a.PollTimeout(0) {
	}
	a.push(PointerEvent{Window: w, Kind: PointerMove})
	a.push(ButtonEvent{Window: w, Button: ButtonLeft})
	up := a.pushed
	n := 0
	for range a.Poll() {
		n++
		a.push(FocusEvent{w, true}) // what the app does queues more
		if want := n == 1; a.unseen(up) != want {
			t.Errorf("at event %d: unseen %v, want %v", n, !want, want)
		}
	}
	for range a.Poll() {
	}
	// Left early, the rest is still unseen.
	a.push(PointerEvent{Window: w, Kind: PointerMove})
	a.push(ButtonEvent{Window: w, Button: ButtonLeft})
	up = a.pushed
	for range a.Poll() {
		break
	}
	if !a.unseen(up) {
		t.Error("the release counts as seen after an early break")
	}
	for range a.Poll() {
	}
	if a.unseen(up) {
		t.Error("the release is unseen after it was given")
	}
}

func TestKeyString(t *testing.T) {
	for k, want := range map[Key]string{KeyA: "A", Key7: "7", KeyF12: "F12", KeyKP3: "KP3", KeyEnter: "Enter", KeyRightSuper: "RightSuper"} {
		if got := k.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", k, got, want)
		}
	}
}

type postedEvent struct{ n int }

func (postedEvent) Target() *Window { return nil }

func TestPost(t *testing.T) {
	a, fb := newFakeApp()
	a.NewWindow(Options{})
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() { defer wg.Done(); a.Post(postedEvent{i}) }()
	}
	wg.Wait()
	if fb.wakes.Load() != 50 {
		t.Errorf("%d wakes", fb.wakes.Load())
	}
	seen := map[int]bool{}
	for ev := range a.PollTimeout(0) {
		seen[ev.(postedEvent).n] = true
	}
	if len(seen) != 50 {
		t.Errorf("%d of 50 posted events", len(seen))
	}
	// Posted while waiting: delivered by the same Poll.
	fb.feed = func(a *App) { a.Post(postedEvent{99}) }
	n := 0
	for range a.Poll() {
		n++
	}
	if n != 1 {
		t.Errorf("%d events posted during wait", n)
	}
}

func TestFileDialogWithoutDesktop(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	id := w.ShowFileDialog(FileDialog{})
	var got []Event
	for ev := range a.PollTimeout(0) {
		got = append(got, ev)
	}
	if len(got) != 1 || got[0].(FileDialogEvent).ID != id || got[0].(FileDialogEvent).Err != ErrNoFileDialogs || got[0].Target() != w {
		t.Errorf("%+v", got)
	}
}

func TestPopups(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 20, W: 30, H: 5}, Width: 50, Height: 40, Margin: 4})
	if err != nil {
		t.Fatal(err)
	}
	if p.Parent() != w || p.Toplevel() != w || w.Toplevel() != w {
		t.Error("parents")
	}
	if x, y := p.Position(); x != 6 || y != 21 {
		t.Errorf("position %d,%d", x, y)
	}
	if pw, ph := p.Size(); pw != 58 || ph != 48 {
		t.Errorf("size %dx%d", pw, ph)
	}
	sub, _ := p.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 40, Y: 30}})
	var moves int
	for ev := range a.PollTimeout(0) {
		if _, ok := ev.(MoveEvent); ok {
			moves++
		}
	}
	if moves != 2 {
		t.Errorf("%d MoveEvents, want 2", moves)
	}
	if !a.Running() {
		t.Error("not running")
	}
	w.Close()
	if !p.Closed() || !sub.Closed() || len(a.windows) != 0 {
		t.Error("popups outlived their parent")
	}
	if a.Running() {
		t.Error("running with only popups")
	}
	pf := p.be.(*fakeWindow)
	if !pf.closed {
		t.Error("backend not closed")
	}
}

func TestPopupSideMirror(t *testing.T) {
	for _, c := range [][2]PopupSide{
		{PopupBelow, PopupBelowAlignRight}, {PopupAbove, PopupAboveAlignRight}, {PopupRight, PopupLeft},
	} {
		if got := c[0].Mirror(); got != c[1] {
			t.Errorf("%v.Mirror() = %v, want %v", c[0], got, c[1])
		}
		if got := c[1].Mirror(); got != c[0] {
			t.Errorf("%v.Mirror() = %v, want %v", c[1], got, c[0])
		}
	}
}

func TestPlacePopup(t *testing.T) {
	screen := gfx.Rect{X: 0, Y: 0, W: 1000, H: 800}
	for _, c := range []struct {
		name   string
		anchor gfx.Rect
		side   PopupSide
		w, h   float64
		x, y   float64
	}{
		{"below", gfx.Rect{X: 100, Y: 100, W: 50, H: 20}, PopupBelow, 200, 300, 100, 120},
		{"flip above", gfx.Rect{X: 100, Y: 700, W: 50, H: 20}, PopupBelow, 200, 300, 100, 400},
		{"slide x", gfx.Rect{X: 900, Y: 100, W: 50, H: 20}, PopupBelow, 200, 300, 800, 120},
		{"too tall: slide", gfx.Rect{X: 100, Y: 400, W: 50, H: 20}, PopupBelow, 200, 500, 100, 300},
		{"right", gfx.Rect{X: 100, Y: 100, W: 50, H: 20}, PopupRight, 200, 300, 150, 100},
		{"flip left", gfx.Rect{X: 850, Y: 100, W: 50, H: 20}, PopupRight, 200, 300, 650, 100},
		{"right slides up", gfx.Rect{X: 100, Y: 700, W: 50, H: 20}, PopupRight, 200, 300, 150, 500},
		{"above", gfx.Rect{X: 100, Y: 500, W: 50, H: 20}, PopupAbove, 200, 300, 100, 200},
		{"above flips below", gfx.Rect{X: 100, Y: 100, W: 50, H: 20}, PopupAbove, 200, 300, 100, 120},
		{"left flips right", gfx.Rect{X: 100, Y: 100, W: 50, H: 20}, PopupLeft, 200, 300, 150, 100},
		// Right-to-left: right edges lined up.
		{"below align right", gfx.Rect{X: 500, Y: 100, W: 50, H: 20}, PopupBelowAlignRight, 200, 300, 350, 120},
		{"below align right flips above", gfx.Rect{X: 500, Y: 700, W: 50, H: 20}, PopupBelowAlignRight, 200, 300, 350, 400},
		{"below align right slides x", gfx.Rect{X: 50, Y: 100, W: 50, H: 20}, PopupBelowAlignRight, 200, 300, 0, 120},
		{"above align right", gfx.Rect{X: 500, Y: 500, W: 50, H: 20}, PopupAboveAlignRight, 200, 300, 350, 200},
		{"above align right flips below", gfx.Rect{X: 500, Y: 100, W: 50, H: 20}, PopupAboveAlignRight, 200, 300, 350, 120},
		{"point align right", gfx.Rect{X: 500, Y: 100}, PopupBelowAlignRight, 200, 300, 300, 100},
	} {
		x, y := PlacePopup(c.anchor, c.side, c.w, c.h, screen)
		if x != c.x || y != c.y {
			t.Errorf("%s: %v,%v want %v,%v", c.name, x, y, c.x, c.y)
		}
	}
}

// modalDesktop answers a file dialog before fileDialog returns, as the
// Windows (and macOS) backend does: the dialog runs modally inside the
// call and its answer is queued on the way out.
type modalDesktop struct{ a *App }

func (d modalDesktop) appearance() AppearanceEvent { return AppearanceEvent{} }
func (d modalDesktop) fileDialog(w *Window, id int, _ FileDialog) {
	d.a.push(FileDialogEvent{Window: w, ID: id, Filter: -1, Err: ErrDialogCancelled})
}
func (d modalDesktop) windowClosed(*Window) {}
func (d modalDesktop) close()               {}

// The answer of a modal dialog (Cancel included) is returned by the
// next Poll without waiting for anything else to happen (#86).
func TestFileDialogModalAnswerNoWait(t *testing.T) {
	a, fb := newFakeApp()
	a.desk = modalDesktop{a}
	w, _ := a.NewWindow(Options{})
	for range a.PollTimeout(0) { // the first frame
	}
	id := w.ShowFileDialog(FileDialog{Mode: OpenFile})
	before := len(fb.waits)
	var got []Event
	for ev := range a.Poll() { // the fake records the timeout of each wait
		got = append(got, ev)
	}
	if len(fb.waits) != before+1 || fb.waits[before] != 0 {
		t.Errorf("Poll waited %v with the answer queued", fb.waits[before:])
	}
	if len(got) != 1 {
		t.Fatalf("got %+v, want the dialog's answer", got)
	}
	if e, ok := got[0].(FileDialogEvent); !ok || e.ID != id || e.Err != ErrDialogCancelled || e.Target() != w {
		t.Errorf("got %+v", got[0])
	}
}

// NewWindow after App.Close fails and adds no window, instead of
// returning a Window around a backend that is gone (#161: on Windows it
// had a nil backend and FramePending panicked).
func TestNewWindowAfterClose(t *testing.T) {
	a, _ := newFakeApp()
	a.Close()
	w, err := a.NewWindow(Options{})
	if err == nil || w != nil {
		t.Fatalf("NewWindow after Close = %v, %v; want an error", w, err)
	}
	if len(a.windows) != 0 {
		t.Errorf("%d windows kept", len(a.windows))
	}
}
