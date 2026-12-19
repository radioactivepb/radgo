package a11y

// The Windows adapter (UIA_DESIGN.md sections 3.3, 6.2, 7, 8.3, 8.4 and
// 9): window records, the root and element caches, Update, Remove and
// Close, the request queue, the adapter thread that raises events and
// disconnects providers, and the window-procedure hook's side. No build
// tag: Open on Windows (uia_open_windows.go) wraps it, and the tests
// drive it on every platform through the fake UIA.
//
// Locks, outermost first: rootsMu, then an adapter's mu, then liveMu
// (the leaf). No code holds rootsMu and mu together; each is held only
// for map work, atomic reference counting and creating objects, and
// never across a call out of Go (callOut) or a call to app code.
//
// Threads. Update, Remove, Close and Active run on the app's goroutine.
// Provider methods run on whatever thread UIA calls them (free-threaded,
// section 9.2) and read the window's snapshot without a lock. The hook
// runs on the window's UI thread. Every UiaRaise... and
// UiaDisconnectProvider call, and the release of every reference a cache
// gives up, runs on the adapter thread (adapterThread). OnRequest and
// OnActive run on the callback goroutine (deliver), one at a time, under
// deliverMu.

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// Process-wide state: the root of each window that UIA asked for or an
// adapter serves, and the open adapters. roots owns one reference on
// each root. The hook (one per process, set at the first Open) reads it.
var (
	rootsMu      sync.Mutex
	roots        = map[uintptr]*comObject{}
	openAdapters []*uiaAdapter
)

// uiaNode is the impl of a provider object: an element's window record
// and node ID, or a root, whose record is bound by Update and is nil
// while the root is pending (UIA asked before any tree came).
type uiaNode struct {
	rec  atomic.Pointer[uiaWin]
	id   uint64
	root bool
}

// uiaWin is a window record (section 8.4): one per win an adapter has a
// tree for, replaced (never reused) after Remove.
type uiaWin struct {
	ad      *uiaAdapter
	win     uint32
	hwnd    uintptr
	removed atomic.Bool // set by Remove and Close; never cleared
	snap    atomic.Pointer[uiaSnap]

	// Under ad.mu. root holds a reference of its own; elems owns one
	// reference per element and is nil once the record is retired.
	root  *comObject
	elems map[elemKey]*comObject
}

// uiaQueued is one item for the callback goroutine: a request, or an
// OnActive call when active is non-zero.
type uiaQueued struct {
	rec    *uiaWin
	r      Request
	active int8 // 1: OnActive(true)
}

// maxQueuedRequests bounds the request queue; a full queue answers
// UIA_E_TIMEOUT instead of blocking a UIA thread (section 6.2).
const maxQueuedRequests = 256

// maxEventsPerUpdate bounds the events one Update raises (section 7).
const maxEventsPerUpdate = 256

type uiaAdapter struct {
	o      Options
	forced bool
	closed atomic.Bool
	asked  atomic.Bool

	mu   sync.Mutex // guards wins and every record's root and elems
	wins map[uint32]*uiaWin

	reqs      chan uiaQueued
	stop      chan struct{} // closed by Close: the callback goroutine ends
	deliverMu sync.Mutex

	jobsMu   sync.Mutex
	jobs     []func() bool // run in order on the adapter thread; true ends it
	jobReady chan struct{}
	done     chan struct{} // closed when the adapter thread has ended
}

// adapterThreadInit and adapterThreadExit, if set, run on the adapter
// thread's locked OS thread at its start and end (Windows: COM in the
// multithreaded apartment, section 9.3). adapterThreadExit runs only
// when adapterThreadInit reported success, so COM's counts balance.
var (
	adapterThreadInit func() bool
	adapterThreadExit func()
)

