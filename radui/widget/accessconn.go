package widget

import (
	"context"
	"runtime"
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/a11ycells"
	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
	"git.radon.win/radon/radgo/radui/window"
)

// Access connects the roots of one app to the platform's accessibility
// service. It owns an a11y.Adapter, gives each root a window number,
// answers a11y.Options.Native for macOS, posts the adapter's requests and
// activity changes to the app's queue as events that Root.Step and Run
// handle, and sends each root's tree when it changed and an assistive
// technology listens.
//
// Make one with OpenAccess or StartAccess, add roots with Add, and call
// Close when done; whoever made the Access closes it (RunWith does not
// close an Access it was given). When the accessibility bus goes away
// (a11y.Adapter.Done, Linux), no more trees are built or sent; Access
// does not reconnect, and Err stays nil. Use it on the UI goroutine, the one
// that polls the app; only Err may be called from any goroutine. The
// adapter's own callbacks never call into Access: they only post events.
//
// A nil *Access, which OpenAccess returns when it fails, is an Access
// without accessibility: Add and Close do nothing and Err returns nil.
type Access struct {
	post func(window.Event)

	mu      sync.Mutex
	pending accessAdapter // opened in the background, not attached yet
	err     error         // why the adapter could not be opened
	closed  bool
	cancel  context.CancelFunc
	done    chan struct{} // closed when the opening has finished

	// UI goroutine only.
	ad      accessAdapter // attached adapter, or nil
	byWin   map[uint32]*Root
	nextWin uint32
}

// AccessOptions configures OpenAccess and StartAccess. A nil
// *AccessOptions means the defaults. The callbacks of a11y.Options
// belong to Access, so they are not here.
type AccessOptions struct {
	// AppName names the app to assistive technologies. Empty means the
	// base name of os.Args[0].
	AppName string
	// Toolkit and Version are as in a11y.Options; empty means the
	// defaults given there.
	Toolkit, Version string
}

// accessAdapter is what Access uses of *a11y.Adapter; tests replace it.
type accessAdapter interface {
	Active() bool
	Update(win uint32, t *a11y.Tree)
	Remove(win uint32)
	Close()
}

// openAdapter opens the platform adapter; tests replace it.
var openAdapter = func(ctx context.Context, o *a11y.Options) (accessAdapter, error) {
	ad, err := a11y.Open(ctx, o)
	if err != nil {
		return nil, err
	}
	return ad, nil
}

// OpenAccess opens the accessibility adapter for app and waits until it
// is ready. ctx bounds the opening only; the Access lives until Close.
// On failure the result is nil, with a11y.Open's error: one wrapping
// a11y.ErrUnsupported where no service runs, or one wrapping ctx.Err()
// when ctx was done first. The nil Access may still be used (see
// Access), but as RunOptions.Access it means "start one"; set
// RunOptions.NoAccess to run without.
//
// Call it on the UI goroutine. It blocks that goroutine while the
// desktop starts its accessibility service, which can take seconds, so
// give ctx a deadline (a couple of seconds), or use StartAccess, which
// does not wait.
func OpenAccess(ctx context.Context, app *window.App, opt *AccessOptions) (*Access, error) {
	return openAccess(ctx, app.Post, opt)
}

func openAccess(ctx context.Context, post func(window.Event), opt *AccessOptions) (*Access, error) {
	a := newAccess(post)
	ad, err := openAdapter(ctx, a.adapterOptions(opt))
	close(a.done)
	if err != nil {
		return nil, err
	}
	a.ad = ad
	return a, nil
}

// StartAccess is OpenAccess in the background: it returns at once, and
// the adapter is attached when it is ready, at the next Root.Step(nil)
// (Run uses this, so the first frame never waits for the bus). ctx
// bounds the opening only, and Close cancels an opening still under
// way. A failed opening leaves the Access without an adapter (no
// accessibility; Add and Close still work) and is reported by Err.
// Call it on the UI goroutine.
//
// On Windows, where opening does not wait, the adapter is open when
// StartAccess returns. A loop of the app's own should then call Step(nil)
// for each new window's Root before the next Poll, as Run does while a
// screen reader listens: Windows asks a window for its accessibility tree
// as soon as it takes messages, and Narrator does not read a focused text
// field whose tree came later.
func StartAccess(ctx context.Context, app *window.App, opt *AccessOptions) *Access {
	return startAccess(ctx, app.Post, opt)
}

func startAccess(ctx context.Context, post func(window.Event), opt *AccessOptions) *Access {
	a := newAccess(post)
	o := a.adapterOptions(opt)
	ctx, a.cancel = context.WithCancel(ctx)
	open := func() {
		defer close(a.done)
		defer a.cancel()
		ad, err := openAdapter(ctx, o)
		a.mu.Lock()
		if err != nil {
			a.err = err
		} else {
			a.pending = ad // Close, waiting on done, closes it if closed
		}
		a.mu.Unlock()
		if err == nil {
			post(accessReady{a}) // wake the loop to attach it
		}
	}
	if accessOpensAtOnce {
		open()
	} else {
		go open()
	}
	return a
}

// accessOpensAtOnce is true where opening the adapter does not block, and
// where the first tree has to be there before the window takes messages
// (#317): on Windows. Tests change it.
var accessOpensAtOnce = runtime.GOOS == "windows"

func newAccess(post func(window.Event)) *Access {
	return &Access{post: post, done: make(chan struct{}), byWin: map[uint32]*Root{}}
}

