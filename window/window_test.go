package window

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/gfx"
)

type fakeBackend struct {
	app   *App
	waits []time.Duration
	feed  func(a *App)
	wakes atomic.Int32
}

func (f *fakeBackend) newWindow(w *Window, o Options) (windowBackend, error) {
	return &fakeWindow{w: w}, nil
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

type fakeWindow struct {
	w        *Window
	presents int
	closed   bool
}

func (f *fakeWindow) framebuffer() (*gfx.Surface, error) {
	fw, fh := f.w.FramebufferSize()
	return gfx.NewSurface(fw, fh), nil
}
func (f *fakeWindow) present(*gfx.Rect) error          { f.presents++; return nil }
func (f *fakeWindow) framebufferAge() int              { return 0 }
func (f *fakeWindow) setTitle(string)                  {}
func (f *fakeWindow) setCursor(Cursor)                 {}
func (f *fakeWindow) setMaximized(on bool)             { f.w.setState(WindowState{Maximized: on}) }
func (f *fakeWindow) setFullscreen(on bool)            { f.w.setState(WindowState{Fullscreen: on}) }
func (f *fakeWindow) minimize()                        {}
func (f *fakeWindow) close()                           { f.closed = true }
func (f *fakeWindow) pending() bool                    { return false }
func (f *fakeWindow) acceptDrop(string)                {}
func (f *fakeWindow) textInput(*TextInputSpec)         {}
func (f *fakeWindow) startDrag(map[string][]byte) bool { return false }
func (f *fakeWindow) exportHandle() string             { return "" }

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

	w.Present()
	w.Close()
	if a.Running() || !w.Closed() || !w.be.(*fakeWindow).closed {
		t.Error("close did not stop the app")
	}
	w.Present() // no-op after close
	if p := w.be.(*fakeWindow).presents; p != 1 {
		t.Errorf("presents = %d", p)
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
