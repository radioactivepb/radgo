//go:build darwin

package a11y

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The macOS adapter turns each window's tree into NSAccessibilityElement
// objects under the window's content view. AppKit answers assistive
// technologies from the properties set on them, so nothing calls into
// Go. The actions an element offers (press, increment, decrement, show
// menu) are methods of a per-action-set subclass implemented by ffi.Stub:
// they answer YES and are recorded, and the window package hands the
// recorded calls to the adapter (darwin.HandleRecorded) when it polls.
// A tree item's Expand and Collapse come the same way, as VoiceOver
// setting its disclosed attribute (setAccessibilityDisclosed:), and so
// do the focus and a text field's new selection and text. Two kinds of
// question are the exception and call into Go: those about a range of
// text (nsaxtext_darwin.go), and what can be set (settableMethod) or, for
// rows and cells, asked for (actionMethods).
//
// Nodes with RoleNone are not exposed: their children take their place.
// So it is with a label that has links, which is shown as its stretches
// of text and its links (nsaxlinks.go).
// The window node is the content view itself, which AppKit leaves out of
// the hierarchy, so the window's elements appear as the NSWindow's
// children.

// Adapter serves trees to macOS accessibility (NSAccessibility).
type Adapter struct {
	o       Options
	force   bool
	on      bool
	closed  bool
	windows map[uint32]*axWindow
	elems   map[darwin.ID]axRef
	classes map[uint8]darwin.ID
	views   map[darwin.ID]bool // content view classes given accessibilityFocusedUIElement
	unhook  func()
	replies focusReplies  // what each window's view answers for its focused element
	done    chan struct{} // closed by Close
	watch   axWatch       // hears VoiceOver start and stop (nsaxactive_darwin.go)
	running func() bool   // whether one runs; tests change it
	// speech is what the focused terminal printed and is not said yet,
	// and hushed that terminal's element while it has not told that its
	// text changed (hush). clock is the object that sayOutputSel is sent
	// to, and tick when it is going to be next, or zero.
	speech termSpeech
	hushed darwin.ID
	clock  darwin.ID
	tick   time.Time
	news   fieldNews // what the focused field's description says and isn't said yet
}

type axRef struct {
	win uint32
	id  uint64
}

type axWindow struct {
	view darwin.ID
	// tree is what the elements are made of: src, the tree last given,
	// with the labels that have links taken apart (nsaxlinks.go).
	tree, src *Tree
	pieces    axPieces
	elems     map[uint64]*axElem
	kids      []darwin.ID
	focus     darwin.ID
	// dialog is whether the NSWindow was last given the AXDialog
	// subrole, for a modal dialog window's root (dialogWindow).
	dialog bool
	// list is the list last told that picked is its selected child, both
	// 0 when there is none (pickedItem).
	list, picked darwin.ID
}

type axElem struct {
	obj    darwin.ID
	mask   uint8
	parent darwin.ID
	kids   []darwin.ID
	props  axProps
	// asked is the text an assistive technology set since the last
	// update, or nil: a selection it sets next is a range of that.
	asked *string
	// settable is what axSettables holds for the element.
	settable settable
	// whole is a terminal's text while the element shows only a part of it
	// (termSpeech.part), or nil.
	whole *Text
	// partAsked is when that part was first asked for (axShown.asked).
	partAsked *atomic.Int64
	// table is whether a list is shown as a table (listTable).
	table bool
	// rows, visible, selected and heads are what a tree or table was told
	// of its rows and column headers, and count and cols of how many it
	// has (setRows).
	rows, visible, selected, heads []darwin.ID
	places                         []int // of rows, from 0
	count, cols                    int
	filler                         darwin.ID // stands for the rows not in the tree, 0 for none
	// by, below and index are what a row was told of its place: the row
	// it is under, the rows under it, and its place from 0.
	by    darwin.ID
	below []darwin.ID
	index int         // a cell's is its column
	told  []darwin.ID // the cells that know the row's index
	cell  axCell
}

// axCell is the cell of a row whose node has none, and the text in it if
// the node has no children: VoiceOver's cursor goes from cell to cell, and
// stops on no row without one (#246). For a table's cell, which has a node,
// there is only the text, and obj is 0. Both are 0 when there is none.
type axCell struct {
	obj, text darwin.ID
	str       string
	level     int         // of a text that is a heading, else 0
	kids      []darwin.ID // what is in obj in place of a text
	size      darwin.Size // of the text
	box       darwin.Size // of obj
}

// part makes a part of the class for mask, which are the actions it offers.
func (a *Adapter) part(role string, parent darwin.ID, mask uint8) darwin.ID {
	o := a.class(mask).Send("alloc").Send("init")
	axSettables.Store(o, settable{mask: mask})
	o.Send("setAccessibilityElement:", true)
	o.Send("setAccessibilityRole:", darwin.String(role))
	o.Send("setAccessibilityEnabled:", true)
	o.Send("setAccessibilityParent:", parent)
	return o
}

// makeCell makes the cell of row e, whose node ref names, if there is none.
func (a *Adapter) makeCell(e *axElem, ref axRef, size darwin.Size) {
	c := &e.cell
	if c.obj == 0 {
		c.obj = a.part("AXCell", e.obj, partMask(e.mask))
		c.obj.Send("setAccessibilityColumnIndexRange:", darwin.Range{Len: 1})
		a.elems[c.obj] = ref
		e.index = -1 // setRows tells the new cell too
	}
	if size != c.box {
		c.obj.Send("setAccessibilityFrameInParentSpace:", darwin.Rect{Size: size})
		c.box = size
	}
}

// fillCell puts kids in the cell of e, in place of a text.
func (a *Adapter) fillCell(e *axElem, kids []darwin.ID) {
	if c := &e.cell; !slices.Equal(kids, c.kids) {
		c.obj.Send("setAccessibilityChildren:", nsArray(kids))
		c.kids = kids
		a.dropText(e)
	}
}

// showText has the cell of e, or e if that is a cell itself, show str, a
// heading if it has a level.
func (a *Adapter) showText(e *axElem, ref axRef, str string, level int, size darwin.Size) {
	c := &e.cell
	if c.text == 0 || level != c.level {
		role, in := "AXStaticText", c.obj
		if level > 0 {
			role = "AXHeading"
		}
		if in == 0 {
			in = e.obj
		}
		text := a.part(role, in, partMask(e.mask))
		a.elems[text] = ref
		if level > 0 {
			text.Send("setAccessibilityValue:", number(float64(level)))
		}
		if c.obj != 0 {
			c.obj.Send("setAccessibilityChildren:", nsArray([]darwin.ID{text}))
			c.kids = nil
		}
		a.dropText(e)
		c.text, c.level = text, level
	}
	if str != c.str {
		sel := "setAccessibilityValue:"
		if level > 0 {
			sel = "setAccessibilityLabel:"
		}
		c.text.Send(sel, darwin.String(str))
		c.str = str
	}
	if size != c.size {
		c.text.Send("setAccessibilityFrameInParentSpace:", darwin.Rect{Size: size})
		c.size = size
	}
}

var axActions = []struct {
	bit    uint8
	sel    string
	action Action
	name   string
}{
	{axPress, "accessibilityPerformPress", Click, "AXPress"},
	{axIncrement, "accessibilityPerformIncrement", Increment, "AXIncrement"},
	{axDecrement, "accessibilityPerformDecrement", Decrement, "AXDecrement"},
	{axShowMenu, "accessibilityPerformShowMenu", ShowMenu, "AXShowMenu"},
}

