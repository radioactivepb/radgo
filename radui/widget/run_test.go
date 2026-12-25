package widget

import (
	"context"
	"errors"
	"iter"
	"runtime"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// fakeApp is a window.App stand-in for the loop: a queue of events, a
// running flag, and a wake-up for Post.
type fakeApp struct {
	mu      sync.Mutex
	queue   []window.Event
	running bool
	err     error
	wake    chan struct{}
	polls   int
}

func newFakeApp() *fakeApp { return &fakeApp{running: true, wake: make(chan struct{}, 1)} }

func (f *fakeApp) Running() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

func (f *fakeApp) stop() {
	f.mu.Lock()
	f.running = false
	f.mu.Unlock()
}

func (f *fakeApp) Err() error { return f.err }

func (f *fakeApp) Post(e window.Event) {
	f.mu.Lock()
	f.queue = append(f.queue, e)
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// PollTimeout waits for a posted event or the timeout (forever when
// negative; go test's -timeout catches a test that hangs).
func (f *fakeApp) PollTimeout(timeout time.Duration) iter.Seq[window.Event] {
	return func(yield func(window.Event) bool) {
		f.mu.Lock()
		f.polls++
		empty := len(f.queue) == 0
		f.mu.Unlock()
		switch {
		case !empty || timeout == 0:
		case timeout < 0:
			<-f.wake
		default:
			select {
			case <-f.wake:
			case <-time.After(timeout):
			}
		}
		f.mu.Lock()
		evs := f.queue
		f.queue = nil
		f.mu.Unlock()
		for _, e := range evs {
			if !yield(e) {
				return
			}
		}
	}
}

// fakeAdapter records what Access asks of the platform adapter.
type fakeAdapter struct {
	mu      sync.Mutex
	active  bool
	updates map[uint32]int
	removed []uint32
	closes  int
}

func (f *fakeAdapter) Active() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *fakeAdapter) Update(win uint32, t *a11y.Tree) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updates == nil {
		f.updates = map[uint32]int{}
	}
	f.updates[win]++
}

func (f *fakeAdapter) Remove(win uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, win)
}

func (f *fakeAdapter) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closes++
}

func (f *fakeAdapter) count(win uint32) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.updates[win]
}

func (f *fakeAdapter) closed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closes
}

// useAdapter makes openAdapter call open for the rest of the test.
func useAdapter(t *testing.T, open func(ctx context.Context, o *a11y.Options) (accessAdapter, error)) {
	old, atOnce := openAdapter, accessOpensAtOnce
	openAdapter = open
	// In the background on every system, unless the test says otherwise.
	accessOpensAtOnce = false
	t.Cleanup(func() { openAdapter, accessOpensAtOnce = old, atOnce })
}

// fixedAdapter makes openAdapter return ad at once and records the
// options it was given.
func fixedAdapter(t *testing.T, ad *fakeAdapter) *a11y.Options {
	var got a11y.Options
	useAdapter(t, func(_ context.Context, o *a11y.Options) (accessAdapter, error) {
		got = *o
		return ad, nil
	})
	return &got
}

type stepEvent struct{}

func (stepEvent) Target() *window.Window { return nil }

func TestStepEventDoesNotPaint(t *testing.T) {
	r, host := newTestRoot(t, 200, 100, NewButton("OK", nil))
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	n := host.presents
	var seen []window.Event
	r.OnEvent = func(e window.Event) { seen = append(seen, e) }
	for _, ev := range []window.Event{stepEvent{}, wakeEvent{}, window.KeyEvent{Key: window.KeyTab, Pressed: true}} {
		if err := r.Step(ev); err != nil {
			t.Fatal(err)
		}
	}
	if host.presents != n {
		t.Errorf("Step(ev) painted: %d presents, want %d", host.presents, n)
	}
	if len(seen) != 1 || seen[0] != (stepEvent{}) {
		t.Errorf("OnEvent saw %v, want only stepEvent (the wake-up is the loop's)", seen)
	}
	// Tab moved focus, so the frame paints once, then nothing is left.
	r.Step(nil)
	if host.presents != n+1 {
		t.Errorf("Step(nil) after Tab: %d presents, want %d", host.presents, n+1)
	}
	r.Step(nil)
	if host.presents != n+1 {
		t.Errorf("Step(nil) with no work painted")
	}
}

