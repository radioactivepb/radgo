//go:build darwin

package tray

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"runtime"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Tray is a status item in the macOS menu bar. New, the setters, Poll
// and Close must run on the main thread, inside a running NSApplication;
// SetMenu and CloseMenu may be called from any goroutine.
type Tray struct {
	o    Options // used on the main thread only
	item objc.ID // NSStatusItem
	sink *objc.Collector
	// delegate is the delegate of the root menus and the target of their
	// items; 0 if its class could not be made.
	delegate objc.ID
	events   *menuEvents // nil without OnMenu

	// mu guards the menu and its maps. SetMenu on any goroutine takes it,
	// so nothing done while it is held waits for the main thread.
	mu      sync.Mutex
	closed  bool // written on the main thread
	menu    menuSync
	root    objc.ID           // the status item's NSMenu, or 0
	items   map[int]*MenuItem // menu item tag -> item (the tray's copies)
	parents map[int][]*MenuItem
	natives map[*MenuItem]objc.ID // the copy -> its NSMenuItem
	// nextTag is the last tag given out. It keeps counting across
	// SetMenu, so a tag never names two items (#376, as #339 for SNI).
	nextTag int
	// old has the items of earlier menus, for a click that was still
	// queued when SetMenu ran.
	old replaced[int, chosen]

	// openMu guards what AppKit's calls leave. The main thread waits for
	// each of those calls, so it is never held while a message is sent
	// that may wait for the main thread.
	openMu sync.Mutex
	open   objc.ID // the root menu while it is open, retained
	picked []int   // tags chosen, for Poll
}

// chosen is an item of a menu and the items beside it.
type chosen struct {
	item     *MenuItem
	siblings []*MenuItem
}

// newMaps starts the maps of a new menu and keeps the last one's items.
func (t *Tray) newMaps() {
	last := make(map[int]chosen, len(t.items))
	for tag, it := range t.items {
		it.Image = nil // a click needs no picture
		last[tag] = chosen{it, t.parents[tag]}
	}
	t.old.add(last)
	t.items = map[int]*MenuItem{}
	t.parents = map[int][]*MenuItem{}
	t.natives = map[*MenuItem]objc.ID{}
}

// The class of a Tray's delegate object, and its action for a chosen
// menu item.
const (
	delegateName = "RadlibTrayMenuDelegate"
	itemAction   = "radlibTrayItem:"
)

var (
	delegateOnce  sync.Once
	delegateClass objc.ID

	traysMu sync.Mutex
	trays   = map[objc.ID]*Tray{} // by delegate object
)

func trayOf(delegate objc.ID) *Tray {
	traysMu.Lock()
	defer traysMu.Unlock()
	return trays[delegate]
}

// menuDelegateClass defines the delegate class, once for the process,
// and returns it, or 0 if it cannot.
//
// Its methods are ffi callbacks. The main thread waits while each runs,
// on another goroutine: they read what they were given, leave word and
// return. They must not wait for the main thread or message AppKit on its
// behalf, and they take no lock but openMu and traysMu.
func menuDelegateClass() objc.ID {
	delegateOnce.Do(func() {
		super := objc.Class("NSObject")
		allocate := objc.Func("objc_allocateClassPair")
		add := objc.Func("class_addMethod")
		register := objc.Func("objc_registerClassPair")
		dispose := objc.Func("objc_disposeClassPair")
		if super == 0 || allocate == 0 || add == 0 || register == 0 || dispose == 0 {
			return
		}
		name := ffi.CString(delegateName)
		cls := ffi.Call(allocate, uintptr(super), uintptr(unsafe.Pointer(&name[0])), 0)
		runtime.KeepAlive(name)
		if cls == 0 {
			return
		}
		types := ffi.CString("v@:@") // void, self, _cmd, one object
		defer runtime.KeepAlive(types)
		var made []*ffi.Callback // never freed once the class exists
		for _, m := range []struct {
			sel string
			f   func(*Tray, objc.ID)
		}{
			{"menuWillOpen:", (*Tray).menuWillOpen},
			{"menuDidClose:", (*Tray).menuDidClose},
			{itemAction, (*Tray).choose},
		} {
			f := m.f
			cb, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
				if t := trayOf(objc.ID(a.Int(0))); t != nil {
					f(t, objc.ID(a.Int(2)))
				}
			})
			if err == nil {
				made = append(made, cb)
			}
			if err != nil || ffi.Call(add, cls, uintptr(objc.Sel(m.sel)), cb.Addr(), uintptr(unsafe.Pointer(&types[0])))&0xff == 0 {
				for _, cb := range made {
					cb.Free()
				}
				ffi.Call(dispose, cls)
				return
			}
		}
		ffi.Call(register, cls)
		delegateClass = objc.ID(cls)
	})
	return delegateClass
}