// newUIAAdapter starts an adapter on the system in outside and registers
// it with the hook. The caller has checked opt.Native.
func newUIAAdapter(opt *Options) *uiaAdapter {
	ad := &uiaAdapter{
		o:        resolve(opt),
		forced:   forcedActive(),
		wins:     map[uint32]*uiaWin{},
		reqs:     make(chan uiaQueued, maxQueuedRequests),
		stop:     make(chan struct{}),
		jobReady: make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	go ad.deliver()
	go ad.adapterThread()
	rootsMu.Lock()
	openAdapters = append(openAdapters, ad)
	rootsMu.Unlock()
	return ad
}

// Active reports whether a UIA client asked for a window's root since
// Open, a client listens for events, or RADUI_A11Y forces it.
func (ad *uiaAdapter) Active() bool {
	if ad.forced || ad.asked.Load() {
		return true
	}
	return listening()
}

// listening is UiaClientsAreListening, through callOut.
func listening() bool {
	return callOut("UiaClientsAreListening", func(s uiaOS) bool { return s.clientsAreListening() })
}

// setAsked marks the adapter active because a client asked for a root,
// and queues OnActive(true) the first time.
func (ad *uiaAdapter) setAsked() {
	if ad.asked.Swap(true) || ad.forced || ad.o.OnActive == nil || ad.closed.Load() {
		return
	}
	select {
	case ad.reqs <- uiaQueued{active: 1}:
	default:
		// The queue is full of requests; the app is busy and will see
		// Active() true at its next check anyway.
	}
}

// deliver is the callback goroutine. The flags are checked under
// deliverMu, which Close and Remove take after setting them, so no
// callback starts after they return.
func (ad *uiaAdapter) deliver() {
	for {
		select {
		case <-ad.stop:
			return
		case q := <-ad.reqs:
			ad.deliverMu.Lock()
			if !ad.closed.Load() && (q.rec == nil || !q.rec.removed.Load()) {
				if q.active != 0 {
					if ad.o.OnActive != nil {
						ad.o.OnActive(true)
					}
				} else if ad.o.OnRequest != nil {
					ad.o.OnRequest(q.r)
				}
			}
			ad.deliverMu.Unlock()
		}
	}
}

// post queues a job for the adapter thread. It never blocks.
func (ad *uiaAdapter) post(f func() bool) {
	ad.jobsMu.Lock()
	ad.jobs = append(ad.jobs, f)
	ad.jobsMu.Unlock()
	select {
	case ad.jobReady <- struct{}{}:
	default:
	}
}

// adapterThread runs the jobs posted by Update, Remove, Close and the
// hook, one at a time, on one locked OS thread, with no lock held.
func (ad *uiaAdapter) adapterThread() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(ad.done)
	if adapterThreadInit != nil && adapterThreadInit() && adapterThreadExit != nil {
		defer adapterThreadExit()
	}
	for range ad.jobReady {
		for {
			ad.jobsMu.Lock()
			if len(ad.jobs) == 0 {
				ad.jobsMu.Unlock()
				break
			}
			f := ad.jobs[0]
			ad.jobs[0] = nil
			ad.jobs = ad.jobs[1:]
			ad.jobsMu.Unlock()
			if f() {
				return
			}
		}
	}
}

// bindRoot finds or makes the root of hwnd in roots and returns it with
// a reference for the caller.
func bindRoot(hwnd uintptr) *comObject {
	rootsMu.Lock()
	defer rootsMu.Unlock()
	r := roots[hwnd]
	if r == nil {
		r = newRoot(elemKey{hwnd: hwnd, role: RoleWindow}, &uiaNode{root: true})
		if r == nil {
			return nil
		}
		roots[hwnd] = r
	}
	if !r.addRef() {
		return nil
	}
	return r
}