// revealSel is what an element with axReveal sends itself when it is asked
// to scroll into view: NSAccessibility has no method for that action
// (actionMethods).
const revealSel = "raduiReveal"

// discloseSel is the setter VoiceOver's disclosure command (VO-\) sends
// to an outline row: YES to expand it, NO to collapse it. Elements with
// axDisclose implement it by ffi.Stub, which records the call; the
// adapter's own updates go to NSAccessibilityElement's setter instead
// (setOwn), so they are not taken for requests.
const discloseSel = "setAccessibilityDisclosed:"

// The setters an assistive technology changes a text field with, on
// elements with axText, implemented as discloseSel is.
const (
	selectSel = "setAccessibilitySelectedTextRange:"
	valueSel  = "setAccessibilityValue:"
)

// focusedSel is the setter that VoiceOver moves the keyboard focus to an
// element with. Every element implements it as discloseSel is; whether
// it takes the focus just now is settableMethod's answer.
const focusedSel = "setAccessibilityFocused:"

// boolType is BOOL's Objective-C type encoding: bool on arm64, signed
// char on amd64.
var boolType = map[bool]string{true: "B", false: "c"}[runtime.GOARCH == "arm64"]

// sayDialogSel is sent to a new dialog's element a moment after the
// dialog opened, to have its text announced (dialogText). The focus has
// moved to a button of the dialog by then: VoiceOver drops what it is
// saying to name the focused element, so a text announced with the focus
// change, or the window's title, which it says by itself, is cut off
// after a word (issue #110). An announcement of medium priority made
// while the button is being named waits for that. The delay leaves a
// busy VoiceOver time to begin: half a second was not always enough.
const (
	sayDialogSel   = "raduiSayDialog:"
	sayDialogDelay = 1.0 // seconds
)

// sayOutputSel is sent to Adapter.clock when a terminal's output is to be
// said. An announcement cuts off the one before it, so output is said once
// it has paused, as in iTerm2: after outputQuiet, and if it goes on, after
// outputMost.
const (
	sayOutputSel = "raduiSayOutput:"
	outputQuiet  = 150 * time.Millisecond
	outputMost   = 2 * time.Second
)

// Open returns an adapter. It does not touch AppKit, so it may run on
// any goroutine; see the package documentation for the rest.
//
// On macOS opening does not wait on anything, so ctx is only checked
// once: when it is already done, Open returns an error wrapping
// ctx.Err() (and not ErrUnsupported) without doing anything. Cancelling
// ctx after Open returned has no effect.
//
// It fails with an error wrapping ErrUnsupported when opt is nil or
// opt.Native is nil (the adapter needs each window's NSView), and with
// the runtime loader's error when the Objective-C runtime cannot be
// loaded. *opt is copied, and its zero fields mean the defaults listed
// in Options. The callbacks in opt run on the main thread, while the
// window package polls; OnActive can be called from the first poll on,
// so when Open runs on another goroutine, even before it returns.
func Open(ctx context.Context, opt *Options) (*Adapter, error) {
	if ctx.Err() != nil {
		return nil, cancelled(ctx)
	}
	o := resolve(opt)
	if o.Native == nil {
		return nil, fmt.Errorf("a11y: Options.Native is needed on macOS: %w", ErrUnsupported)
	}
	if err := darwin.Load(); err != nil {
		return nil, fmt.Errorf("a11y: %w", err)
	}
	a := &Adapter{
		running: running,
		done:    make(chan struct{}),
		o:       o,
		force:   forcedActive(),
		windows: map[uint32]*axWindow{},
		elems:   map[darwin.ID]axRef{},
		classes: map[uint8]darwin.ID{},
		views:   map[darwin.ID]bool{},
		replies: focusReplies{set: setFocusReply},
		speech:  termSpeech{quiet: outputQuiet, most: outputMost, latest: true, arrives: true},
	}
	a.watchActive()
	return a, nil
}