// menuWillOpen takes AppKit's word that a root menu opens.
func (t *Tray) menuWillOpen(menu objc.ID) {
	t.noteOpen(menu.Retain())
	t.events.push(true)
}

// menuDidClose takes AppKit's word that it has closed.
func (t *Tray) menuDidClose(objc.ID) {
	t.noteOpen(0)
	t.events.push(false)
}

func (t *Tray) noteOpen(menu objc.ID) {
	t.openMu.Lock()
	old := t.open
	t.open = menu
	t.openMu.Unlock()
	old.Release()
}

// choose takes the action of a chosen menu item. The tag is read now: a
// SetMenu that changes the item before Poll runs gives it another one.
func (t *Tray) choose(sender objc.ID) {
	tag := int(sender.SendUint("tag"))
	t.openMu.Lock()
	defer t.openMu.Unlock()
	t.picked = append(t.picked, tag)
}

// CloseMenu closes the menu if it is open, and else does nothing. It may
// be called from any goroutine and returns at once.
//
// Experimental: new in 0.6.
func (t *Tray) CloseMenu() {
	t.openMu.Lock()
	defer t.openMu.Unlock()
	if t.open == 0 {
		return
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	// openMu keeps the menu retained until the message holds it.
	later(t.open, objc.Sel("cancelTracking"))
}

// later has the main thread send sel to target from its run loop, also
// while a menu is open. It does not wait.
func later(target objc.ID, sel objc.SEL) {
	modes := objc.Class("NSArray").Send("arrayWithObject:", objc.Global("kCFRunLoopCommonModes"))
	target.Send("performSelectorOnMainThread:withObject:waitUntilDone:modes:", sel, objc.ID(0), false, modes)
}

// sendLater has the main thread send [target sel arg], in the order of
// the calls, through an NSInvocation. arg is an objc.ID, int or bool.
func sendLater(target objc.ID, sel string, arg any) {
	s := objc.Sel(sel)
	inv := objc.Class("NSInvocation").Send("invocationWithMethodSignature:",
		target.Send("methodSignatureForSelector:", s))
	if inv == 0 {
		return
	}
	inv.Send("setSelector:", s)
	inv.Send("setTarget:", target)
	// As wide as any of the arguments: a BOOL is its low byte.
	v := new(uintptr)
	switch a := arg.(type) {
	case objc.ID:
		*v = uintptr(a)
	case int:
		*v = uintptr(a)
	case bool:
		if a {
			*v = 1
		}
	}
	inv.Send("setArgument:atIndex:", unsafe.Pointer(v), 2) // after self and _cmd
	runtime.KeepAlive(v)
	inv.Send("retainArguments") // the target and the objects
	later(inv, objc.Sel("invoke"))
}

// New adds a status item to the menu bar. A nil o means all defaults.
// New keeps a copy of *o; changing it afterwards has no effect. ctx is
// accepted for symmetry with the other platforms; creating the item
// does no waiting I/O.
func New(_ context.Context, o *Options) (*Tray, error) {
	if o == nil {
		o = &Options{}
	}
	if err := objc.Framework("AppKit"); err != nil {
		return nil, ErrUnavailable
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	bar := objc.Class("NSStatusBar").Send("systemStatusBar")
	if bar == 0 {
		return nil, ErrUnavailable
	}
	t := &Tray{o: *o, sink: objc.NewCollector()}
	t.item = bar.Send("statusItemWithLength:", float64(-1)).Retain() // NSVariableStatusItemLength
	if t.item == 0 {
		return nil, errors.New("tray: could not create the status item")
	}
	// Without the class, OnMenu and CloseMenu do nothing and a changed
	// menu is always built anew.
	if cls := menuDelegateClass(); cls != 0 {
		t.delegate = cls.Send("alloc").Send("init")
	}
	if t.delegate != 0 {
		t.menu.inPlace = true
		t.events = newMenuEvents(o.OnMenu)
		traysMu.Lock()
		trays[t.delegate] = t
		traysMu.Unlock()
	}
	t.refreshIcon()
	t.SetTooltip(o.Tooltip)
	if o.Status == Passive {
		t.item.Send("setVisible:", false)
	}
	t.mu.Lock()
	t.show(copyMenu(o.Menu), true)
	t.mu.Unlock()
	return t, nil
}

func (t *Tray) button() objc.ID { return t.item.Send("button") }

func (t *Tray) refreshIcon() {
	if t.closed {
		return // the status item is released
	}
	b := t.button()
	img := t.o.Image
	if t.o.Status == NeedsAttention && t.o.AttentionImage != nil {
		img = t.o.AttentionImage
	}
	if ns := nsImage(img, 18); ns != 0 {
		ns.Send("setTemplate:", t.o.Template)
		b.Send("setImage:", ns)
		b.Send("setTitle:", objc.String(""))
	} else {
		b.Send("setImage:", objc.ID(0))
		title := t.o.Title
		if title == "" {
			title = t.o.ID
		}
		b.Send("setTitle:", objc.String(title))
	}
}

// nsImage converts img to an autoreleased NSImage sized to points tall.
func nsImage(img image.Image, points float64) objc.ID {
	if img == nil {
		return 0
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return 0
	}
	ns := objc.Class("NSImage").Send("alloc").Send("initWithData:", objc.Data(buf.Bytes()))
	if ns == 0 {
		return 0
	}
	b := img.Bounds()
	w := points
	if b.Dy() > 0 {
		w = points * float64(b.Dx()) / float64(b.Dy())
	}
	ns.Send("setSize:", objc.Size{W: w, H: points})
	return ns.Send("autorelease")
}

// Close removes the status item. No callback starts after it.
func (t *Tray) Close() error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.CloseMenu() // an open menu would go on without its target
	t.closed = true
	t.events.close()
	traysMu.Lock()
	delete(trays, t.delegate)
	traysMu.Unlock()
	t.root.Send("setDelegate:", objc.ID(0))
	t.noteOpen(0)
	t.openMu.Lock()
	t.picked = nil
	t.openMu.Unlock()
	objc.Class("NSStatusBar").Send("systemStatusBar").Send("removeStatusItem:", t.item)
	t.item.Release()
	t.sink.Free()
	t.delegate.Release()
	t.delegate = 0
	return nil
}

// SetTitle changes the title, shown when there is no image.
func (t *Tray) SetTitle(title string) {
	t.o.Title = title
	t.refreshIcon()
}

// SetIcon does nothing visible on macOS, which has no icon themes,
// except dropping the image so the title shows.
func (t *Tray) SetIcon(name string) {
	t.o.Icon, t.o.Image = name, nil
	t.refreshIcon()
}

// SetImage changes the icon. Template marks a monochrome image that
// macOS tints for the menu bar.
func (t *Tray) SetImage(img image.Image, template bool) {
	t.o.Image, t.o.Template = img, template
	t.refreshIcon()
}

// SetAttention changes the image shown in the NeedsAttention state.
//
// Experimental: not seen on a real desktop, and there is no way to say
// whether the picture is a macOS template.
func (t *Tray) SetAttention(name string, img image.Image) {
	t.o.AttentionIcon, t.o.AttentionImage = name, img
	t.refreshIcon()
}

// SetTooltip changes the tooltip text.
func (t *Tray) SetTooltip(text string) {
	if t.closed {
		return
	}
	t.o.Tooltip = text
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	t.button().Send("setToolTip:", objc.String(text))
}

// SetStatus changes the item's state: Passive hides it, NeedsAttention
// shows the attention image.
//
// Experimental: not seen on a real desktop, and Passive hides the icon
// altogether on Windows and macOS.
func (t *Tray) SetStatus(s Status) {
	if t.closed {
		return
	}
	t.o.Status = s
	t.item.Send("setVisible:", s != Passive)
	t.refreshIcon()
}

// SetMenu replaces the menu. The items are copied now.
//
// It may be called from any goroutine. A menu of the same shape as the
// one shown changes its items where they are, also while it is open.
// Another one shows the next time the menu opens; given on another
// goroutine than the main thread's, it waits for Poll (see "An open
// menu" in the package doc).
func (t *Tray) SetMenu(items []*MenuItem) {
	c := copyMenu(items)
	pool := objc.PoolPush() // also locks this goroutine to its thread
	defer objc.PoolPop(pool)
	main := objc.Class("NSThread").SendBool("isMainThread")
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.show(c, main)
	}
}