// Update replaces window win's tree. Events for the differences are
// raised on the adapter thread while a UIA client listens; elements of
// nodes that are gone are disconnected there.
func (ad *uiaAdapter) Update(win uint32, t *Tree) {
	if t == nil || ad.closed.Load() {
		return
	}
	hwnd := uintptr(0)
	if ad.o.Native != nil {
		hwnd = ad.o.Native(win)
	}
	if hwnd == 0 {
		return // no window to serve it on
	}
	listen := listening()
	snap := newSnap(t)
	r := bindRoot(hwnd)
	if r == nil {
		return // out of memory
	}

	var (
		drop    []*comObject // references to release
		gone    []*comObject // elements to retire, then release
		oldRecs []*uiaWin    // records replaced because the HWND changed
		evs     []uiaEv
	)
	ad.mu.Lock()
	if ad.closed.Load() {
		ad.mu.Unlock()
		r.release()
		return
	}
	rec := ad.wins[win]
	if rec != nil && rec.hwnd != hwnd {
		rec.removed.Store(true)
		delete(ad.wins, win)
		oldRecs = append(oldRecs, rec)
		rec = nil
	}
	first := rec == nil
	if first {
		rec = &uiaWin{ad: ad, win: win, hwnd: hwnd, root: r, elems: map[elemKey]*comObject{}}
		ad.wins[win] = rec
	} else if rec.root != r {
		// The window's root was destroyed and made again: rebind.
		drop = append(drop, rec.root)
		rec.root = r
		first = true
	} else {
		drop = append(drop, r) // the record already holds one
	}
	r.impl.(*uiaNode).rec.Store(rec)
	old := rec.snap.Swap(snap)
	for k, o := range rec.elems {
		if n := snap.node(k.id); n == nil || n.Role != k.role || k.id == t.Root { // the root is never an element
			delete(rec.elems, k)
			gone = append(gone, o)
		}
	}
	if listen {
		evs = ad.events(rec, old, snap, first)
	}
	ad.mu.Unlock()

	var oldElems, oldRoots [][]*comObject
	for _, w := range oldRecs {
		e, rr := ad.detach(w)
		oldElems, oldRoots = append(oldElems, e), append(oldRoots, rr)
	}
	ad.post(func() bool {
		raiseAll(evs)
		retireAll(gone)
		for k := range oldElems {
			retireWindow(oldElems[k], oldRoots[k])
		}
		for _, o := range drop {
			o.release()
		}
		return false
	})
}

// announceActivity is the activity ID of Adapter.Announce's
// notifications: a newer one replaces an older one not yet read.
const announceActivity = "radui.announce"

// Announce raises a notification (UiaRaiseNotificationEvent, kind
// ActionCompleted) with text on window win's root element, on the
// adapter thread: Polite as MostRecent, Assertive as
// ImportantMostRecent. Nothing happens for empty text, while no client
// listens, for a window that is not known, or where the system has no
// notifications (before Windows 10 1709).
func (ad *uiaAdapter) Announce(win uint32, text string, p Politeness) {
	text = announceText(text)
	if text == "" || ad.closed.Load() || !listening() {
		return
	}
	ad.mu.Lock()
	var r *comObject
	if rec := ad.wins[win]; rec != nil && rec.root != nil && rec.root.addRef() {
		r = rec.root
	}
	ad.mu.Unlock()
	if r == nil {
		return
	}
	proc := int32(notificationProcessingMostRecent)
	if p == Assertive {
		proc = notificationProcessingImportantMostRecent
	}
	ad.post(func() bool {
		raiseNotificationAs(r, text, notificationKindActionCompleted, proc, announceActivity)
		r.release()
		return false
	})
}

// detach takes record w out of service: its elements and its root
// (with the record's reference, and the map's when roots still holds
// it) are returned for the adapter thread to retire and release. The
// caller has set w.removed and holds no lock.
func (ad *uiaAdapter) detach(w *uiaWin) (elems []*comObject, rootRefs []*comObject) {
	ad.mu.Lock()
	for _, o := range w.elems {
		elems = append(elems, o)
	}
	w.elems = nil
	r := w.root
	w.root = nil
	ad.mu.Unlock()
	if r == nil {
		return elems, nil
	}
	rootRefs = append(rootRefs, r)
	rootsMu.Lock()
	if roots[w.hwnd] == r && r.impl.(*uiaNode).rec.Load() == w {
		delete(roots, w.hwnd)
		rootRefs = append(rootRefs, r) // the map's reference is ours now
	}
	rootsMu.Unlock()
	return elems, rootRefs
}

// Remove forgets window win (section 8.4). No OnRequest for it starts
// after Remove returns.
func (ad *uiaAdapter) Remove(win uint32) {
	ad.mu.Lock()
	w := ad.wins[win]
	delete(ad.wins, win)
	ad.mu.Unlock()
	if w == nil {
		return
	}
	w.removed.Store(true)
	elems, rr := ad.detach(w)
	// Wait for a callback that is running; the next one sees removed.
	ad.deliverMu.Lock()
	ad.deliverMu.Unlock()
	ad.post(func() bool {
		retireWindow(elems, rr)
		return false
	})
}