func TestStepFrameError(t *testing.T) {
	r, host := newTestRoot(t, 100, 50, NewLabel("x"))
	fh := &failHost{testHost: host}
	r.host = fh
	r.Invalidate()
	if err := r.Step(nil); !errors.Is(err, errPresent) {
		t.Errorf("Step(nil) = %v, want the Present error", err)
	}
}

var errPresent = errors.New("present failed")

type failHost struct{ *testHost }

func (h *failHost) Present() error { return errPresent }

// TestStepOtherWindow uses a Root on a bare window.Window that is never
// drawn: Step(ev) must ignore events for other windows, and must not
// close its window when OnClose says no.
func TestStepOtherWindow(t *testing.T) {
	mine, other := &window.Window{}, &window.Window{}
	r := NewRoot(mine, testTheme(t, Light))
	var seen []window.Event
	r.OnEvent = func(e window.Event) { seen = append(seen, e) }
	asked := 0
	r.OnClose = func() bool { asked++; return false }
	r.Step(window.CloseEvent{Window: other})
	r.Step(window.FileDialogEvent{Window: other, ID: 1})
	if asked != 0 || len(seen) != 0 {
		t.Errorf("events for another window reached the root (OnClose %d, OnEvent %v)", asked, seen)
	}
	r.Step(window.CloseEvent{Window: mine})
	if asked != 1 || mine.Closed() {
		t.Errorf("close request: OnClose asked %d times, closed %v; want 1, false", asked, mine.Closed())
	}
	r.Step(window.FileDialogEvent{Window: mine, ID: 1})
	if len(seen) != 1 {
		t.Errorf("own window's event: OnEvent saw %v", seen)
	}
}

func TestStepAccess(t *testing.T) {
	ad := &fakeAdapter{active: true}
	o := fixedAdapter(t, ad)
	app := newFakeApp()
	clicked := 0
	r, _ := newTestRoot(t, 200, 100, NewButton("OK", func() { clicked++ }))
	acc, err := openAccess(context.Background(), app.Post, &AccessOptions{AppName: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	defer acc.Close()
	if o.AppName != "Notes" || o.OnRequest == nil || o.OnActive == nil || o.Native == nil {
		t.Errorf("adapter options %+v", o)
	}
	acc.Add(r)
	acc.Add(r) // harmless
	win := r.accessWin
	if len(acc.byWin) != 1 || win == 0 {
		t.Fatalf("Add twice: %d roots, window %d", len(acc.byWin), win)
	}

	r.Step(nil)
	if ad.count(win) != 1 {
		t.Fatalf("first frame sent %d trees, want 1", ad.count(win))
	}
	r.Step(nil)
	if ad.count(win) != 1 {
		t.Errorf("Step(nil) with no change sent a tree")
	}

	// A request from the adapter goes through the app's queue to Step.
	b := find(r.AccessTree(""), a11y.RoleButton, "OK")
	o.OnRequest(a11y.Request{Window: win + 1, Node: b.ID, Kind: a11y.DoAction, Action: a11y.Click})
	o.OnRequest(a11y.Request{Window: win, Node: b.ID, Kind: a11y.DoAction, Action: a11y.Click})
	for ev := range app.PollTimeout(0) {
		r.Step(ev)
	}
	if clicked != 1 {
		t.Errorf("clicked %d times, want 1 (the other window's request is not ours)", clicked)
	}
	// A request from another Access is not ours either.
	r.Step(accessRequest{&Access{}, a11y.Request{Window: win, Node: b.ID, Kind: a11y.DoAction, Action: a11y.Click}})
	if clicked != 1 {
		t.Errorf("another Access's request clicked")
	}

	// A new listener: the whole tree again, even unchanged.
	r.Step(nil)
	n := ad.count(win)
	o.OnActive(true)
	for ev := range app.PollTimeout(0) {
		r.Step(ev)
	}
	r.Step(nil)
	if ad.count(win) != n+1 {
		t.Errorf("after OnActive: %d trees, want %d", ad.count(win), n+1)
	}

	// Nobody listening: nothing sent.
	ad.mu.Lock()
	ad.active = false
	ad.mu.Unlock()
	r.Invalidate()
	r.Step(nil)
	if ad.count(win) != n+1 {
		t.Errorf("sent a tree while inactive")
	}

	acc.Close()
	acc.Close()
	if ad.closed() != 1 || r.acc != nil || len(ad.removed) != 1 {
		t.Errorf("after Close twice: %d closes, root acc %v, removed %v", ad.closed(), r.acc, ad.removed)
	}
	acc.Add(r)
	if r.acc != nil {
		t.Error("Add after Close added the root")
	}
}

func TestAccessMove(t *testing.T) {
	fixedAdapter(t, &fakeAdapter{})
	app := newFakeApp()
	a1, _ := openAccess(context.Background(), app.Post, nil)
	a2, _ := openAccess(context.Background(), app.Post, nil)
	defer a1.Close()
	defer a2.Close()
	r, _ := newTestRoot(t, 50, 50, NewLabel("x"))
	a1.Add(r)
	a2.Add(r)
	if r.acc != a2 || len(a1.byWin) != 0 || len(a2.byWin) != 1 {
		t.Errorf("root not moved: acc %p (a1 %p, a2 %p), %d and %d roots", r.acc, a1, a2, len(a1.byWin), len(a2.byWin))
	}
}

func TestOpenAccessError(t *testing.T) {
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return nil, a11y.ErrUnsupported })
	acc, err := openAccess(context.Background(), newFakeApp().Post, nil)
	if acc != nil || !errors.Is(err, a11y.ErrUnsupported) {
		t.Errorf("openAccess = %v, %v; want nil, ErrUnsupported", acc, err)
	}
}