// Active reports whether an assistive technology is running: VoiceOver
// or Switch Control, or RADUI_A11Y is set to a true value. OnActive is
// called when this changes, from here or from the window package's poll.
// Call it on the main thread.
func (a *Adapter) Active() bool {
	if a.closed {
		return false
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	on := a.force || a.running()
	if on != a.on {
		a.on = on
		if a.o.OnActive != nil {
			a.o.OnActive(on)
		}
	}
	return on
}

// Update replaces window win's tree, changing only the elements whose
// properties differ. Call it on the main thread. The adapter keeps t.
func (a *Adapter) Update(win uint32, t *Tree) {
	if a.closed || t == nil {
		return
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	a.dropClosed()
	w := a.windows[win]
	if w == nil {
		view := darwin.ID(a.o.Native(win))
		if view == 0 {
			return
		}
		a.install(view)
		w = &axWindow{view: view, elems: map[uint64]*axElem{}}
		a.windows[win] = w
	}
	w.src = t
	t = w.pieces.split(t)
	a.speech.update(win, w.tree, t, time.Now()) // before the elements tell of their text
	a.news.update(win, t, time.Now())
	w.tree = t
	a.syncDialog(w, t.Nodes[t.Root])
	size := w.view.SendRect("bounds").Size
	seen := map[uint64]bool{}
	var kids []darwin.ID
	if root := t.Nodes[t.Root]; root != nil {
		seen[root.ID] = true
		kids = a.children(win, w, root, w.view, gfx.Rect{W: size.W, H: size.H}, seen)
	}
	if !slices.Equal(kids, w.kids) {
		w.view.Send("setAccessibilityChildren:", nsArray(kids))
		w.kids = kids
		post(w.view, "AXLayoutChanged")
	}
	for id, e := range w.elems {
		// A node may have an element no longer: a label given a link.
		if !seen[id] || t.Nodes[id].Role == RoleNone {
			a.destroy(w, id, e)
		}
	}
	var focus darwin.ID
	if e := w.elems[t.Focus]; e != nil {
		focus = e.obj
	}
	if focus != w.focus {
		if w.focus != 0 {
			if _, alive := a.elems[w.focus]; alive {
				setOwn(w.focus, focusedSel, b2u(false))
			}
		}
		w.focus = focus
		a.syncFocus()
		if focus != 0 {
			setOwn(focus, focusedSel, b2u(true))
			post(focus, "AXFocusedUIElementChanged")
		}
	} else {
		a.syncFocus()
	}
	a.syncPicked(w)
	a.setClock()
}

// setClock has sayOutput called when the terminal's output or a field's
// description is due, and ends the hush when no output waits.
func (a *Adapter) setClock() {
	at, ok := a.speech.due()
	if !ok {
		a.unhush()
	}
	if t, news := a.news.due(); news && (!ok || t.Before(at)) {
		at, ok = t, true
	}
	if !ok {
		return
	}
	if !a.tick.IsZero() && !at.Before(a.tick) {
		return
	}
	if a.clock == 0 {
		a.clock = a.class(0).Send("alloc").Send("init")
	}
	a.tick = at
	a.clock.Send("performSelector:withObject:afterDelay:", darwin.Sel(sayOutputSel), darwin.ID(0), max(0, time.Until(at).Seconds()))
}

// sayOutput announces what the focused terminal printed, if that is due,
// at high priority: VoiceOver may be saying what the Return key did.
//
// The value and caret that hush kept back are then not told of at all.
// VoiceOver reads the caret's new row at that, over the announcement, and
// a finished line of output was never heard (radgo #544, macOS 27). The
// next change tells of both.
//
// It also announces a field's description that is due.
func (a *Adapter) sayOutput() {
	a.tick = time.Time{}
	a.awaitAsked()
	if at, ok := a.speech.due(); ok && !time.Now().Before(at) {
		prio := axPriorityHigh
		if a.speech.starting {
			prio = axPriorityMedium // VoiceOver may be saying the window's name
		}
		if text := strings.Join(a.speech.say(), "\n"); text != "" {
			a.hushed = 0
			announce(text, prio)
		}
		a.showWhole()
	}
	announce(a.news.say(time.Now()), axPriorityMedium)
	a.setClock()
}

// awaitAsked has the terminal go on showing only its caret's row while
// VoiceOver has not asked for that.
func (a *Adapter) awaitAsked() {
	w := a.windows[a.speech.win]
	if w == nil {
		return
	}
	if e := w.elems[a.speech.id]; e != nil && e.partAsked != nil {
		var asked time.Time
		if ns := e.partAsked.Load(); ns != 0 {
			asked = time.Unix(0, ns)
		}
		a.speech.unasked(asked, time.Now())
	}
}

// showWhole gives the terminal that showed only its caret's row all of its
// text again. VoiceOver is not told: it would take the rows for typed ones,
// and it asks anew for what it reads next.
func (a *Adapter) showWhole() {
	w := a.windows[a.speech.win]
	if w == nil || !a.speech.wholeAt.IsZero() {
		return
	}
	n, e := w.tree.Nodes[a.speech.id], w.elems[a.speech.id]
	if n == nil || e == nil || e.whole == nil || !hasAXText(n) {
		return
	}
	e.whole, e.partAsked = nil, nil
	p, q := e.props, propsOf(n, gfx.Rect{})
	p.str, p.sel, p.selText, p.chars, p.line = q.str, q.sel, q.selText, q.chars, q.line
	axTexts.Store(e.obj, &axShown{text: n.Text, bounds: n.Bounds})
	applyProps(e.obj, &e.props, &p, true)
	e.props = p
}

// hush reports whether the element obj of node n is not to tell of its
// new text and caret yet, because it is a terminal whose output waits:
// VoiceOver would read the caret's row, the prompt, before the output.
func (a *Adapter) hush(win uint32, n *Node, obj darwin.ID) bool {
	if a.speech.starts(win, n.ID) {
		return true // and nothing to tell later
	}
	if !a.speech.waits(win, n.ID) {
		return false
	}
	if a.hushed != obj {
		a.unhush() // another terminal's
	}
	a.hushed = obj
	return true
}

// unhush has the terminal tell what hush kept back.
func (a *Adapter) unhush() {
	if obj := a.hushed; obj != 0 {
		a.hushed = 0
		post(obj, "AXValueChanged")
		post(obj, "AXSelectedTextChanged")
	}
}

// syncPicked tells the list holding the focused item that the item is
// its selected child (pickedItem). A native list says where the arrow
// keys are by that; its items never have the focus themselves.
func (a *Adapter) syncPicked(w *axWindow) {
	l, i := pickedItem(w.tree, func(n *Node) uint64 {
		if e := w.elems[n.ID]; e != nil {
			return a.elems[e.parent].id
		}
		return 0
	})
	var list, item darwin.ID
	if e := w.elems[l]; e != nil && !e.table { // a table has selected rows
		list, item = e.obj, w.elems[i].obj
	}
	if list == w.list && item == w.picked {
		return
	}
	if w.list != 0 && w.list != list { // destroy zeroes a list that is gone
		w.list.Send("setAccessibilitySelectedChildren:", darwin.ID(0))
	}
	w.list, w.picked = list, item
	if list != 0 {
		list.Send("setAccessibilitySelectedChildren:", nsArray([]darwin.ID{item}))
		post(list, "AXSelectedChildrenChanged")
	}
}

// Remove forgets window win and releases its elements. If the window is
// still open (Options.Native still gives its view), its view stops
// answering with them; a view that is gone is not touched. Call it on
// the main thread, and not from OnRequest or OnActive (see
// Options.OnRequest).
func (a *Adapter) Remove(win uint32) {
	w := a.windows[win]
	if w == nil {
		return
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	a.forget(win, w)
}

// dropClosed removes the windows that are closed. Their Remove may be yet to
// come when another window is updated, and what Update does for every window
// would send messages to views that are gone.
func (a *Adapter) dropClosed() {
	for win, w := range a.windows {
		if darwin.ID(a.o.Native(win)) != w.view {
			a.forget(win, w)
		}
	}
}

func (a *Adapter) forget(win uint32, w *axWindow) {
	delete(a.windows, win)
	a.release(win, w)
	a.news.drop(win)
	if a.speech.win == win {
		a.speech.drop()
	}
}

// Done returns a channel that is closed when the adapter no longer
// serves. NSAccessibility has no connection that can be lost, so only
// Close closes it (the Linux adapter also does when its accessibility
// bus goes away). Each call returns the same channel. Any goroutine may
// call it.
func (a *Adapter) Done() <-chan struct{} { return a.done }

// Close releases every element and, for each window still open, takes
// them off its view, as Remove does. Call it on the main thread, and
// not from OnRequest or OnActive (see Options.OnRequest).
func (a *Adapter) Close() {
	if a.closed {
		return
	}
	a.closed = true
	defer close(a.done)
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	if a.unhook != nil {
		a.unhook()
	}
	a.unwatch()
	for win, w := range a.windows {
		a.release(win, w)
	}
	a.windows = nil
	if a.clock != 0 {
		darwin.Class("NSObject").Send("cancelPreviousPerformRequestsWithTarget:", a.clock)
		axSettables.Delete(a.clock)
		a.clock.Release()
		a.clock = 0
	}
}

// release undoes what the adapter did for window win: it releases the
// elements and, if the view is still alive, takes them off it, so the
// view no longer answers with them nor keeps the focused one alive
// (issue #24). Whether the view is alive comes from the adapter's own
// record of it and Options.Native, which gives 0 (or another view) once
// the window is closed: a view that may be gone is never sent a message.
func (a *Adapter) release(win uint32, w *axWindow) {
	view := w.view
	a.replies.forget(uintptr(view))
	if view != 0 && darwin.ID(a.o.Native(win)) == view {
		if len(w.kids) > 0 {
			view.Send("setAccessibilityChildren:", darwin.ID(0))
			post(view, "AXLayoutChanged")
		}
		// The window, not nil: nil would say nothing in the app has
		// focus. The window owns the view, so it is not retained.
		a.replies.release(uintptr(view), uintptr(view.Send("window")))
		a.syncDialog(w, nil) // back to a standard window
	}
	w.kids, w.focus, w.list, w.picked = nil, 0, 0, 0
	for id, e := range w.elems {
		a.destroy(w, id, e)
	}
}

// install sets up what every window needs: the call handler, and an
// accessibilityFocusedUIElement for the content view's class, since the
// view is what AppKit asks for the focused element.
//
// The method must answer per view, so that two windows, or two
// Adapters, each answer their own focus (issue #7), but C cannot call Go
// and ffi.Stub answers per selector, for every class. Its
// implementation is objc_getAssociatedObject instead: called as a
// method it gets (self, _cmd), so it returns the object associated with
// the view under the selector as key, which setFocusReply sets. The
// runtime guards associated objects with a lock, so AppKit may ask from
// any thread while the main thread changes the answer.
func (a *Adapter) install(view darwin.ID) {
	if a.unhook == nil {
		a.unhook = darwin.HandleRecorded(a.handle)
		for _, act := range axActions {
			darwin.SetReply(act.sel, darwin.Reply{R0: 1, Record: true})
		}
		darwin.SetReply(discloseSel, darwin.Reply{Record: true})
		darwin.SetReply(focusedSel, darwin.Reply{Record: true})
		darwin.SetReply(revealSel, darwin.Reply{Record: true})
		darwin.SetReply(sayDialogSel, darwin.Reply{Record: true})
		darwin.SetReply(sayOutputSel, darwin.Reply{Record: true})
		darwin.SetReply(selectSel, darwin.Reply{Record: true})
		darwin.SetReply(valueSel, darwin.Reply{Record: true, Copy: 1 << 2})
	}
	// A nil answer would mean nothing has focus, so the answer is set
	// before the method can be called.
	a.replies.update(uintptr(view), 0, uintptr(view.Send("window")))
	cls := darwin.ClassOf(view)
	if a.views[cls] {
		return
	}
	name := darwin.ClassName(cls)
	if len(name) < 5 || name[:5] != "Radui" {
		return // never add methods to AppKit's own classes
	}
	if addFocusMethod(cls) {
		a.views[cls] = true
	}
}

const focusSel = "accessibilityFocusedUIElement"

// addFocusMethod gives cls an accessibilityFocusedUIElement that
// answers the object associated with the receiver (see install), and
// reports whether cls has it. Another Adapter may have added it already.
func addFocusMethod(cls darwin.ID) bool {
	imp := darwin.Func("objc_getAssociatedObject")
	if imp == 0 || darwin.Func("objc_setAssociatedObject") == 0 {
		return false
	}
	sel := uintptr(darwin.Sel(focusSel))
	if ffi.Call(darwin.Func("class_getMethodImplementation"), uintptr(cls), sel) == imp {
		return true
	}
	ty := ffi.CString("@@:")
	ok := ffi.Call(darwin.Func("class_addMethod"), uintptr(cls), sel, imp, uintptr(unsafe.Pointer(&ty[0])))
	runtime.KeepAlive(ty)
	return ok&0xff != 0
}

// Policies of objc_setAssociatedObject.
const (
	assocAssign = 0      // OBJC_ASSOCIATION_ASSIGN
	assocRetain = 0o1401 // OBJC_ASSOCIATION_RETAIN: atomic, so a reader on another thread gets a retained, autoreleased answer
)

// setFocusReply makes view answer answer to accessibilityFocusedUIElement.
// An element is retained by the view, so a reader never gets a released
// one; the window is not, since it owns the view.
func setFocusReply(view, answer uintptr, retain bool) {
	policy := uintptr(assocAssign)
	if retain {
		policy = assocRetain
	}
	ffi.Call(darwin.Func("objc_setAssociatedObject"), view, uintptr(darwin.Sel(focusSel)), answer, policy)
}

// syncFocus points each window's accessibilityFocusedUIElement at its
// focused element, or the window itself.
func (a *Adapter) syncFocus() {
	if len(a.views) == 0 {
		return
	}
	for _, w := range a.windows {
		a.replies.update(uintptr(w.view), uintptr(w.focus), uintptr(w.view.Send("window")))
	}
}

// ask passes a request for node n of window win on, unless the node
// refuses it. Every request goes through here.
func (a *Adapter) ask(win uint32, n *Node, r Request) {
	if a.o.OnRequest == nil || !accepts(n, r.Kind) {
		return
	}
	r.Window, r.Node = win, n.ID
	a.o.OnRequest(r)
}

// handle turns a recorded action call on one of the elements into a
// Request.
func (a *Adapter) handle(c darwin.Call) bool {
	if c.Self == a.clock && c.Self != 0 {
		a.sayOutput()
		return true
	}
	ref, ok := a.elems[c.Self]
	if !ok {
		return false
	}
	var n *Node
	var e *axElem
	if w := a.windows[ref.win]; w != nil && w.tree != nil {
		n, e = w.tree.Nodes[ref.id], w.elems[ref.id]
	}
	switch c.Sel {
	case darwin.Sel(sayDialogSel):
		if n != nil && n.Role == RoleDialog {
			// Of the tree as given, whose labels are whole.
			src := a.windows[ref.win].src
			announce(dialogText(src, src.Nodes[ref.id], roleDescription("AXWindow", "AXDialog")), axPriorityMedium)
		}
		return true
	case darwin.Sel(selectSel):
		if e == nil {
			return true
		}
		if r, ok := selectRequest(n, e.asked, axRange{int(c.Ints[2]), int(c.Ints[3])}); ok {
			a.ask(ref.win, n, r)
		}
		return true
	case darwin.Sel(valueSel):
		v := c.Arg(2) // the reply's copy
		defer v.Release()
		if n != nil && e != nil && canSetText(n) && v.SendBool("isKindOfClass:", darwin.Class("NSString")) && a.o.OnRequest != nil {
			s := v.GoString()
			asked := askedText(n, s)
			e.asked = &asked
			a.ask(ref.win, n, Request{Kind: SetText, Str: s})
		}
		return true
	case darwin.Sel(focusedSel):
		if focusRequest(n, c.Ints[2]) {
			a.ask(ref.win, n, Request{Kind: DoAction, Action: Focus})
		}
		return true
	case darwin.Sel(revealSel):
		a.ask(ref.win, n, Request{Kind: ScrollIntoView})
		return true
	case darwin.Sel(discloseSel):
		if act, ok := discloseAction(n, c.Ints[2]); ok {
			a.ask(ref.win, n, Request{Kind: DoAction, Action: act})
		}
		return true
	}
	for _, act := range axActions {
		if c.Sel == darwin.Sel(act.sel) {
			a.ask(ref.win, n, Request{Kind: DoAction, Action: act.action})
			break
		}
	}
	return true
}

func (a *Adapter) destroy(w *axWindow, id uint64, e *axElem) {
	post(e.obj, "AXUIElementDestroyed")
	if a.hushed == e.obj {
		a.hushed = 0
	}
	if w.focus == e.obj {
		w.focus = 0
	}
	if w.list == e.obj {
		w.list, w.picked = 0, 0
	} else if w.picked == e.obj {
		w.picked = 0 // syncPicked takes it off the list, which keeps it alive
	}
	if e.by != 0 || len(e.below) > 0 { // the rows would keep each other alive
		e.obj.Send("setAccessibilityDisclosedByRow:", darwin.ID(0))
		e.obj.Send("setAccessibilityDisclosedRows:", darwin.ID(0))
	}
	if e.cell.text != 0 || e.cell.obj != 0 {
		e.obj.Send("setAccessibilityChildren:", darwin.ID(0))
		a.dropCell(e)
	}
	if e.filler != 0 {
		e.obj.Send("setAccessibilityRows:", darwin.ID(0))
		e.filler.Send("setAccessibilityParent:", darwin.ID(0))
		e.filler.Release()
	}
	// AppKit or an assistive technology may keep the element, which leads
	// nowhere now.
	e.obj.Send("setAccessibilityParent:", darwin.ID(0))
	a.orphan(e.obj, e.kids)
	delete(a.elems, e.obj)
	delete(w.elems, id)
	axTexts.Delete(e.obj)
	axSettables.Delete(e.obj)
	e.obj.Release()
}

// dropCell releases the cell or text made for e, if any.
func (a *Adapter) dropCell(e *axElem) {
	if e.cell.obj != 0 {
		// Who keeps the cell is not to get at what was in it.
		e.cell.obj.Send("setAccessibilityChildren:", darwin.ID(0))
		a.orphan(e.cell.obj, e.cell.kids)
	}
	a.dropText(e)
	a.dropPart(e.cell.obj)
	e.cell = axCell{}
}

// dropText releases the text made for e, if any, which is no child by now.
func (a *Adapter) dropText(e *axElem) {
	a.dropPart(e.cell.text)
	e.cell.text, e.cell.str, e.cell.level, e.cell.size = 0, "", 0, darwin.Size{}
}

// orphan notes that the parent of kids is gone: another element may get its
// address, and would be taken for it.
func (a *Adapter) orphan(parent darwin.ID, kids []darwin.ID) {
	for _, k := range kids {
		ref := a.elems[k]
		if w := a.windows[ref.win]; w != nil {
			if e := w.elems[ref.id]; e != nil && e.obj == k && e.parent == parent {
				e.parent = 0
			}
		}
	}
}

func (a *Adapter) dropPart(o darwin.ID) {
	if o == 0 {
		return
	}
	post(o, "AXUIElementDestroyed")
	o.Send("setAccessibilityParent:", darwin.ID(0)) // see destroy
	delete(a.elems, o)
	axSettables.Delete(o)
	o.Release()
}

// children returns the elements for n's children, with RoleNone nodes
// replaced by their own children. pb is the bounds of parent, the
// element (or view) they belong to.
func (a *Adapter) children(win uint32, w *axWindow, n *Node, parent darwin.ID, pb gfx.Rect, seen map[uint64]bool) []darwin.ID {
	var out []darwin.ID
	for _, id := range n.Children {
		c := w.tree.Nodes[id]
		if c == nil || seen[id] {
			continue
		}
		seen[id] = true
		if c.Role == RoleNone || c.Role == RoleWindow {
			out = append(out, a.children(win, w, c, parent, pb, seen)...)
			continue
		}
		out = append(out, a.element(win, w, c, parent, pb, seen))
	}
	return out
}

func (a *Adapter) element(win uint32, w *axWindow, n *Node, parent darwin.ID, pb gfx.Rect, seen map[uint64]bool) darwin.ID {
	ref := axRef{win, n.ID}
	in := w.tree.Nodes[a.elems[parent].id]
	level := 0 // of a section's header
	if in != nil && (in.Role == RoleTable || in.Role == RoleTree || in.Role == RoleList && w.elems[in.ID].table) {
		if n.Role == RoleHeading {
			level = max(n.Level, 1)
		}
		n = tableRow(n)
	}
	mask := actionMask(n)
	table := n.Role == RoleList && listTable(w.tree, n)
	e := w.elems[n.ID]
	if e != nil && (e.mask != mask || e.table != table) {
		a.destroy(w, n.ID, e)
		e = nil
	}
	created := e == nil
	if created {
		e = &axElem{obj: a.class(mask).Send("alloc").Send("init"), mask: mask, table: table, index: -1}
		// Said outright: an element that is not one is skipped by
		// VoiceOver, its children taking its place.
		e.obj.Send("setAccessibilityElement:", true)
		w.elems[n.ID] = e
		a.elems[e.obj] = ref
	}
	e.asked = nil
	// Coming to a terminal and leaving it, its text only looks changed.
	whole, silent := n.Text, false
	if t := a.speech.part(win, n); t != nil {
		silent = e.whole == nil
		part := *n
		part.Text = t
		if silent {
			e.partAsked = new(atomic.Int64)
		}
		n, e.whole = &part, whole
	} else if e.whole != nil {
		silent = whole != nil && whole.Value == e.whole.Value
		e.whole, e.partAsked = nil, nil
	}
	if s := settableOf(n); created || s != e.settable {
		axSettables.Store(e.obj, s)
		e.settable = s
	}
	if e.parent != parent {
		e.obj.Send("setAccessibilityParent:", parent)
		e.parent = parent
	}
	p := propsOf(n, pb)
	if documentList(w.tree, n) {
		p.subrole = "AXContentList"
	}
	rowCell := false // a cell of a row, not of a calendar
	switch {
	case table:
		p.role, p.roleDesc = "AXTable", roleDescription("AXList", "")
	case n.Role == RoleTable && bareCells(w.tree, n):
		p.role = "AXGroup"
	case n.Role == RoleTable && hasTreeRows(w.tree, n):
		p.role = "AXOutline"
	case n.Role == RoleTableCell && in != nil && in.Role == RoleTable:
		p.role = "AXButton" // VoiceOver does not say that a cell is selected
	case n.Role == RoleTableCell:
		rowCell = true
		p.label = "" // said by the text in it
	}
	described := len(n.Children) == 0 && cellText(n) != n.Name
	if described {
		// VoiceOver says a row's label when the focus comes to it, and the
		// text in the row when its cursor does.
		p.label, p.help = cellText(n), ""
		if n.States&Invalid != 0 {
			p.help = invalidHelp("")
		}
	}
	var old *axProps
	if !created {
		old = &e.props
	}
	if p.text {
		// Before the notifications, which make VoiceOver ask.
		axTexts.Store(e.obj, &axShown{text: n.Text, bounds: n.Bounds, asked: e.partAsked})
	}
	applyProps(e.obj, old, &p, old != nil && (a.hush(win, n, e.obj) || silent))
	if msg := announcement(n, old, &p); msg != "" {
		announce(msg, axPriorityHigh)
	}
	if old != nil && e.obj == w.focus && n.ID == w.tree.Focus && !saysNews(n) && p.desc != old.desc && (!described || p.name == old.name) {
		// VoiceOver has no notification for it. A row's is what the user
		// changes there. A text field's waits for the typing (fieldNews).
		prio := axPriorityMedium
		if described {
			prio = axPriorityHigh
		}
		announce(p.desc, prio)
	}
	e.props = p
	row := n.Role == RoleTreeItem || n.Role == RoleTableRow
	bare := row && bareRow(w.tree, n)
	inner := e.obj // what the children are in
	if bare {
		a.makeCell(e, ref, p.frame.Size)
		inner = e.cell.obj
	}
	kids := a.children(win, w, n, inner, n.Bounds, seen)
	if p.text {
		// The links' and pictures' elements exist only now.
		parts := map[uint64]darwin.ID{}
		for _, l := range textParts(n.Text) {
			// Only a child of this tree: another may be released soon.
			if c := w.elems[l.id]; c != nil && seen[l.id] && c.parent == e.obj {
				parts[l.id] = c.obj
			}
		}
		if v, ok := axTexts.Load(e.obj); ok && len(parts) > 0 {
			shown := *v.(*axShown)
			shown.parts = parts
			axTexts.Store(e.obj, &shown)
		}
	}
	switch {
	case !row && !rowCell:
	case len(kids) == 0:
		if row {
			a.makeCell(e, ref, p.frame.Size)
		}
		a.showText(e, ref, cellText(n), level, p.frame.Size)
		kids = []darwin.ID{e.cell.text}
		if row {
			kids[0] = e.cell.obj
		}
	case bare:
		a.fillCell(e, kids)
		kids = []darwin.ID{e.cell.obj}
	case e.cell.text != 0 || e.cell.obj != 0:
		defer a.dropCell(e) // once it is no child
	}
	if rowCell && n.Cell != nil && (created || e.index != n.Cell.Col) {
		e.obj.Send("setAccessibilityColumnIndexRange:", darwin.Range{Loc: uint64(max(n.Cell.Col, 0)), Len: uint64(max(n.Cell.ColSpan, 1))})
		e.index = n.Cell.Col
	}
	if !slices.Equal(kids, e.kids) {
		e.obj.Send("setAccessibilityChildren:", nsArray(kids))
		e.kids = kids
	}
	if n.Role == RoleTree || n.Role == RoleTable || table {
		a.setRows(w, n, e)
	}
	if created {
		post(e.obj, "AXCreated")
		if n.Role == RoleDialog {
			e.obj.Send("performSelector:withObject:afterDelay:", darwin.Sel(sayDialogSel), darwin.ID(0), sayDialogDelay)
		}
	}
	return e.obj
}

// setRows tells e, the element of the tree, table or list n, which of its
// children are its rows and column headers, and the rows how they are
// nested. An outline or table that names no rows is "empty" to VoiceOver,
// whatever its children are (#246). The tree has nodes only for the rows
// in view and some around them. The other rows are all one element
// (allRows), for VoiceOver goes to the row at AXIndex+1 of AXRows: with
// rows missing before that place it skipped some (#249).
func (a *Adapter) setRows(w *axWindow, n *Node, e *axElem) {
	var rows, visible, selected, heads []darwin.ID
	var places []int // of rows, from 0
	count := 0
	var elems []*axElem
	var levels []int
	for _, k := range e.kids {
		id := a.elems[k].id
		switch n := w.tree.Nodes[id]; n.Role {
		case RoleColumnHeader:
			heads = append(heads, k)
		case RoleTreeItem, RoleTableRow, RoleListItem, RoleHeading:
			if n.Pos == 0 && (n.Role == RoleHeading || n.Role == RoleListItem) {
				continue // not among the rows (tableRow)
			}
			place := len(rows)
			if n.Pos > 0 {
				place = n.Pos - 1
			}
			count = max(count, n.SetSize, place+1)
			level := n.Level
			if n.Role == RoleHeading {
				level = 0 // a heading's level is not a depth in the tree
			}
			rows, elems, levels, places = append(rows, k), append(elems, w.elems[id]), append(levels, level), append(places, place)
			if n.States&Offscreen == 0 {
				visible = append(visible, k)
			}
			if n.States&Selected != 0 {
				selected = append(selected, k)
			}
		}
	}
	set := func(obj darwin.ID, sel string, old *[]darwin.ID, now []darwin.ID) {
		if !slices.Equal(*old, now) {
			obj.Send(sel, nsArray(now))
			*old = now
		}
	}
	cols := 1
	if n.Grid != nil {
		count, cols = max(count, n.Grid.Rows), n.Grid.Cols
	}
	if count != e.count || !slices.Equal(places, e.places) || !slices.Equal(rows, e.rows) {
		if count > len(rows) && e.filler == 0 {
			e.filler = darwin.Class("NSAccessibilityElement").Send("alloc").Send("init")
			e.filler.Send("setAccessibilityRole:", darwin.String("AXRow"))
			e.filler.Send("setAccessibilityParent:", e.obj)
		}
		e.obj.Send("setAccessibilityRows:", nsArray(allRows(rows, places, count, e.filler)))
		e.rows, e.places = rows, places
	}
	set(e.obj, "setAccessibilityVisibleRows:", &e.visible, visible)
	set(e.obj, "setAccessibilitySelectedRows:", &e.selected, selected)
	set(e.obj, "setAccessibilityColumnHeaderUIElements:", &e.heads, heads)
	if count != e.count || cols != e.cols {
		e.obj.Send("setAccessibilityRowCount:", count)
		e.obj.Send("setAccessibilityColumnCount:", cols)
		e.count, e.cols = count, cols
	}
	below := make([][]darwin.ID, len(rows))
	for i, up := range rowParents(levels, places) {
		r, by := elems[i], darwin.ID(0)
		if up >= 0 {
			by = rows[up]
			below[up] = append(below[up], rows[i])
		}
		if r.by != by {
			r.obj.Send("setAccessibilityDisclosedByRow:", by)
			r.by = by
		}
		if r.index != places[i] {
			r.obj.Send("setAccessibilityIndex:", places[i])
			r.index, r.told = places[i], nil
		}
		if !slices.Equal(r.told, r.kids) { // the cells
			for _, k := range r.kids {
				k.Send("setAccessibilityRowIndexRange:", darwin.Range{Loc: uint64(r.index), Len: 1})
			}
			r.told = r.kids
		}
	}
	for i, r := range elems {
		set(r.obj, "setAccessibilityDisclosedRows:", &r.below, below[i])
	}
}

// class returns the element class whose instances offer the actions in
// mask.
func (a *Adapter) class(mask uint8) darwin.ID {
	if c := a.classes[mask]; c != 0 {
		return c
	}
	methods := []darwin.Method{{Sel: sayDialogSel, Types: "v@:@"}, {Sel: sayOutputSel, Types: "v@:@"}, {Sel: focusedSel, Types: "v@:" + boolType}}
	for _, act := range axActions {
		if mask&act.bit != 0 {
			methods = append(methods, darwin.Method{Sel: act.sel, Types: "B@:"})
		}
	}
	if mask&axDisclose != 0 {
		methods = append(methods, darwin.Method{Sel: discloseSel, Types: "v@:" + boolType})
	}
	if mask&axReveal != 0 {
		methods = append(methods, darwin.Method{Sel: revealSel, Types: "v@:"})
	}
	if mask&axText != 0 {
		methods = append(methods, darwin.Method{Sel: selectSel, Types: "v@:" + encRange}, darwin.Method{Sel: valueSel, Types: "v@:@"})
	}
	c, err := darwin.DefineClass(fmt.Sprintf("RaduiAXElement%d", mask), "NSAccessibilityElement", nil, methods)
	if err != nil {
		c = darwin.Class("NSAccessibilityElement")
	} else {
		addMethods(c, settableMethod())
		if mask&axText != 0 {
			addMethods(c, textMethods())
		}
		if mask&axReveal != 0 {
			addMethods(c, actionMethods())
		}
	}
	a.classes[mask] = c
	return c
}

// axProps are the properties set on an element.
type axProps struct {
	role, subrole, label, help string
	name, desc                 string // the node's
	roleDesc                   string // in place of the role's own, if set
	valueKind                  uint8  // 0 none, 1 string, 2 number
	str                        string
	num                        float64
	hasRange                   bool
	min, max                   float64
	valueDesc                  string
	quiet                      bool // the value moved by itself: don't say so
	enabled, selected          bool
	expandable, expanded       bool
	level                      int // disclosure level of a tree item, -1 for none
	frame                      darwin.Rect
	text                       bool
	sel                        darwin.Range
	selText                    string
	chars                      uint64
	line                       int
}

const (
	valNone = iota
	valString
	valNumber
)

func propsOf(n *Node, pb gfx.Rect) axProps {
	p := axProps{name: n.Name, desc: n.Description, label: n.Name, help: n.Description, enabled: n.States&Disabled == 0,
		selected: n.States&Selected != 0, level: -1,
		expandable: n.States&Expandable != 0, expanded: n.States&Expanded != 0}
	b := n.Bounds
	p.frame = darwin.Rect{
		Origin: darwin.Point{X: b.X - pb.X, Y: (pb.Y + pb.H) - (b.Y + b.H)},
		Size:   darwin.Size{W: b.W, H: b.H},
	}
	if n.States&Invalid != 0 {
		// NSAccessibility has no invalid property to set: say it in
		// the help text, which VoiceOver reads after the element.
		p.help = invalidHelp(n.Description)
	}
	var static bool
	p.role, p.subrole, static = axRole(n)
	checked := func() {
		p.valueKind = valNumber
		switch {
		case n.States&Mixed != 0:
			p.num = 2
		case n.States&(Checked|Pressed) != 0:
			p.num = 1
		}
	}
	switch n.Role {
	case RoleCheckBox, RoleToggleButton, RoleRadioButton, RoleCheckMenuItem:
		checked()
	case RoleTab:
		p.valueKind = valNumber
		if n.States&Selected != 0 {
			p.num = 1
		}
	case RoleButton:
		if p.role == "AXDisclosureTriangle" {
			p.valueKind = valNumber
			if n.States&Expanded != 0 {
				p.num = 1
			}
		}
	case RoleHeading:
		if n.Level > 0 {
			p.valueKind, p.num = valNumber, float64(n.Level)
		}
	case RoleTreeItem, RoleTableRow:
		if n.Level > 0 {
			p.level = n.Level - 1
		}
	}
	if static {
		p.valueKind, p.str, p.label = valString, n.Name, ""
	}
	if v := n.Value; v != nil {
		p.valueKind, p.num = valNumber, v.Now
		p.hasRange, p.min, p.max = true, v.Min, v.Max
		p.valueDesc, p.quiet = v.Text, v.Quiet
	}
	if t := n.Text; hasAXText(n) {
		p.text = true
		// A node with a numeric Value (a spin button, AXIncrementor)
		// keeps it as AXValue, with the text as its description, so
		// VoiceOver reads and steps a number; the text attributes still
		// describe the field.
		// So does a heading its level.
		// A list item with more in it than its text's links and pictures is a group,
		// named by that text: a value as well would be read twice.
		if n.Value == nil && p.valueKind != valNumber && !(n.Role == RoleListItem && p.role == "AXGroup") {
			p.valueKind, p.str = valString, t.Value
			if static && n.Name != t.Value {
				p.label = n.Name
			}
		}
		lo, hi := min(t.SelStart, t.SelEnd), max(t.SelStart, t.SelEnd)
		if lo == hi {
			lo, hi = t.Caret, t.Caret
		}
		ulo := utf16Len(t.Value, lo)
		p.sel = darwin.Range{Loc: uint64(ulo), Len: uint64(utf16Len(t.Value, hi) - ulo)}
		p.selText = t.Value[max(0, min(lo, len(t.Value))):max(0, min(hi, len(t.Value)))]
		p.chars = uint64(utf16Len(t.Value, len(t.Value)))
		p.line = lineIndex(t, t.Caret)
	}
	return p
}

// axRole maps a role to an NSAccessibility role and subrole, and says
// whether the name is the element's text (static text) rather than its
// label.
func axRole(n *Node) (role, subrole string, static bool) {
	switch n.Role {
	case RoleGroup, RoleTabPanel, RoleSeparator:
		return "AXGroup", "", false
	case RoleLabel:
		return "AXStaticText", "", true
	case RoleHeading:
		return "AXHeading", "", false
	case RoleButton:
		if n.States&HasPopup != 0 {
			return "AXMenuButton", "", false
		}
		if n.States&Expandable != 0 {
			// An expander's header: VoiceOver says "collapsed" or
			// "expanded" from its value.
			return "AXDisclosureTriangle", "", false
		}
		return "AXButton", "", false
	case RoleToggleButton:
		return "AXCheckBox", "AXSwitch", false
	case RoleCheckBox:
		return "AXCheckBox", "", false
	case RoleRadioButton:
		return "AXRadioButton", "", false
	case RoleTextField:
		return "AXTextField", "", false
	case RoleTextArea:
		return "AXTextArea", "", false
	case RoleTerminal:
		// Terminal.app and iTerm2 expose their screens as text areas;
		// NSAccessibility has no terminal role.
		return "AXTextArea", "", false
	case RolePassword:
		return "AXTextField", "AXSecureTextField", false
	case RoleSlider:
		return "AXSlider", "", false
	case RoleProgressBar:
		if n.States&Busy != 0 {
			return "AXBusyIndicator", "", false
		}
		return "AXProgressIndicator", "", false
	case RoleList:
		return "AXList", "", false
	case RoleListItem:
		if len(n.Children) == 0 || onlyTextParts(n) {
			return "AXStaticText", "", true
		}
		return "AXGroup", "", false
	case RoleTree:
		return "AXOutline", "", false
	case RoleTreeItem:
		return "AXRow", "AXOutlineRow", false
	case RoleTabList:
		return "AXTabGroup", "", false
	case RoleTab:
		return "AXRadioButton", "AXTabButton", false
	case RoleMenuBar:
		return "AXMenuBar", "", false
	case RoleMenu:
		return "AXMenu", "", false
	case RoleMenuItem, RoleCheckMenuItem:
		return "AXMenuItem", "", false
	case RoleDialog:
		return "AXGroup", "AXApplicationDialog", false
	case RoleAlert:
		return "AXGroup", "AXApplicationAlert", false
	case RoleComboBox:
		if n.States&Editable != 0 {
			return "AXComboBox", "", false
		}
		return "AXPopUpButton", "", false
	case RoleScrollView:
		return "AXScrollArea", "", false
	case RoleImage:
		return "AXImage", "", false
	case RoleTooltip:
		return "AXGroup", "AXUserInterfaceTooltip", false
	case RoleStatusBar:
		return "AXGroup", "AXApplicationStatus", false
	case RoleLink:
		return "AXLink", "", false
	case RoleTable:
		return "AXTable", "", false
	case RoleTableRow:
		if treeRow(n) {
			return "AXRow", "AXOutlineRow", false
		}
		return "AXRow", "AXTableRow", false
	case RoleTableCell:
		return "AXCell", "", false
	case RoleColumnHeader:
		return "AXButton", "AXSortButton", false
	case RoleSpinButton:
		return "AXIncrementor", "", false
	case RoleSplitPane:
		return "AXSplitter", "", false
	case RoleToolBar:
		return "AXToolbar", "", false
	}
	return "AXGroup", "", false
}

// applyProps sets the properties of p that differ from old (all of them
// when old is nil) and posts the notifications the changes call for, but
// not those of the text and caret if hush is set.
func applyProps(obj darwin.ID, old, p *axProps, hush bool) {
	isNew := old == nil
	if isNew {
		old = &axProps{enabled: true, level: -1}
	}
	if isNew || p.role != old.role {
		obj.Send("setAccessibilityRole:", darwin.String(p.role))
	}
	if p.subrole != old.subrole {
		obj.Send("setAccessibilitySubrole:", nsString(p.subrole))
	}
	if p.roleDesc != old.roleDesc {
		obj.Send("setAccessibilityRoleDescription:", nsString(p.roleDesc))
	}
	if p.label != old.label {
		obj.Send("setAccessibilityLabel:", nsString(p.label))
		if !isNew && (p.name != old.name || p.desc == old.desc) {
			post(obj, "AXTitleChanged")
		}
	}
	if p.help != old.help {
		obj.Send("setAccessibilityHelp:", nsString(p.help))
	}
	if p.frame != old.frame || isNew {
		obj.Send("setAccessibilityFrameInParentSpace:", p.frame)
	}
	if p.enabled != old.enabled || isNew {
		obj.Send("setAccessibilityEnabled:", p.enabled)
	}
	if p.selected != old.selected {
		obj.Send("setAccessibilitySelected:", p.selected)
	}
	if p.expanded != old.expanded || p.expandable != old.expandable {
		obj.Send("setAccessibilityExpanded:", p.expanded)
		if p.level >= 0 {
			setOwn(obj, discloseSel, b2u(p.expanded))
		}
	}
	if p.level != old.level && p.level >= 0 {
		obj.Send("setAccessibilityDisclosureLevel:", p.level)
	}
	valueChanged := p.valueKind != old.valueKind ||
		(p.valueKind == valString && p.str != old.str) ||
		(p.valueKind == valNumber && p.num != old.num)
	if valueChanged {
		switch p.valueKind {
		case valNone:
			setOwn(obj, valueSel, 0)
		case valString:
			setOwn(obj, valueSel, uintptr(darwin.String(p.str)))
		case valNumber:
			setOwn(obj, valueSel, uintptr(number(p.num)))
		}
	}
	if p.hasRange && (p.min != old.min || p.max != old.max || !old.hasRange) {
		obj.Send("setAccessibilityMinValue:", number(p.min))
		obj.Send("setAccessibilityMaxValue:", number(p.max))
	}
	if p.valueDesc != old.valueDesc {
		obj.Send("setAccessibilityValueDescription:", nsString(p.valueDesc))
	}
	selChanged := false
	if p.text {
		if p.chars != old.chars || !old.text {
			obj.Send("setAccessibilityNumberOfCharacters:", int(p.chars))
			obj.Send("setAccessibilityVisibleCharacterRange:", darwin.Range{Len: p.chars})
		}
		if p.line != old.line || !old.text {
			obj.Send("setAccessibilityInsertionPointLineNumber:", p.line)
		}
		if p.sel != old.sel || !old.text {
			setOwn(obj, selectSel, uintptr(p.sel.Loc), uintptr(p.sel.Len))
			selChanged = !isNew
		}
		if p.selText != old.selText || !old.text {
			obj.Send("setAccessibilitySelectedText:", darwin.String(p.selText))
		}
	}
	// Once everything is set, in the order NSTextField posts them.
	if selChanged && !hush {
		post(obj, "AXSelectedTextChanged")
	}
	if valueChanged && !isNew && !hush && !p.quiet {
		post(obj, "AXValueChanged")
	}
	if !isNew && toggled(old, p) {
		post(obj, map[bool]string{true: "AXRowExpanded", false: "AXRowCollapsed"}[p.expanded])
	}
}

// toggled reports whether a row of a tree was expanded or collapsed. In an
// application that numbers its rows by place, a row above it that opens or
// closes moves other rows into its element, which is no such thing.
func toggled(old, p *axProps) bool {
	return p.level >= 0 && p.expanded != old.expanded &&
		p.expandable && old.expandable && p.level == old.level && p.name == old.name
}

// setOwn sends obj one of the setters that its class may implement by
// ffi.Stub to hear an assistive technology ask (discloseSel, focusedSel,
// selectSel, valueSel), through NSAccessibilityElement's own implementation:
// sending it to obj would only record the call.
func setOwn(obj darwin.ID, sel string, args ...uintptr) {
	s := uintptr(darwin.Sel(sel))
	imp := ffi.Call(darwin.Func("class_getMethodImplementation"), uintptr(darwin.Class("NSAccessibilityElement")), s)
	ffi.Call(imp, append([]uintptr{uintptr(obj), s}, args...)...)
}

func b2u(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// roleDescription is what the system calls an element of the role and
// subrole, in the user's language: "dialog".
func roleDescription(role, subrole string) string {
	fn := darwin.Func("NSAccessibilityRoleDescription")
	if fn == 0 {
		return ""
	}
	return darwin.ID(ffi.Call(fn, uintptr(darwin.String(role)), uintptr(darwin.String(subrole)))).GoString()
}

// announcement is what VoiceOver should say for an element given props
// p, its last props being old (nil when it is new): an alert's text when
// it appears or changes, or "". VoiceOver does not read new elements by
// itself, so a toast must be announced.
func announcement(n *Node, old, p *axProps) string {
	if n.Role != RoleAlert || p.label == "" || old != nil && old.label == p.label {
		return ""
	}
	return p.label
}

// NSAccessibilityPriorityLevel values.
const (
	axPriorityMedium = 50
	axPriorityHigh   = 90
)

// Announce asks VoiceOver to say text, without moving the focus: a
// status change such as "3 files copied". p says whether it waits for
// what is being read (Polite: NSAccessibilityPriorityMedium) or
// interrupts it (Assertive: NSAccessibilityPriorityHigh). Text is
// trimmed of space and cut to 1024 bytes; empty text is ignored. win is
// not used: macOS announces for the application. Call it on the main
// thread.
func (a *Adapter) Announce(win uint32, text string, p Politeness) {
	text = announceText(text)
	if a.closed || text == "" {
		return
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	prio := axPriorityMedium
	if p == Assertive {
		prio = axPriorityHigh
	}
	announce(text, prio)
}

// announce asks VoiceOver to say msg at priority prio
// (NSAccessibilityPriorityLevel); high interrupts what it says.
func announce(msg string, prio int) {
	fn := darwin.Func("NSAccessibilityPostNotificationWithUserInfo")
	app := darwin.Class("NSApplication").Send("sharedApplication")
	if fn == 0 || app == 0 || msg == "" {
		return
	}
	info := darwin.Class("NSMutableDictionary").Send("dictionary")
	info.Send("setObject:forKey:", darwin.String(msg), darwin.String("AXAnnouncementKey"))
	info.Send("setObject:forKey:", darwin.Class("NSNumber").Send("numberWithInteger:", prio), darwin.String("AXPriorityKey"))
	ffi.Call(fn, uintptr(app), uintptr(darwin.String("AXAnnouncementRequested")), uintptr(info))
}

func nsString(s string) darwin.ID {
	if s == "" {
		return 0
	}
	return darwin.String(s)
}

func number(v float64) darwin.ID {
	return darwin.Class("NSNumber").Send("numberWithDouble:", v)
}

func nsArray(ids []darwin.ID) darwin.ID {
	if len(ids) == 0 {
		return darwin.Class("NSArray").Send("array")
	}
	return darwin.Class("NSArray").Send("arrayWithObjects:count:", unsafe.Pointer(&ids[0]), len(ids))
}

// post sends an NSAccessibility notification about obj.
func post(obj darwin.ID, name string) {
	if fn := darwin.Func("NSAccessibilityPostNotification"); fn != 0 && obj != 0 {
		ffi.Call(fn, uintptr(obj), uintptr(darwin.String(name)))
	}
}

// syncDialog gives the view's NSWindow the AXDialog subrole and the
// modal flag while the tree's root is a modal dialog window
// (dialogWindow), so VoiceOver announces it as a dialog, and gives back
// the standard window subrole when it no longer is.
func (a *Adapter) syncDialog(w *axWindow, root *Node) {
	on := dialogWindow(root)
	if on == w.dialog {
		return
	}
	nsw := w.view.Send("window")
	if nsw == 0 {
		return
	}
	w.dialog = on
	sub := "AXStandardWindow"
	if on {
		sub = "AXDialog"
	}
	nsw.Send("setAccessibilitySubrole:", nsString(sub))
	nsw.Send("setAccessibilityModal:", on)
}