// show shows the tray's copy c as t.menu says. main says that the caller
// is on the main thread. mu is held.
func (t *Tray) show(c []*MenuItem, main bool) {
	was := t.menu.shown
	switch t.menu.set(c, main) {
	case menuBuild:
		t.newMaps()
		if len(c) == 0 {
			t.root = 0
			t.item.Send("setMenu:", objc.ID(0))
			b := t.button()
			b.Send("setTarget:", t.sink.ID())
			b.Send("setAction:", t.sink.Sel())
			return
		}
		t.root = t.buildMenu(c)
		if t.delegate != 0 {
			t.root.Send("setDelegate:", t.delegate)
		}
		t.item.Send("setMenu:", t.root)
	case menuChange:
		natives := t.natives
		t.newMaps()
		send := sendLater
		if main {
			send = func(mi objc.ID, sel string, arg any) { mi.Send(sel, arg) }
		}
		t.changeItems(was, c, natives, send)
	}
}

// add enters the item c, one of items, under a new tag, with its
// NSMenuItem.
func (t *Tray) add(c *MenuItem, items []*MenuItem, mi objc.ID) int {
	t.nextTag++
	t.items[t.nextTag] = c
	t.parents[t.nextTag] = items
	t.natives[c] = mi
	return t.nextTag
}

