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
// Provider methods run where UIA calls them: UseComThreading asks for the
// window's UI thread, an STA, but they rely on no thread and read the
// window's snapshot without a lock (section 9.2). The hook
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
	"time"

	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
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
	// popup is the top node a popup window's root serves (radgo #36),
	// 0 for every other object. It never changes: a popup window whose
	// top node changes gets a new root.
	popup uint64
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
	// popRoots holds one reference on the root of each popup window
	// the window's latest snapshot has (radgo #36).
	root     *comObject
	elems    map[elemKey]*comObject
	popRoots map[uintptr]*comObject
	zzActive bool
}

// screen is the coordinate map of node id's fragment: the window's, or
// for a node in a popup, the popup window's shifted by where the popup
// starts in the tree, so that the tree's coordinates map at the popup's
// own scale (a popup on another monitor than its window has another).
func (w *uiaWin) screen(s *uiaSnap, id uint64) screenMap {
	h := s.frag[id]
	if h == 0 {
		return screenOf(w.hwnd)
	}
	p := s.pops[h]
	m := screenOf(h)
	m.x -= p.x * m.scale
	m.y -= p.y * m.scale
	return m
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

	mu     sync.Mutex // guards wins, popups, gone, speech and every record's root, elems and popRoots
	wins   map[uint32]*uiaWin
	popups map[uint32][]a11ypopup.Popup // from a11ypopup.Set, for the next Update
	// gone holds, per window, popup windows destroyed while listed in
	// popups. A list from a11ypopup.Set for that window that still
	// names one is filtered; one that no longer does ends the entry, so
	// a later window that reuses the handle is served.
	gone map[uint32]map[uintptr]bool
	// speech is what the focused terminal printed and is not said yet;
	// speechAt is when speak is going to be called next, or zero.
	speech   termSpeech
	speechAt time.Time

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
		popups:   map[uint32][]a11ypopup.Popup{},
		reqs:     make(chan uiaQueued, maxQueuedRequests),
		stop:     make(chan struct{}),
		speech:   termSpeech{quiet: uiaOutputQuiet, most: uiaOutputMost}, // All queues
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
	switch zzV {
	case "nolisten":
		return true
	case "lazy":
		if !zzAsked.Load() {
			return false
		}
	}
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
	r, _ := bindWindowRoot(hwnd, false)
	return r
}

// bindWindowRoot is bindRoot for a top-level window when replace is
// set: a popup window's root left under a handle Windows reused is
// taken out of roots and returned in stale with the map's reference.
func bindWindowRoot(hwnd uintptr, replace bool) (r *comObject, stale []*comObject) {
	rootsMu.Lock()
	defer rootsMu.Unlock()
	r = roots[hwnd]
	if r != nil && replace && r.impl.(*uiaNode).popup != 0 {
		stale = append(stale, r)
		delete(roots, hwnd)
		r = nil
	}
	if r == nil {
		r = newRoot(elemKey{hwnd: hwnd, role: RoleWindow}, &uiaNode{root: true})
		if r == nil {
			return nil, stale
		}
		roots[hwnd] = r
	}
	if !r.addRef() {
		return nil, stale
	}
	return r, stale
}

// maxPopups bounds the popup windows one window's tree is served from.
const maxPopups = 64

// setPopups records the popup windows of window win (a11ypopup.Set) for
// its next Update.
func (ad *uiaAdapter) setPopups(win uint32, ps []a11ypopup.Popup) {
	ad.mu.Lock()
	defer ad.mu.Unlock()
	ps = slices.Clone(ps[:min(len(ps), maxPopups)])
	if gone := ad.gone[win]; len(gone) > 0 {
		named := map[uintptr]bool{}
		ps = slices.DeleteFunc(ps, func(p a11ypopup.Popup) bool {
			if gone[p.Native] {
				named[p.Native] = true
				return true
			}
			return false
		})
		for h := range gone {
			if !named[h] {
				delete(gone, h)
			}
		}
		if len(gone) == 0 {
			delete(ad.gone, win)
		}
	}
	if len(ps) == 0 {
		delete(ad.popups, win)
		return
	}
	ad.popups[win] = ps
}