// retireWindow disconnects and marks dead a window's elements, then
// marks its root dead and drops the references given (section 8.4: the
// root stays live until its elements are disconnected).
func retireWindow(elems, rootRefs []*comObject) {
	retireAll(elems)
	for _, o := range rootRefs {
		o.markDead()
		o.release()
	}
}

// Close stops the adapter (section 8.4). It does not wait for UIA: the
// adapter thread retires the objects afterwards. No OnRequest or
// OnActive starts after Close returns. Only the first call does
// anything.
func (ad *uiaAdapter) Close() {
	if ad.closed.Swap(true) {
		return
	}
	rootsMu.Lock()
	if i := slices.Index(openAdapters, ad); i >= 0 {
		openAdapters = slices.Delete(openAdapters, i, i+1)
	}
	rootsMu.Unlock()
	ad.mu.Lock()
	ws := make([]*uiaWin, 0, len(ad.wins))
	for _, w := range ad.wins {
		ws = append(ws, w)
	}
	ad.wins = map[uint32]*uiaWin{}
	ad.mu.Unlock()
	type parts struct{ elems, roots []*comObject }
	var ps []parts
	for _, w := range ws {
		w.removed.Store(true)
		e, r := ad.detach(w)
		ps = append(ps, parts{e, r})
	}
	ad.deliverMu.Lock()
	close(ad.stop)
	ad.deliverMu.Unlock()
	ad.post(func() bool {
		for _, p := range ps {
			retireWindow(p.elems, p.roots)
		}
		return true // the adapter thread ends
	})
}

// retireAll disconnects each element, marks it dead and drops the
// cache's reference.
func retireAll(os []*comObject) {
	for _, o := range os {
		retire(o)
		o.release()
	}
}

// --- the hook's side (section 3.3) ---

// hookRoot is hookFuncs.root: the root of hwnd with a reference for the
// hook, made pending when the window has none yet; nil when no adapter
// is open (the hook is then in cleanup-only mode).
func hookRoot(hwnd uintptr) *comObject {
	rootsMu.Lock()
	n := len(openAdapters)
	rootsMu.Unlock()
	if n == 0 {
		return nil
	}
	return bindRoot(hwnd)
}

// hookAsked is hookFuncs.asked: every open adapter becomes active.
func hookAsked(uintptr) {
	rootsMu.Lock()
	ads := slices.Clone(openAdapters)
	rootsMu.Unlock()
	for _, ad := range ads {
		ad.setAsked()
	}
}

// hookDestroyed is hookFuncs.destroyed: the window's root leaves roots
// and is dead at once; its elements go to the adapter thread of the
// record it is bound to. The hook then calls
// UiaReturnRawElementProvider(hwnd, 0, 0, NULL).
func hookDestroyed(hwnd uintptr) {
	rootsMu.Lock()
	r := roots[hwnd]
	delete(roots, hwnd)
	rootsMu.Unlock()
	if r == nil {
		return
	}
	r.markDead()
	w := r.impl.(*uiaNode).rec.Load()
	if w == nil {
		r.release() // the map's reference; no call into UIA
		return
	}
	ad := w.ad
	ad.mu.Lock()
	var elems []*comObject
	for _, o := range w.elems {
		elems = append(elems, o)
	}
	if w.elems != nil {
		w.elems = map[elemKey]*comObject{}
	}
	ad.mu.Unlock()
	if len(elems) == 0 {
		r.release() // a release only: no call into UIA
		return
	}
	ad.post(func() bool {
		retireAll(elems) // under Wine these may fail: the root is dead (8.4)
		r.release()
		return false
	})
}

// uiaHookFuncs is what the process's hook calls.
var uiaHookFuncs = hookFuncs{root: hookRoot, asked: hookAsked, destroyed: hookDestroyed}

// --- lookups used by provider methods ---

// objFor returns the object of exposed node id of snapshot s in w (the
// root for the tree's root), made and cached if needed, with a new
// reference for the caller; nil when s has no such node or w is retired.
func (w *uiaWin) objFor(s *uiaSnap, id uint64) *comObject {
	w.ad.mu.Lock()
	defer w.ad.mu.Unlock()
	return w.ad.objLocked(w, s, id)
}