// setItem gives the NSMenuItem mi all that c says, through send.
func setItem(mi objc.ID, c *MenuItem, tag int, send func(objc.ID, string, any)) {
	state := 0
	if c.Check != NoCheck && c.Checked {
		state = 1
	}
	send(mi, "setTitle:", objc.String(plainLabel(c.Label)))
	send(mi, "setEnabled:", !c.Disabled)
	send(mi, "setHidden:", c.Hidden)
	send(mi, "setState:", state)
	send(mi, "setImage:", nsImage(c.Image, 16))
	send(mi, "setTag:", tag)
}

// changeItems gives the NSMenuItems of the menu was the items of c, which
// has the same shape.
func (t *Tray) changeItems(was, c []*MenuItem, natives map[*MenuItem]objc.ID, send func(objc.ID, string, any)) {
	old := macItems(was)
	for i, it := range macItems(c) {
		if it.Separator {
			continue
		}
		mi := natives[old[i]]
		setItem(mi, it, t.add(it, c, mi), send)
		t.changeItems(old[i].Submenu, it.Submenu, natives, send)
	}
}

func (t *Tray) buildMenu(items []*MenuItem) objc.ID {
	menu := objc.Class("NSMenu").Send("alloc").Send("init").Send("autorelease")
	menu.Send("setAutoenablesItems:", false)
	target, action := t.sink.ID(), t.sink.Sel()
	if t.delegate != 0 {
		target, action = t.delegate, objc.Sel(itemAction)
	}
	now := func(mi objc.ID, sel string, arg any) { mi.Send(sel, arg) }
	for _, c := range items {
		if c.Separator {
			if !c.Hidden {
				menu.Send("addItem:", objc.Class("NSMenuItem").Send("separatorItem"))
			}
			continue
		}
		mi := objc.Class("NSMenuItem").Send("alloc").Send("initWithTitle:action:keyEquivalent:",
			objc.String(""), action, objc.String("")).Send("autorelease")
		mi.Send("setTarget:", target)
		setItem(mi, c, t.add(c, items, mi), now)
		if len(c.Submenu) > 0 {
			mi.Send("setSubmenu:", t.buildMenu(c.Submenu))
		}
		menu.Send("addItem:", mi)
	}
	return menu
}