func TestStartAccessNoService(t *testing.T) {
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return nil, a11y.ErrUnsupported })
	acc := startAccess(context.Background(), newFakeApp().Post, nil)
	<-acc.done
	if !errors.Is(acc.Err(), a11y.ErrUnsupported) {
		t.Errorf("Err = %v, want ErrUnsupported", acc.Err())
	}
	r, host := newTestRoot(t, 50, 50, NewLabel("x"))
	acc.Add(r)
	if err := r.Step(nil); err != nil || host.presents == 0 {
		t.Errorf("Step(nil) without an adapter: %v, %d presents", err, host.presents)
	}
	acc.Close()
	acc.Close()
}

// TestStartAccessCloseWhileOpening checks that Close cancels an opening
// under way and waits for it, and that an adapter opened just before
// Close is closed, not leaked.
func TestStartAccessCloseWhileOpening(t *testing.T) {
	started := make(chan struct{})
	useAdapter(t, func(ctx context.Context, _ *a11y.Options) (accessAdapter, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	acc := startAccess(context.Background(), newFakeApp().Post, nil)
	<-started
	acc.Close()
	if !errors.Is(acc.Err(), context.Canceled) {
		t.Errorf("Err after Close = %v, want context.Canceled", acc.Err())
	}

	ad := &fakeAdapter{}
	fixedAdapter(t, ad)
	app := newFakeApp()
	acc = startAccess(context.Background(), app.Post, nil)
	<-acc.done // opened, not attached: no Step(nil) ran
	acc.Close()
	if ad.closed() != 1 {
		t.Errorf("pending adapter closed %d times, want 1", ad.closed())
	}
}

func TestStartAccessAttach(t *testing.T) {
	ad := &fakeAdapter{active: true}
	fixedAdapter(t, ad)
	app := newFakeApp()
	acc := startAccess(context.Background(), app.Post, nil)
	defer acc.Close()
	r, _ := newTestRoot(t, 50, 50, NewLabel("x"))
	acc.Add(r)
	// The ready event wakes the loop; Step(nil) attaches and sends.
	for ev := range app.PollTimeout(-1) {
		if _, ok := ev.(accessReady); !ok {
			t.Errorf("unexpected event %T", ev)
		}
		r.Step(ev)
	}
	r.Step(nil)
	if ad.count(r.accessWin) != 1 {
		t.Errorf("%d trees after attaching, want 1", ad.count(r.accessWin))
	}
}

func TestRunWithCancelled(t *testing.T) {
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) {
		t.Error("opened an adapter for a cancelled run")
		return nil, a11y.ErrUnsupported
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, _ := newTestRoot(t, 50, 50, NewLabel("x"))
	if err := runLoop(ctx, newFakeApp(), nil, []*Root{r}); !errors.Is(err, context.Canceled) {
		t.Errorf("runLoop = %v, want context.Canceled", err)
	}
}

// TestRunWithCancel cancels a run that sleeps in poll with nothing to
// do: the AfterFunc wake-up must end it promptly, the Access it started
// must be closed, and no goroutine may be left.
func TestRunWithCancel(t *testing.T) {
	ad := &fakeAdapter{active: true}
	fixedAdapter(t, ad)
	app := newFakeApp()
	r, host := newTestRoot(t, 50, 50, NewLabel("x"))
	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	ticks := 0
	opt := &RunOptions{OnTick: func() {
		ticks++
		if p := host.presents; ticks == 1 && p != 0 {
			t.Errorf("OnTick ran after a frame (%d presents)", p)
		}
		if ticks == 1 {
			time.AfterFunc(50*time.Millisecond, cancel)
		}
	}}
	err := runLoop(ctx, app, opt, []*Root{r})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runLoop = %v, want context.Canceled", err)
	}
	if ad.closed() != 1 || r.acc != nil {
		t.Errorf("own Access not closed: %d closes, root acc %v", ad.closed(), r.acc)
	}
	if ad.count(1) == 0 {
		t.Error("no tree sent during the run")
	}
	for runtime.NumGoroutine() > base { // a leak hangs until go test's -timeout
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunWithOwnAccess(t *testing.T) {
	ad := &fakeAdapter{active: true}
	fixedAdapter(t, ad)
	app := newFakeApp()
	acc, err := openAccess(context.Background(), app.Post, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer acc.Close()
	r, _ := newTestRoot(t, 50, 50, NewLabel("x"))
	for range 2 { // a second run on the same roots and Access
		app.Post(wakeEvent{}) // so the poll returns and OnTick stops the run
		opt := &RunOptions{Access: acc, OnTick: app.stop}
		if err := runLoop(context.Background(), app, opt, []*Root{r}); err != nil {
			t.Fatal(err)
		}
		if r.acc != acc || len(acc.byWin) != 1 || ad.closed() != 0 {
			t.Errorf("after run: acc %p want %p, %d roots, %d closes", r.acc, acc, len(acc.byWin), ad.closed())
		}
		app.mu.Lock()
		app.running = true
		app.mu.Unlock()
	}
}

// firstPoll records what had happened when the loop first asked for events.
type firstPoll struct {
	*fakeApp
	first func()
}

func (f *firstPoll) PollTimeout(timeout time.Duration) iter.Seq[window.Event] {
	if f.first != nil {
		f.first()
		f.first = nil
	}
	return f.fakeApp.PollTimeout(timeout)
}

// Where the adapter opens at once (Windows) and someone listens, the first
// tree is sent before the first Poll: a screen reader asks for it there
// (#317). With nobody listening nothing is drawn early.
func TestRunSendsTreeBeforeFirstPoll(t *testing.T) {
	for _, listening := range []bool{true, false} {
		ad := &fakeAdapter{active: listening}
		fixedAdapter(t, ad)
		accessOpensAtOnce = true
		app := &firstPoll{fakeApp: newFakeApp()}
		r, host := newTestRoot(t, 50, 50, NewLabel("x"))
		trees, frames := -1, -1
		app.first = func() { trees, frames = ad.count(1), host.presents }
		app.Post(wakeEvent{}) // so the poll returns and OnTick stops the run
		if err := runLoop(context.Background(), app, &RunOptions{OnTick: app.stop}, []*Root{r}); err != nil {
			t.Fatal(err)
		}
		want := 0
		if listening {
			want = 1
		}
		if trees != want || frames != want {
			t.Errorf("listening %v: %d trees and %d frames before the first Poll, want %d of each", listening, trees, frames, want)
		}
	}
}

// A window that a first frame opens gets its own frame and tree before the
// first Poll too (#317).
func TestRunSendsTreeOfWindowOpenedByFirstFrame(t *testing.T) {
	a := appWinTestApp(t, testTheme(t, Light), false)
	one, err := a.OpenWindow(window.Options{}, func(*Root) Widget { return NewLabel("one") })
	if err != nil {
		t.Fatal(err)
	}
	ad := &fakeAdapter{active: true}
	fixedAdapter(t, ad)
	accessOpensAtOnce = true
	var two *Root
	one.Post(func() {
		two, err = a.OpenWindow(window.Options{}, func(*Root) Widget { return NewLabel("two") })
	})
	app := &firstPoll{fakeApp: newFakeApp()}
	trees, frames := -1, -1
	app.first = func() {
		if two != nil {
			trees, frames = ad.count(2), two.host.(*testHost).presents
		}
	}
	app.Post(wakeEvent{})
	if err := runSet(context.Background(), app, &RunOptions{OnTick: app.stop}, a.set); err != nil {
		t.Fatal(err)
	}
	if two == nil || trees != 1 || frames != 1 {
		t.Errorf("before the first Poll: %d trees and %d frames of the second window, want 1 of each", trees, frames)
	}
}

func TestRunWithNoAccess(t *testing.T) {
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) {
		t.Error("NoAccess opened an adapter")
		return nil, a11y.ErrUnsupported
	})
	app := newFakeApp()
	r, _ := newTestRoot(t, 50, 50, NewLabel("x"))
	opt := &RunOptions{NoAccess: true, OnTick: app.stop}
	app.err = errors.New("display gone")
	if err := runLoop(context.Background(), app, opt, []*Root{r}); err != app.err {
		t.Errorf("runLoop = %v, want the app's error", err)
	}
	if r.acc != nil {
		t.Error("root joined an Access with NoAccess")
	}
}

func TestRunWithFrameError(t *testing.T) {
	r, host := newTestRoot(t, 50, 50, NewLabel("x"))
	r.host = &failHost{testHost: host}
	r.Invalidate()
	err := runLoop(context.Background(), newFakeApp(), &RunOptions{NoAccess: true}, []*Root{r})
	if !errors.Is(err, errPresent) {
		t.Errorf("runLoop = %v, want the Present error", err)
	}
}

// TestHandleDropsInternalEvents checks that radui's own events never
// reach OnEvent, also when an app's loop calls Handle instead of Step.
func TestHandleDropsInternalEvents(t *testing.T) {
	r, _ := newTestRoot(t, 100, 50, NewLabel("x"))
	var seen []window.Event
	r.OnEvent = func(e window.Event) { seen = append(seen, e) }
	acc := &Access{}
	for _, ev := range []window.Event{
		wakeEvent{},
		accessReady{acc},
		accessRefresh{acc},
		accessRequest{acc, a11y.Request{Window: 1, Node: 1, Kind: a11y.DoAction, Action: a11y.Click}},
		stepEvent{},
	} {
		r.Handle(ev)
	}
	if len(seen) != 1 || seen[0] != (stepEvent{}) {
		t.Errorf("OnEvent saw %v, want only stepEvent", seen)
	}
}

// TestNilAccess checks that the nil *Access OpenAccess returns on
// failure can be used: Add, Close and Err do nothing.
func TestNilAccess(t *testing.T) {
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return nil, a11y.ErrUnsupported })
	acc, err := openAccess(context.Background(), newFakeApp().Post, nil)
	if acc != nil || err == nil {
		t.Fatalf("openAccess = %v, %v; want nil and an error", acc, err)
	}
	r, _ := newTestRoot(t, 50, 50, NewLabel("x"))
	acc.Add(r)
	if r.acc != nil {
		t.Error("nil Access added the root")
	}
	if err := acc.Err(); err != nil {
		t.Errorf("nil Access Err = %v, want nil", err)
	}
	acc.Close()
	acc.Close()
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
}

// TestStepNonWindowHost checks Step on a root whose host is not a
// *window.Window: it cannot tell windows apart, so events with a window
// go to Handle, and a close request asks no OnClose and closes nothing.
func TestStepNonWindowHost(t *testing.T) {
	r, _ := newTestRoot(t, 100, 50, NewLabel("x"))
	var seen []window.Event
	r.OnEvent = func(e window.Event) { seen = append(seen, e) }
	asked := 0
	r.OnClose = func() bool { asked++; return true }
	a, b := &window.Window{}, &window.Window{}
	r.Step(window.FileDialogEvent{Window: a, ID: 1})
	r.Step(window.FileDialogEvent{Window: b, ID: 2})
	if len(seen) != 2 {
		t.Errorf("OnEvent saw %v, want both windows' events", seen)
	}
	r.Step(window.CloseEvent{Window: a})
	if asked != 0 || a.Closed() {
		t.Errorf("close request: OnClose asked %d times, closed %v; want 0, false", asked, a.Closed())
	}
	if len(seen) != 2 {
		t.Errorf("close request reached OnEvent: %v", seen)
	}
}