// adapterOptions builds the adapter's options: the caller's names, and
// callbacks that only post to the app's queue.
func (a *Access) adapterOptions(opt *AccessOptions) *a11y.Options {
	o := &a11y.Options{
		OnRequest: func(r a11y.Request) { a.post(accessRequest{a, r}) },
		OnActive:  func(bool) { a.post(accessRefresh{a}) },
		// Native is called by the macOS and Windows adapters from
		// Update (macOS also from Remove and Close), which Access calls
		// on the UI goroutine, so byWin needs no lock.
		Native: func(win uint32) uintptr {
			if r := a.byWin[win]; r != nil {
				if w, ok := r.host.(*window.Window); ok && !w.Closed() {
					return w.Native()
				}
			}
			return 0
		},
	}
	if opt != nil {
		o.AppName, o.Toolkit, o.Version = opt.AppName, opt.Toolkit, opt.Version
	}
	return o
}

// Err reports why the adapter could not be opened: nil while opening or
// once open, else a11y.Open's error. When Close stopped an opening
// still under way, that error wraps context.Canceled. On a nil *Access
// it returns nil (OpenAccess has already returned the error). Any
// goroutine may call it.
func (a *Access) Err() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

// Add makes r accessible. Adding a root that is already in a is
// harmless; a root in another Access moves to a. A root leaves its
// Access by itself when its window closes: at once when Root.Step
// closes it on a close request, else (the app closed the window
// itself) at the root's next Step(nil), which Run calls every turn.
// After Close, and on a nil *Access, Add does nothing. A Root without a
// window (NewDialogRoot) is not shown to assistive technologies itself;
// its dialog windows are.
func (a *Access) Add(r *Root) {
	if a == nil || a.isClosed() || r.acc == a {
		return
	}
	if r.acc != nil {
		r.acc.remove(r)
	}
	a.nextWin++
	r.acc, r.accessWin, r.accSent, r.accPopSent = a, a.nextWin, 0, nil
	a.byWin[r.accessWin] = r
}

// Close cancels an opening still under way and waits for it to stop,
// then removes every root and unregisters the application. Call it on
// the UI goroutine; calling it again, or on a nil *Access, does
// nothing.
func (a *Access) Close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	<-a.done
	a.mu.Lock()
	pending := a.pending
	a.pending = nil
	a.mu.Unlock()
	for _, r := range a.byWin {
		a.remove(r)
	}
	for _, ad := range []accessAdapter{a.ad, pending} {
		if ad != nil {
			ad.Close()
		}
	}
	a.ad = nil
}

func (a *Access) isClosed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

// listening reports whether the adapter is open and someone listens.
func (a *Access) listening() bool {
	ad := a.adapter()
	return ad != nil && ad.Active()
}

// adapter returns the attached adapter, attaching one opened in the
// background, or nil.
func (a *Access) adapter() accessAdapter {
	if a.ad == nil {
		a.mu.Lock()
		if !a.closed {
			a.ad, a.pending = a.pending, nil
		}
		a.mu.Unlock()
	}
	return a.ad
}

// remove takes r out of a, and its window out of the adapter.
func (a *Access) remove(r *Root) {
	if r.acc != a {
		return
	}
	if ad := a.ad; ad != nil {
		ad.Remove(r.accessWin)
	}
	delete(a.byWin, r.accessWin)
	r.acc, r.accessWin, r.accSent, r.accPopSent = nil, 0, 0, nil
	if r.accCells || r.accMore {
		r.accCells, r.accMore, r.accTree = false, false, nil
	}
}

// sync sends r's tree when it changed and someone listens, and takes r
// out when its window has closed.
func (a *Access) sync(r *Root) {
	w, _ := r.host.(*window.Window)
	if w != nil && w.Closed() {
		a.remove(r)
		return
	}
	said := r.announced
	r.announced = nil
	ad := a.adapter()
	if ad == nil || !ad.Active() || r.windowless() {
		// Nobody listens, or r has no window to show: announcements are
		// dropped. Its dialog windows' Roots join a on their own.
		return
	}
	var cells, more bool
	if a11ycells.Want != nil {
		cells, more = a11ycells.Want(ad)
	}
	if cells != r.accCells || more != r.accMore {
		// Build everything again, with or without them.
		r.accCells, r.accMore, r.accTree, r.accSent = cells, more, nil, 0
	}
	if s := r.accessStamp(); s != r.accSent {
		title := ""
		if w != nil {
			title = w.Title()
		}
		t := r.AccessTree(title)
		if a11ypopup.Set != nil && !slices.Equal(r.accPopups, r.accPopSent) {
			// Before the tree, which the adapter applies them with.
			a11ypopup.Set(ad, r.accessWin, r.accPopups)
			r.accPopSent = slices.Clone(r.accPopups)
		}
		ad.Update(r.accessWin, t)
		r.accSent = s
	}
	// After the tree, so that an announcement of what changed follows
	// the change.
	if an, ok := ad.(announcer); ok {
		for _, m := range said {
			an.Announce(r.accessWin, m.text, m.p)
		}
	}
}

// announcer is the part of *a11y.Adapter that Root.Announce uses. It is
// apart from accessAdapter so that adapters without it (tests') still
// serve.
type announcer interface {
	Announce(win uint32, text string, p a11y.Politeness)
}

// Events an Access posts to the app's queue from the adapter.
type (
	accessReady   struct{ a *Access }
	accessRefresh struct{ a *Access }
	accessRequest struct {
		a *Access
		r a11y.Request
	}
)

// Target returns nil: the event belongs to no window.
func (accessReady) Target() *window.Window { return nil }

// Target returns nil: the event belongs to no window.
func (accessRefresh) Target() *window.Window { return nil }

// Target returns nil: the event belongs to no window.
func (accessRequest) Target() *window.Window { return nil }