// Poll runs the callbacks for clicks since the last call, and shows a
// menu that SetMenu left for it. Call it from the main thread's event
// loop, regularly: nothing else calls it, and until it runs, clicks wait
// in a queue (see the package doc).
func (t *Tray) Poll() {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	for _, sender := range t.sink.Drain() {
		isItem := sender.SendBool("isKindOfClass:", objc.Class("NSMenuItem"))
		tag := int(sender.SendUint("tag"))
		sender.Release()
		if t.closed { // by an earlier callback
			continue
		}
		if !isItem {
			if t.o.OnActivate != nil {
				t.o.OnActivate()
			}
			continue
		}
		t.click(tag)
	}
	t.openMu.Lock()
	picked := t.picked
	t.picked = nil
	t.openMu.Unlock()
	for _, tag := range picked {
		t.click(tag)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.menu.take(); ok && !t.closed {
		t.show(c, true)
	}
}

func (t *Tray) click(tag int) {
	t.mu.Lock()
	unlock := sync.OnceFunc(t.mu.Unlock)
	defer unlock()
	if t.closed {
		return
	}
	it, sibs := t.items[tag], t.parents[tag]
	if it == nil {
		c, _ := t.old.find(tag)
		it, sibs = c.item, c.siblings
	}
	if it == nil {
		return
	}
	type toggled struct {
		f  func(bool)
		on bool
	}
	var toggles []toggled
	switch it.Check {
	case Checkbox:
		it.Checked = !it.Checked
		toggles = append(toggles, toggled{it.OnToggle, it.Checked})
	case Radio:
		if !it.Checked {
			i := 0
			for sibs[i] != it {
				i++
			}
			lo, hi := i, i
			for lo > 0 && sibs[lo-1].Check == Radio {
				lo--
			}
			for hi+1 < len(sibs) && sibs[hi+1].Check == Radio {
				hi++
			}
			for _, s := range sibs[lo : hi+1] {
				if s.Checked {
					s.Checked = false
					toggles = append(toggles, toggled{s.OnToggle, false})
				}
			}
			it.Checked = true
			toggles = append(toggles, toggled{it.OnToggle, true})
		}
	}
	if len(toggles) > 0 {
		t.syncChecks(t.item.Send("menu"))
	}
	unlock() // the callbacks may call SetMenu
	for _, tg := range toggles {
		if tg.f != nil {
			tg.f(tg.on)
		}
	}
	if it.OnClick != nil {
		it.OnClick()
	}
}

// syncChecks updates the menu's check marks from the tray's copies.
func (t *Tray) syncChecks(menu objc.ID) {
	for _, mi := range menu.Send("itemArray").Items() {
		if it := t.items[int(mi.SendUint("tag"))]; it != nil && it.Check != NoCheck {
			state := 0
			if it.Checked {
				state = 1
			}
			mi.Send("setState:", state)
		}
		if sub := mi.Send("submenu"); sub != 0 {
			t.syncChecks(sub)
		}
	}
}