// bindPopupRoot finds or makes the root of popup window hwnd, which
// serves node top of role role, and returns it with a reference for the
// caller. A root the window had for another node or role (or the
// pending one the hook made before any tree came) is taken out of roots
// and returned in stale with the map's reference, to be retired.
func bindPopupRoot(hwnd uintptr, top uint64, role Role) (r *comObject, stale []*comObject) {
	rootsMu.Lock()
	defer rootsMu.Unlock()
	r = roots[hwnd]
	if r != nil {
		nd := r.impl.(*uiaNode)
		if nd.popup == 0 && nd.rec.Load() != nil {
			// A top-level window's root: the handle is a window's now,
			// and the popup is not served.
			return nil, nil
		}
		if nd.popup != top || r.key.role != role {
			stale = append(stale, r)
			delete(roots, hwnd)
			r = nil
		}
	}
	if r == nil {
		r = newRoot(elemKey{hwnd: hwnd, role: role}, &uiaNode{root: true, popup: top})
		if r == nil {
			return nil, stale
		}
		roots[hwnd] = r
	}
	if !r.addRef() {
		return nil, stale
	}
	return r, stale
}

// unbindRoots takes popup roots of record w out of roots where they are
// still bound to w or to no record yet (an Update for a new HWND may
// have bound them to a new record), and returns the map's references,
// to be retired.
func unbindRoots(w *uiaWin, rs []*comObject) (refs []*comObject) {
	if len(rs) == 0 {
		return nil
	}
	rootsMu.Lock()
	defer rootsMu.Unlock()
	for _, r := range rs {
		if rw := r.impl.(*uiaNode).rec.Load(); roots[r.key.hwnd] == r && (rw == w || rw == nil) {
			delete(roots, r.key.hwnd)
			refs = append(refs, r)
		}
	}
	return refs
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
	if v := map[bool]int32{false: 1, true: 2}[listen]; zzListening.Swap(v) != v {
		zzLog("Update: clients listening %v", listen)
	}
	snap := newSnap(t)
	ad.mu.Lock()
	snap.setPopups(ad.popups[win])
	ad.mu.Unlock()
	// The window's root, then the popup windows' roots, found or made
	// before ad.mu (rootsMu comes first); each with a reference for the
	// record. stale collects roots taken out of roots, to be retired.
	r, stale := bindWindowRoot(hwnd, true)
	if r == nil {
		if len(stale) > 0 {
			ad.post(func() bool { retireWindow(nil, stale); return false })
		}
		return // out of memory
	}
	var popRoots map[uintptr]*comObject
	for h, p := range snap.pops {
		pr, old := bindPopupRoot(h, p.top, snap.tree.Nodes[p.top].Role)
		stale = append(stale, old...)
		if pr == nil {
			// Out of memory, or the handle is a top-level window's: the
			// popup's nodes stay in the fragment it hangs from.
			snap.dropPopup(h)
			continue
		}
		if popRoots == nil {
			popRoots = map[uintptr]*comObject{}
		}
		popRoots[h] = pr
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
		// The adapter thread has ended or is ending: only references are
		// dropped here, with no call into UIA. The window's root stays
		// in roots as one with no record, as the hook makes, until its
		// window is destroyed; the popup roots made above leave roots,
		// as no record will serve them.
		r.release()
		var dead []*comObject
		for _, o := range popRoots {
			dead = append(dead, o)
		}
		stale = append(stale, unbindRoots(nil, dead)...)
		retireWindow(nil, stale)
		for _, o := range dead {
			o.release()
		}
		return
	}
	// A popup window destroyed, or no longer listed, since the roots
	// were bound: its root leaves roots and the snapshot, so the
	// destroyed handle keeps no root. A root the hook found destroyed
	// before this record was bound to it is dead.
	var unbound []*comObject
	for h, o := range popRoots {
		if o.dead.Load() {
			ad.markGone(win, h)
		}
		if ad.gone[win][h] || !slices.ContainsFunc(ad.popups[win], func(p a11ypopup.Popup) bool { return p.Native == h }) {
			delete(popRoots, h)
			snap.dropPopup(h)
			unbound = append(unbound, o)
			drop = append(drop, o) // the reference bound for the record
		}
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
	for _, o := range popRoots {
		o.impl.(*uiaNode).rec.Store(rec)
	}
	// The record's old popup roots: released, and taken out of roots
	// where a popup window's root is no longer served (its layer moved
	// into the window), so a client finds the window's own provider.
	for h, o := range rec.popRoots {
		drop = append(drop, o)
		if popRoots[h] == nil {
			unbound = append(unbound, o)
		}
	}
	rec.popRoots = popRoots
	old := rec.snap.Swap(snap)
	back := activeWindow(t) && !rec.zzActive && !first
	if back && zzV == "newid" {
		// New identities for every element on the way back.
		zzGen.Add(1)
		for k, o := range rec.elems {
			delete(rec.elems, k)
			gone = append(gone, o)
		}
		zzLog("new element identities")
	}
	for k, o := range rec.elems {
		// The root and popup tops are never elements, and an element
		// whose node moved to another window's fragment is made again.
		// An element under a popup root that was replaced (the popup
		// window now serves another node) goes with its old root.
		if n := snap.node(k.id); n == nil || n.Role != k.role || k.id == t.Root ||
			snap.isPopupTop(k.id) || snap.fragOf(k.id, hwnd) != k.hwnd ||
			(k.hwnd != hwnd && o.root != popRoots[k.hwnd]) {
			delete(rec.elems, k)
			gone = append(gone, o)
		}
	}
	if listen {
		evs = ad.events(rec, old, snap, first)
		if zzV == "quiet" {
			// No events at all, only the notifications.
			dropEvs(evs)
			evs = nil
		}
		act := activeWindow(t)
		if act && !rec.zzActive && !first {
			if fid := t.Focus; zzV == "focus" && fid != 0 && fid != t.Root && snap.node(fid) != nil {
				if o := ad.objLocked(rec, snap, fid); o != nil {
					evs = append(evs, uiaEv{kind: evAutomation, o: o, id: uiaAutomationFocusChangedEventID})
					zzLog("focus event raised again")
				}
			}
			if zzV == "opened" {
				if o := ad.objLocked(rec, snap, t.Root); o != nil {
					evs = append(evs, uiaEv{kind: evAutomation, o: o, id: 20016}) // Window_WindowOpened
					zzLog("window opened raised")
				} else if rec.root.addRef() {
					evs = append(evs, uiaEv{kind: evAutomation, o: rec.root, id: 20016})
					zzLog("window opened raised on the root")
				}
			}
			if zzV == "newid" || zzV == "focusroot" {
				if fid := t.Focus; fid != 0 && fid != t.Root && snap.node(fid) != nil {
					if zzV == "focusroot" && rec.root.addRef() {
						evs = append(evs, uiaEv{kind: evAutomation, o: rec.root, id: uiaAutomationFocusChangedEventID})
					}
					if o := ad.objLocked(rec, snap, fid); o != nil {
						evs = append(evs, uiaEv{kind: evAutomation, o: o, id: uiaAutomationFocusChangedEventID})
						zzLog("focus event raised again")
					}
				}
			}
			if zzV == "struct" {
				if o := ad.objLocked(rec, snap, t.Root); o != nil {
					evs = append(evs, uiaEv{kind: evStructure, o: o, id: structureChangeChildrenInvalidated})
					zzLog("structure invalidated")
				}
			}
		}
		rec.zzActive = act
		var was *Tree
		if old != nil && !first {
			was = old.tree
		}
		now := time.Now()
		ad.speech.update(win, was, t, now)
		ad.setSpeech(now)
	} else {
		ad.speech.drop()
	}
	ad.mu.Unlock()

	stale = append(stale, unbindRoots(rec, unbound)...)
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
		retireWindow(nil, stale)
		for _, o := range drop {
			o.release()
		}
		return false
	})
}

// A terminal's output is said once it has paused for uiaOutputQuiet, and
// after uiaOutputMost if it goes on. Narrator reads the caret's row at the
// events that tell of the new text, and takes its time over it: a
// notification raised 50 ms after them was never heard (radgo #544,
// Windows 11). One 400 ms later was.
const (
	uiaOutputQuiet = 450 * time.Millisecond
	uiaOutputMost  = time.Second
)

// outputActivity is the activity ID of a terminal's output, that of
// Windows Terminal, whose notifications are the same (kind
// ActionCompleted, processing All: read one after another until a key is
// pressed).
const outputActivity = "TerminalTextOutput"

// setSpeech has speak called when the terminal's output is due. The
// caller holds ad.mu.
func (ad *uiaAdapter) setSpeech(now time.Time) {
	if at, ok := ad.speech.due(); ok && (ad.speechAt.IsZero() || at.Before(ad.speechAt)) {
		ad.speechAt = at
		time.AfterFunc(at.Sub(now), ad.speak)
	}
}

// speak raises notifications with what the focused terminal printed, if
// that is due. They go to the adapter thread after the events of the
// updates the output came with.
func (ad *uiaAdapter) speak() {
	ad.mu.Lock()
	defer ad.mu.Unlock()
	ad.speechAt = time.Time{}
	now := time.Now()
	w := ad.wins[ad.speech.win]
	if ad.closed.Load() || w == nil {
		ad.speech.drop()
		return
	}
	if at, ok := ad.speech.due(); !ok || now.Before(at) {
		ad.setSpeech(now)
		return
	}
	parts := speechParts(ad.speech.say())
	ad.setSpeech(now)
	if len(parts) == 0 {
		return
	}
	o := ad.objLocked(w, w.snap.Load(), ad.speech.id)
	if o == nil {
		return
	}
	if zzV == "root" && w.root.addRef() {
		o.release()
		o = w.root
	}
	// Posted with ad.mu held, so before the job that ends the thread
	// (Close).
	hwnd := w.hwnd
	raise := func() {
		for _, s := range parts {
			hr := raiseNotificationAs(o, s, notificationKindActionCompleted, notificationProcessingAll, outputActivity)
			zzLog("notification %q: hr %#x, listening %v, asked so far: %d properties, %d patterns", s, uint32(hr), listening(), zzProps.Load(), zzPatterns.Load())
		}
		o.release()
	}
	ad.post(func() bool {
		if zzV == "uithread" {
			zzQueue <- raise
			zzPost(hwnd, 0x8000+60)
			return false
		}
		raise()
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
	var pops []*comObject
	for _, o := range w.popRoots {
		pops = append(pops, o)
	}
	w.popRoots = nil
	ad.mu.Unlock()
	rootRefs = append(rootRefs, pops...)
	rootRefs = append(rootRefs, unbindRoots(w, pops)...)
	if r == nil {
		return elems, rootRefs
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
	delete(ad.popups, win)
	delete(ad.gone, win)
	if ad.speech.win == win {
		ad.speech.drop()
	}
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

// Done is closed once Close has stopped the callbacks (stop).
func (ad *uiaAdapter) Done() <-chan struct{} { return ad.stop }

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
	r := roots[hwnd]
	rootsMu.Unlock()
	if n == 0 {
		return nil
	}
	if r != nil && r.impl.(*uiaNode).popup != 0 {
		// A popup's root under a handle a top-level window reuses: not
		// this window's. Its next Update replaces it.
		return nil
	}
	return bindRoot(hwnd)
}

// hookAsked is hookFuncs.asked: every open adapter becomes active.
func hookAsked(uintptr) {
	zzAsked.Store(true)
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
	nd := r.impl.(*uiaNode)
	w := nd.rec.Load()
	if w == nil {
		r.release() // the map's reference; no call into UIA
		return
	}
	if nd.popup != 0 {
		popupDestroyed(w, hwnd, r)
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
// popupDestroyed is hookDestroyed for the root r of popup window hwnd
// of record w: the popup's elements are retired, and the record's
// reference on r is dropped with the map's. The window's own elements
// stay.
func popupDestroyed(w *uiaWin, hwnd uintptr, r *comObject) {
	ad := w.ad
	refs := []*comObject{r} // the map's
	var elems []*comObject
	ad.mu.Lock()
	for k, o := range w.elems {
		if k.hwnd == hwnd {
			delete(w.elems, k)
			elems = append(elems, o)
		}
	}
	if w.popRoots[hwnd] == r {
		delete(w.popRoots, hwnd)
		refs = append(refs, r)
	}
	ad.markGone(w.win, hwnd)
	ad.mu.Unlock()
	ad.post(func() bool {
		retireAll(elems)
		for _, o := range refs {
			o.release()
		}
		return false
	})
}

// markGone records that popup window hwnd of window win was destroyed:
// until widget names its popups again, an Update must not make a root
// for it, as Windows may reuse the handle. The caller holds ad.mu.
func (ad *uiaAdapter) markGone(win uint32, hwnd uintptr) {
	ps := ad.popups[win]
	i := slices.IndexFunc(ps, func(p a11ypopup.Popup) bool { return p.Native == hwnd })
	if i < 0 {
		return
	}
	ad.popups[win] = slices.Delete(slices.Clone(ps), i, i+1)
	if ad.gone == nil {
		ad.gone = map[uint32]map[uintptr]bool{}
	}
	g := ad.gone[win]
	if g == nil {
		g = map[uintptr]bool{}
		ad.gone[win] = g
	}
	if len(g) < maxPopups {
		g[hwnd] = true
	}
}

var uiaHookFuncs = hookFuncs{root: hookRoot, popupRoot: hookPopupRoot, asked: hookAsked, destroyed: hookDestroyed}

// hookPopupRoot is hookRoot for a popup window: the root an Update
// made for it, with a reference for the hook, or nil (also when no
// adapter is open).
func hookPopupRoot(hwnd uintptr) *comObject {
	rootsMu.Lock()
	defer rootsMu.Unlock()
	r := roots[hwnd]
	if len(openAdapters) == 0 || r == nil || r.impl.(*uiaNode).popup == 0 || !r.addRef() {
		return nil
	}
	return r
}

// --- lookups used by provider methods ---

// objFor returns the object of exposed node id of snapshot s in w (the
// root for the tree's root), made and cached if needed, with a new
// reference for the caller; nil when s has no such node or w is retired.
func (w *uiaWin) objFor(s *uiaSnap, id uint64) *comObject {
	w.ad.mu.Lock()
	defer w.ad.mu.Unlock()
	return w.ad.objLocked(w, s, id)
}
