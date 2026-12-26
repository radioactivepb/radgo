//go:build darwin

package window

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"time"
	"unicode/utf8"
	"unsafe"

	"git.radon.win/radon/radgo/internal/nsevent"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/mainloop"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// AppKit must be driven from the process's main thread. Locking the
// main goroutine to it here, before main runs, is the only reliable way;
// NewApp must therefore be called from the main goroutine.
func init() { runtime.LockOSThread() }

func newBackend(a *App) (backend, error) { return cocoaOrNil(newCocoa(a)) }

// cocoaOrNil keeps a nil concrete pointer out of the backend interface:
// App.Close and App.Post ask "a.be != nil" before they call it, and a
// nil *cocoaBackend in the interface is not nil (#265). It is what
// x11OrNil and waylandOrNil are on Linux.
func cocoaOrNil(b *cocoaBackend, err error) (backend, error) {
	if err != nil {
		return nil, err
	}
	return b, nil
}

// The macOS backend never lets C call back into Go. Instead it:
//   - pulls events with -[NSApplication nextEventMatchingMask:...] and
//     translates them before handing them to -sendEvent:;
//   - polls each window's size, scale and key status after events, and
//     when AppKit tells of a change (observeWindow);
//   - points the close button and the menu items that need the app
//     (Quit, Close and the app's own, menu_darwin.go) at an
//     NSMutableArray with action addObject:, so a click appends the
//     sender to the array, which wait inspects;
//   - shows frames by setting an IOSurface as the content view's layer
//     contents, and paces Present by the screen's refreshes, or a timer
//     where macOS doesn't tell of them (cocoaclock_darwin.go).
//
// Known limits: AppKit runs its own loop while a window is being moved
// or live-resized, so content is not redrawn until the mouse goes up.
// Input methods work only in windows that called EnableTextInput (see
// ime_darwin.go); elsewhere dead keys work through UCKeyTranslate.
type cocoaBackend struct {
	app     *App
	nsapp   darwin.ID
	mode    darwin.ID // NSDefaultRunLoopMode
	actions darwin.ID // NSMutableArray that action senders are added to
	windows []*cocoaWindow
	menus   menuState // the main menu (menu_darwin.go)

	keys         darwin.KeyTranslator
	flags        uint64
	mods         Mods
	keysDown     []uint16
	sheetKey     uint16 // code + 1 of the key last pressed in a native sheet, until its release
	kbFocus      *cocoaWindow
	cursorHidden bool
	plock        cocoaLock            // pointer lock and custom cursors (cocoapointerlock_darwin.go)
	fileCursors  map[string]darwin.ID // the system's, by folder name (cocoacursor_darwin.go)
	primary      string
	desk         *cocoaDesktop
	dnd          dndState
	edge         edgePress      // a press on the resize border, not reported yet
	hold         edgeDrag       // a press on the resize border, for the drags after it
	sizing       edgeDrag       // a resize by the border
	sizeTx       bool           // a CATransaction is open since a step of it
	lastMouse    darwin.ID      // retained: the last press or drag, for StartDrag
	wakeEv       darwin.ID      // retained: the wake event the stub posts
	secure       secureInput    // secure event input for password fields (ime_darwin.go)
	screenNote   darwin.ID      // the screen-change notification's name (cocoamonitor_darwin.go)
	pen          macPen         // pen and trackpad pinch (cocoatouch_darwin.go)
	delegate     appDelegate    // NSApp's delegate, for ReopenEvent (cocoaapp_darwin.go)
	loop         *mainloop.Loop // work for this thread from other goroutines (widget/print)

	renderers  renderDisplays[render.Display]
	renderWake chan struct{} // a Renderer may be ready (cocoarender_darwin.go)

	restoreTabbing bool // AppOptions.NoSystemTabs turned window tabbing off
}

func newCocoa(a *App) (*cocoaBackend, error) {
	if err := darwin.Load(); err != nil {
		return nil, err
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	b := &cocoaBackend{app: a, renderWake: make(chan struct{}, 1)}
	// Before the application and its menus exist: AppKit reads this as
	// it sets them up.
	b.applyAppOptions() // cocoaappoptions_darwin.go
	b.nsapp = darwin.Class("NSApplication").Send("sharedApplication")
	if b.nsapp == 0 {
		return nil, errors.New("window: no NSApplication")
	}
	b.nsapp.Send("setActivationPolicy:", 0) // regular app: Dock icon and menu bar
	b.mode = darwin.Global("NSDefaultRunLoopMode")
	if b.mode == 0 {
		b.mode = darwin.String("kCFRunLoopDefaultMode").Retain()
	}
	b.actions = darwin.Alloc("NSMutableArray")
	b.secure = newSecureEventInput()
	b.menus.init(b)
	b.observeScreens()
	// AppKit calls the content view's stub methods (drag and drop, text
	// from the Character Viewer) from inside nextEventMatchingMask, which
	// keeps waiting afterwards; posting the wake event ends the wait so
	// pollState turns the recorded calls into events straight away.
	b.wakeEv = b.wakeEvent().Retain()
	darwin.NotifyRecorded(b.nsapp, "postEvent:atStart:", b.wakeEv)
	b.setAppDelegate()
	b.nsapp.Send("finishLaunching")
	b.setQuitHandler() // after AppKit has installed its own
	b.nsapp.Send("activateIgnoringOtherApps:", true)
	b.loop = mainloop.Open(b.wake, b.runModal)
	return b, nil
}

// wake posts an application-defined event, which ends
// nextEventMatchingMask's wait. postEvent:atStart: may be called from
// any thread.
func (b *cocoaBackend) wake() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	b.nsapp.Send("postEvent:atStart:", b.wakeEvent(), false)
}

// wakeEvent returns a new autoreleased application-defined event.
func (b *cocoaBackend) wakeEvent() darwin.ID {
	return darwin.Class("NSEvent").Send("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:",
		uint64(evAppDefined), darwin.Point{}, uint64(0), 0.0, 0, darwin.ID(0), 0, 0, 0)
}

func (b *cocoaBackend) close() {
	defer darwin.PoolPop(darwin.PoolPush())
	b.loop.Close()
	b.commitSize()
	b.renderers.close()
	b.secure.set(false)
	b.closePointerLock()
	b.closeAppDelegate()
	if b.dnd.out != nil {
		b.endSession()
	}
	b.forgetDrop()
	darwin.NotifyRecorded(0, "", 0)
	if b.wakeEv != 0 {
		b.wakeEv.Release()
		b.wakeEv = 0
	}
	if b.lastMouse != 0 {
		b.lastMouse.Release()
		b.lastMouse = 0
	}
	b.menus.close()
	b.restoreAppOptions()
	if b.screenNote != 0 {
		darwin.Class("NSNotificationCenter").Send("defaultCenter").Send("removeObserver:", b.actions)
	}
	b.actions.Release()
}

// --- the loop ---

const (
	evLeftDown      = 1
	evLeftUp        = 2
	evRightDown     = 3
	evRightUp       = 4
	evMouseMoved    = 5
	evLeftDragged   = 6
	evRightDragged  = 7
	evMouseEntered  = 8
	evMouseExited   = 9
	evKeyDown       = 10
	evKeyUp         = 11
	evFlagsChanged  = 12
	evScrollWheel   = 22
	evOtherDown     = 25
	evOtherUp       = 26
	evOtherDragged  = 27
	evSystemDefined = 14 // among them global shortcuts
	evAppDefined    = 15 // posted by wake
)

// drain handles the events in the queue, waiting until date for the
// first. It stops after an event that gave a window a new size, for the
// app to paint that before the next.
func (b *cocoaBackend) drain(date darwin.ID) {
	for {
		ev := b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:",
			b.eventMask(), date, b.mode, true)
		if ev == 0 {
			return
		}
		b.handle(ev)
		if b.sizeTx {
			return
		}
		date = darwin.Class("NSDate").Send("distantPast")
	}
}

func (b *cocoaBackend) wait(timeout time.Duration) error {
	b.commitSize() // the app has painted, if it was going to
	if b.finishOwnDrag() {
		timeout = 0 // its events are queued
	}
	if b.settleDrop() {
		timeout = 0
	}
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	b.startQuitGrace()
	for {
		pool := darwin.PoolPush()
		// Wait for the first event, no longer than the timeout, the next
		// frame a window is waiting for or the end of a drag's rest; then
		// drain the queue.
		limit := timeout
		if timeout > 0 {
			limit = max(time.Until(deadline), 0)
		}
		for _, cw := range b.windows {
			if cw.pace.waiting {
				if d := cw.pace.left(&cw.clock, refreshTime()); limit < 0 || d < limit {
					limit = d
				}
			}
		}
		if d := b.sheetWait(); d >= 0 && (limit < 0 || d < limit) {
			limit = d
		}
		if o := b.dnd.own; o != nil && !o.restAt.IsZero() {
			if d := max(time.Until(o.restAt), 0); limit < 0 || d < limit {
				limit = d
			}
		}
		if b.loop.Pending() {
			limit = 0 // its wake may have gone by in the last drain
		}
		date := darwin.Class("NSDate").Send("distantPast")
		switch {
		case limit < 0:
			date = darwin.Class("NSDate").Send("distantFuture")
		case limit > 0:
			date = darwin.Class("NSDate").Send("dateWithTimeIntervalSinceNow:", limit.Seconds())
		}
		b.drain(date)
		b.shareAtRest()
		b.loop.Run()
		held := b.sizing.win != nil && b.sizing.win.waitsForFrame()
		b.pollState()
		if held && b.sizing.win != nil && !b.sizing.win.waitsForFrame() {
			// The drags that eventMask held back. An app that paints
			// all the time would wait for its next frame again before
			// they had a turn.
			b.drain(darwin.Class("NSDate").Send("distantPast"))
			// The new size goes to the app with this frame, or it would
			// paint the old one for a window that has the new.
			for _, cw := range b.windows {
				cw.sync()
			}
		}
		b.finishOwnDrag()
		b.settleDrop()
		b.endIgnoredQuit()
		darwin.PoolPop(pool)
		// App.Post's wake-up event only ends the wait if the posted
		// events are queued, as the other backends do (#195).
		b.app.takePosted()
		if timeout == 0 || len(b.app.queue) > 0 || b.app.frameDue() || b.app.nothingToWaitFor() {
			return nil
		}
		if timeout > 0 && !time.Now().Before(deadline) {
			return nil
		}
		b.commitSize() // nothing to paint
	}
}

// pollState reports changes AppKit made without telling us: sizes,
// scales, key window, frame timers and clicked close buttons or menus.
func (b *cocoaBackend) pollState() {
	var key *cocoaWindow
	b.pollSheets()
	for _, cw := range b.windows {
		cw.sync()
		if cw.win.SendBool("isKeyWindow") {
			key = cw
		}
	}
	if key != b.kbFocus {
		if old := b.kbFocus; old != nil {
			n := len(b.app.queue)
			for len(b.keysDown) > 0 {
				b.keyEvent(old, b.keysDown[len(b.keysDown)-1], false, false, 0)
			}
			b.app.loseKeys(n)
			b.mods, b.flags = 0, 0
			b.keys.Reset()
			old.unlockPointer() // the lock ends with the key window
			old.w.focused = false
			b.app.push(FocusEvent{old.w, false})
		}
		b.kbFocus = key
		if b.desk != nil {
			b.desk.refresh() // in case no notification came (see observeLook)
		}
		if key != nil {
			key.w.focused = true
			b.app.push(FocusEvent{key.w, true})
		}
	}
	b.updateSecureInput()
	for _, cw := range b.windows {
		cw.pollSources()
	}
	b.checkGrab()
	b.drainStub() // the screen's refreshes too
	for _, cw := range b.windows {
		cw.pollPace()
		cw.pollRender()
	}
	n := int(b.actions.SendUint("count"))
	for i := 0; i < n; i++ {
		sender := b.actions.Send("objectAtIndex:", i)
		if b.menus.chosen(sender) {
			continue
		}
		if b.isScreenNote(sender) {
			for _, cw := range b.windows {
				cw.readInterval()
			}
			b.app.push(MonitorEvent{})
			continue
		}
		for _, cw := range b.windows {
			if sender == cw.closeBtn {
				b.app.push(CloseEvent{cw.w})
			}
		}
	}
	if n > 0 {
		b.actions.Send("removeAllObjects")
	}
	// After the senders: a menu built again forgets the old items.
	b.menus.update()
}

// modalEnded brings the input state back in step after AppKit ran a
// loop of its own that handle saw nothing of (a file panel's runModal).
// That loop took the key-ups, the flags-changed and the mouse-ups of
// whatever was held when it began: the Command and O of the shortcut
// that opened the panel stayed in keysDown, and b.mods kept ModSuper, so
// the next click was a Command-click and the next press of Command a
// release (#262). pollState does not catch it: the key window is the
// same before and after.
//
// Every key and button the app saw pressed is released, as when the key
// window changes, and the modifiers are read from the system, since a
// modifier may still be held. One that is has been reported released;
// its real release then finds it not in keysDown and is not reported
// again.
func (b *cocoaBackend) modalEnded() {
	if cw := b.kbFocus; cw != nil {
		n := len(b.app.queue)
		for len(b.keysDown) > 0 {
			b.keyEvent(cw, b.keysDown[len(b.keysDown)-1], false, false, 0)
		}
		b.app.loseKeys(n)
	}
	b.keysDown = b.keysDown[:0]
	b.keys.Reset()
	b.flags = darwin.Class("NSEvent").SendUint("modifierFlags") // the keys down now
	b.mods = modsFromFlags(b.flags)
	b.edge, b.hold = edgePress{}, edgeDrag{}
	b.forgetEdgeDrag()
	if o := b.dnd.own; o != nil && o.end == DragEndUnknown && b.buttonsDown(0)&1 == 0 {
		b.endOwnDrag(DragEndCancelled) // that loop took its mouse-up
	}
	sp := darwin.Class("NSEvent").SendPoint("mouseLocation")
	for _, cw := range b.windows {
		if len(cw.held) == 0 {
			continue
		}
		x, y, inside := cw.screenPos(sp)
		for i := len(cw.held) - 1; i >= 0; i-- {
			b.app.push(ButtonEvent{cw.w, cw.held[i], false, x, y, b.mods})
		}
		cw.held = cw.held[:0]
		cw.ups.add(b.app, false, sp)
		if !inside && cw.inContent {
			cw.leave()
		}
	}
}

func (b *cocoaBackend) windowFor(ns darwin.ID) *cocoaWindow {
	if ns == 0 {
		return nil
	}
	for _, cw := range b.windows {
		if cw.win == ns {
			return cw
		}
	}
	return nil
}

func (b *cocoaBackend) handle(ev darwin.ID) {
	typ := ev.SendUint("type")
	if typ == evAppDefined {
		return // only there to end the wait
	}
	if typ == evSystemDefined {
		nsevent.Pass(uintptr(ev)) // a global shortcut's, maybe (#596)
	}
	cw := b.windowFor(ev.Send("window"))
	if cw == nil && b.nativeKeys(ev, typ) {
		return
	}
	if cw != nil && cw.w.hidden {
		cw = nil // AppKit still had an event for it
	}
	if cw != nil && typ == evKeyDown {
		b.menus.setNative(false) // pollState may not have seen it close yet
	}
	// Not the mouse-up that watchRelease made: it says no key is down.
	if isPointer(typ) && !(typ == evLeftUp && int(ev.SendUint("eventNumber")) == watchNumber) {
		b.syncModifiers(ev.SendUint("modifierFlags"))
	}
	if b.ownDragEvent(ev, typ) || b.edgeDragEvent(ev, typ) {
		return
	}
	if b.tabletAndGestures(cw, ev, typ) {
		if isPress(typ) || typ == evLeftDragged {
			b.sendTracked(ev)
		} else {
			b.nsapp.Send("sendEvent:", ev)
		}
		return
	}
	switch typ {
	case evKeyDown, evKeyUp:
		if b.sheetKey != 0 && b.sheetKey == uint16(ev.SendUint("keyCode"))+1 {
			// The key that closed a sheet, still held, is not for the
			// window behind it.
			if typ == evKeyDown && ev.SendBool("isARepeat") {
				return
			}
			b.sheetKey = 0
		}
		b.syncModifiers(ev.SendUint("modifierFlags"))
		// Command-W goes to the app, not the Close menu item, when the
		// focused window asked for it (Options.HandleCloseKey). Only
		// exactly Command: Shift-, Option- and Control-Command-W keep
		// their menu meanings.
		ownW := b.kbFocus != nil && b.kbFocus.ownCloseKey && b.mods&^(ModCapsLock|ModNumLock) == ModSuper &&
			macKeys[uint16(ev.SendUint("keyCode"))] == KeyW
		// Command keys go to the menu bar first, for the standard
		// items (Hide, Quit, Minimize, Emoji & Symbols), except the app
		// items' key equivalents: those are only shown there and arrive
		// as KeyEvents, so the focused widget sees Command-C before an
		// Edit menu's Copy item does (MenuItem.Shortcut). Without a key
		// window there is no one to deliver them to, so the menu keeps
		// them.
		// While a shortcut is being recorded (SetShortcutCapture) the
		// menu bar gets no key at all, nor the repeats of one the app
		// was given: the recording ends with the press, and a key still
		// held must not then choose an item.
		capture := b.kbFocus != nil && (b.kbFocus.shortcutCapture ||
			typ == evKeyDown && ev.SendBool("isARepeat") && slices.Contains(b.keysDown, uint16(ev.SendUint("keyCode"))))
		if typ == evKeyDown && b.flags&darwin.FlagCommand != 0 && !ownW && !capture {
			appKey := false
			if b.kbFocus != nil {
				// While a dialog is open Command-Q quits like the
				// standard Quit item, unless the app disabled that item
				// or another of its items holds the key (modalQuit). Such a key
				// arrives as a KeyEvent in the dialog's window (#111,
				// #116).
				quit := quitChord(ev.Send("characters").GoString(), ev.Send("charactersIgnoringModifiers").GoString(), b.flags) &&
					(b.kbFocus.w.inModal() || quitForModal(b.menus.plan))
				switch {
				case !quit:
					code := uint16(ev.SendUint("keyCode"))
					appKey = b.menus.appKey(ev, macKey(code, b.keys.TranslatePlain(code)), b.mods, b.flags)
				case modalQuit(b.menus.plan) == quitToApp:
					appKey = true
				default:
					if modalQuit(b.menus.plan) == quitNow && !ev.SendBool("isARepeat") {
						b.menus.quit()
					}
					return
				}
			}
			if !appKey && b.menus.bar.SendBool("performKeyEquivalent:", ev) {
				return
			}
			// AppKit goes to the next window itself, in -sendEvent:,
			// where key events otherwise don't go (#600).
			if !appKey && isCycleKey(uint16(ev.SendUint("keyCode")), ev.Send("charactersIgnoringModifiers").GoString(), b.flags) && b.canCycle() {
				b.nsapp.Send("sendEvent:", ev)
				return
			}
		}
		if cw = b.kbFocus; cw == nil {
			return
		}
		code := uint16(ev.SendUint("keyCode"))
		repeat := typ == evKeyDown && ev.SendBool("isARepeat")
		// Password fields bypass the input method (as NSSecureTextField
		// does): the press is typed with the keyboard layout below.
		if typ == evKeyDown && cw.text != nil && !cw.text.Password && b.flags&darwin.FlagCommand == 0 && !b.optionIsAlt(cw) {
			// The input method sees the press first. While it composes,
			// the press is its own and the app gets IMEEvents instead.
			composing, typed := b.imeKeyDown(cw, ev)
			if composing {
				return
			}
			if b.trackKey(code, true) {
				b.keyEvent(cw, code, true, repeat, 0)
				if typed != "" && printable(typed) && !funcKeyText(typed) {
					b.app.push(TextEvent{cw.w, typed})
				}
			}
			return
		}
		if !b.trackKey(code, typ == evKeyDown) {
			return
		}
		b.keyEvent(cw, code, typ == evKeyDown, repeat, ev)
		return // key events never go to sendEvent: nothing there wants them, and it beeps
	case evFlagsChanged:
		b.flagsChanged(ev)
		return
	case evLeftDown, evRightDown, evOtherDown, evLeftUp, evRightUp, evOtherUp:
		if typ == evLeftDown {
			b.setLastMouse(ev)
		}
		switch typ {
		case evLeftDown:
			b.edge = edgePress{} // its mouse-up got lost; the app knows of neither
			b.hold = edgeDrag{}
			if cw != nil {
				b.hold = cw.holdEdge(ev)
			}
			b.releaseLost(1)
		case evLeftUp:
			b.hold = edgeDrag{}
			if b.edge.win != nil {
				if b.edgeUp(ev) {
					return
				}
				if cw != nil {
					cw.mouseButton(ev, typ)
				}
				return
			}
		case evRightDown:
			b.reportEdge()
			b.releaseLost(2)
		case evOtherDown:
			b.reportEdge()
			b.releaseLost(1 << (ev.SendUint("buttonNumber") & 63))
		}
		if cw != nil && cw.mouseButton(ev, typ) {
			return // AppKit had it, or must not (titleBarPress)
		}
	case evMouseMoved, evLeftDragged, evRightDragged, evOtherDragged, evMouseEntered:
		if typ == evLeftDragged {
			b.setLastMouse(ev)
		}
		if typ == evMouseMoved { // not a drag: no button is down
			if (b.edge.win != nil || b.hold.win != nil) && b.buttonsDown(0)&1 == 0 {
				b.edge, b.hold = edgePress{}, edgeDrag{} // its mouse-up got lost
			}
			b.releaseLost(0)
		}
		sent := false
		if typ == evLeftDragged && b.hold.win != nil {
			if started, wait := b.startEdgeDrag(ev); started || wait {
				return // a resize, which edgeDragEvent goes on with, or not yet
			}
			b.hold = edgeDrag{}
			b.reportEdge()
			sent = true
		}
		if b.lockMotion(ev, typ) {
			// locked: relative motion only
		} else if t := b.moveTarget(cw, ev); t != nil && t != cw {
			t.mouseMovedTo(t.screenPos(darwin.Class("NSEvent").SendPoint("mouseLocation")))
		} else if cw != nil {
			cw.mouseMoved(ev)
		}
		if typ == evLeftDragged {
			// AppKit may start a resize here for a press the app was
			// told of, beyond what onResizeBorder knows.
			if !sent && b.sendTracked(ev) {
				b.releaseLost(0)
			}
			return
		}
	case evMouseExited:
		if cw != nil && cw.inContent && len(cw.held) == 0 {
			cw.leave()
		}
	case evScrollWheel:
		if cw != nil {
			cw.scroll(ev)
		}
	}
	b.nsapp.Send("sendEvent:", ev)
}

func isPress(typ uint64) bool {
	return typ == evLeftDown || typ == evRightDown || typ == evOtherDown
}

// sendTracked hands a press or a left drag to AppKit and reports whether
// AppKit took the mouse for itself. For a press on the window's resize
// border or on the traffic lights of a custom title bar, or on macOS 27
// for the first drag after a press on the border, -sendEvent: runs a loop
// of AppKit's own that takes the drags and nearly always the mouse-up
// too, and returns when it is over. The app must not count such a button
// as held: its release never comes (radgo #104).
//
// The loop shows in -currentEvent: after an ordinary event it is still
// that event, after a loop it is the last mouse event the loop took.
func (b *cocoaBackend) sendTracked(ev darwin.ID) (taken bool) {
	b.nsapp.Send("sendEvent:", ev)
	last := b.nsapp.Send("currentEvent")
	if last == 0 || last == ev {
		return false
	}
	switch last.SendUint("type") {
	case evLeftUp, evLeftDragged, evRightUp, evRightDragged, evOtherUp, evOtherDragged:
		if b.pen.down {
			b.penLeave() // a pen's press: its PenDown is reported already
		}
		b.dismissGrabs() // the app closes its menus on presses it sees
		return true
	}
	return false
}

// releaseLost releases the buttons the app thinks are held and the
// system says are not: something else got their mouse-ups. handle asks
// when the pointer moves with no button down and, with the bit of the
// button it is about, when a new press comes. The release is reported at
// lostPos, so that nothing takes it for a click or a drop.
func (b *cocoaBackend) releaseLost(pressing uint64) {
	var down uint64
	asked := false
	for _, cw := range b.windows {
		if len(cw.held) == 0 {
			continue
		}
		if !asked {
			down, asked = b.buttonsDown(pressing), true
		}
		var lost []Button
		cw.held, lost = splitHeld(cw.held, down)
		for i := len(lost) - 1; i >= 0; i-- {
			b.app.push(ButtonEvent{cw.w, lost[i], false, lostPos, lostPos, b.mods})
		}
		if len(cw.held) == 0 && cw.inContent {
			// Its mouse-exited was not reported during the press.
			if _, _, in := cw.screenPos(darwin.Class("NSEvent").SendPoint("mouseLocation")); !in {
				cw.leave()
			}
		}
	}
}

// buttonsDown returns the bits of the buttons down, but for pressing's.
// The system's answer is for now, ahead of the events: a button whose
// mouse-up still waits in the queue counts as down.
func (b *cocoaBackend) buttonsDown(pressing uint64) uint64 {
	down := darwin.Class("NSEvent").SendUint("pressedMouseButtons")
	past := darwin.Class("NSDate").Send("distantPast")
	for _, u := range []struct{ typ, bits uint64 }{{evLeftUp, 1}, {evRightUp, 2}, {evOtherUp, ^uint64(3)}} {
		// A queued mouse-up of the button being pressed ends this press.
		if u.bits&pressing == 0 && b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:",
			uint64(1)<<u.typ, past, b.mode, false) != 0 {
			down |= u.bits
		}
	}
	return down &^ pressing
}

// splitHeld divides held into the buttons still down and those not, by
// the bits of -pressedMouseButtons. A right press may be a Control-click
// of the left button.
func splitHeld(held []Button, down uint64) (still, lost []Button) {
	for _, h := range held {
		bits := ^uint64(31) // ButtonOther: any of the rest
		switch h {
		case ButtonLeft:
			bits = 1
		case ButtonRight:
			bits = 1 | 2
		case ButtonMiddle:
			bits = 4
		case ButtonBack:
			bits = 8
		case ButtonForward:
			bits = 16
		}
		if down&bits != 0 {
			still = append(still, h)
		} else {
			lost = append(lost, h)
		}
	}
	return still, lost
}

// setLastMouse keeps the event StartDrag will start a drag from.
func (b *cocoaBackend) setLastMouse(ev darwin.ID) {
	if b.lastMouse != 0 {
		b.lastMouse.Release()
	}
	b.lastMouse = ev.Retain()
}

func modsFromFlags(f uint64) Mods {
	var m Mods
	if f&darwin.FlagShift != 0 {
		m |= ModShift
	}
	if f&darwin.FlagControl != 0 {
		m |= ModCtrl
	}
	if f&darwin.FlagOption != 0 {
		m |= ModAlt
	}
	if f&darwin.FlagCommand != 0 {
		m |= ModSuper
	}
	if f&darwin.FlagCapsLock != 0 {
		m |= ModCapsLock
	}
	return m
}

func (b *cocoaBackend) trackKey(code uint16, pressed bool) bool {
	for i, c := range b.keysDown {
		if c == code {
			if !pressed {
				b.keysDown = append(b.keysDown[:i], b.keysDown[i+1:]...)
			}
			return true
		}
	}
	if pressed {
		b.keysDown = append(b.keysDown, code)
		return true
	}
	return false
}

// keyEvent reports a key and, for presses, the text it types. ev may be
// 0 for synthesized releases.
func (b *cocoaBackend) keyEvent(cw *cocoaWindow, code uint16, pressed, repeat bool, ev darwin.ID) {
	if !pressed {
		b.trackKey(code, false)
	}
	key := macKey(code, b.keys.TranslatePlain(code))
	// An Option that is Alt chooses no character (SetOptionAsAlt).
	alt := pressed && b.optionIsAlt(cw)
	held := b.mods
	if alt {
		held &^= ModAlt
	}
	b.app.push(KeyEvent{Window: cw.w, Key: key, Code: uint32(code), Pressed: pressed, Repeat: repeat, Mods: b.mods,
		Layout: macLayout(code, held, pressed)})
	if !pressed || ev == 0 || alt {
		return
	}
	// Command and Control combinations are shortcuts, not text.
	if b.flags&(darwin.FlagCommand|darwin.FlagControl) != 0 {
		return
	}
	text, ok := b.keys.Translate(code, b.flags)
	if !ok {
		text = ev.Send("characters").GoString()
	}
	if text != "" && printable(text) && !funcKeyText(text) {
		b.app.push(TextEvent{cw.w, text})
	}
}

// optionIsAlt reports whether an Option key that is held is Alt for a
// press in cw (SetOptionAsAlt).
func (b *cocoaBackend) optionIsAlt(cw *cocoaWindow) bool {
	o := cw.w.Toplevel().optionAsAlt
	if o == OptionAsAltNone || b.flags&darwin.FlagOption == 0 {
		return false
	}
	left, right := b.flags&deviceLeftOption != 0, b.flags&deviceRightOption != 0
	if !left && !right { // an event made by a program, without them
		left, right = slices.Contains(b.keysDown, 0x3A), slices.Contains(b.keysDown, 0x3D)
		left = left || !right
	}
	return o.acts(left, right, func() bool { return usLayoutID(tisLayoutID()) })
}

// funcKeyText reports AppKit's private-use characters for function and
// arrow keys (U+F700 to U+F8FF).
func funcKeyText(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return r >= 0xF700 && r <= 0xF8FF
}

func printable(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return false
		}
	}
	return true
}

// modifierFlag returns the NSEvent modifier flag of the Shift, Control,
// Option or Command key code, and 0 for any other key.
func modifierFlag(code uint16) uint64 {
	switch code {
	case 0x38, 0x3C:
		return darwin.FlagShift
	case 0x3B, 0x3E:
		return darwin.FlagControl
	case 0x3A, 0x3D:
		return darwin.FlagOption
	case 0x37, 0x36:
		return darwin.FlagCommand
	}
	return 0
}

// syncModifiers takes the modifiers that are down from an event and
// releases the modifier keys that the app holds and the event says are up.
// A release can go to someone else: the lock screen takes those of
// Control-Command-Q, and no NSFlagsChanged tells of them later (#647).
func (b *cocoaBackend) syncModifiers(flags uint64) {
	b.flags, b.mods = flags, modsFromFlags(flags)
	if b.kbFocus == nil {
		return
	}
	n := len(b.app.queue)
	for i := len(b.keysDown) - 1; i >= 0; i-- {
		code := b.keysDown[i]
		if bit := modifierFlag(code); bit != 0 && flags&bit == 0 {
			b.keyEvent(b.kbFocus, code, false, false, 0)
		}
	}
	b.app.loseKeys(n) // not the user letting go: no menu bar for an Alt
}

// isPointer reports whether an event of type typ is the mouse's, the
// trackpad's or a pen's, and so says which modifiers are down.
func isPointer(typ uint64) bool {
	switch typ {
	case evLeftDown, evLeftUp, evRightDown, evRightUp, evOtherDown, evOtherUp,
		evMouseMoved, evLeftDragged, evRightDragged, evOtherDragged,
		evScrollWheel, evRotate, evMagnify, evSwipe, evTabletPoint:
		return true
	}
	return false
}

// flagsChanged turns a modifier key's NSFlagsChanged event into a press
// or release.
func (b *cocoaBackend) flagsChanged(ev darwin.ID) {
	flags := ev.SendUint("modifierFlags")
	code := uint16(ev.SendUint("keyCode"))
	b.flags = flags
	b.mods = modsFromFlags(flags)
	cw := b.kbFocus
	if cw == nil {
		return
	}
	if code == 0x39 {
		// Caps Lock reports its lock state, not the key: send a tap.
		b.keyEvent(cw, code, true, false, 0)
		b.keyEvent(cw, code, false, false, 0)
		return
	}
	bit := modifierFlag(code)
	if bit == 0 {
		return
	}
	// The flag covers both keys of a pair, so a release of one while the
	// other is held keeps the bit; track the key itself.
	down := false
	for _, c := range b.keysDown {
		if c == code {
			down = true
		}
	}
	pressed := flags&bit != 0 && !down
	if !pressed && !down {
		return
	}
	if pressed {
		b.trackKey(code, true)
	}
	b.keyEvent(cw, code, pressed, false, 0)
}

// --- windows ---

type cocoaWindow struct {
	b        *cocoaBackend
	w        *Window
	win      darwin.ID // NSWindow
	view     darwin.ID // content NSView, layer-backed
	layer    darwin.ID
	closeBtn darwin.ID

	ownCloseKey     bool                   // Options.HandleCloseKey
	shortcutCapture bool                   // Window.SetShortcutCapture
	ups             releases[darwin.Point] // for a late StartDrag (dnd_late.go), in screen coordinates

	surfaces []*darwin.Surface
	frames   map[*darwin.Surface]uint64 // present count when each was last shown
	presents uint64
	age      int
	cur      *darwin.Surface
	curView  *gfx.Surface
	// views holds the one gfx.Surface handed out for each IOSurface,
	// so that it can be emptied before the IOSurface is released (#158).
	views map[*darwin.Surface]*gfx.Surface
	shown *darwin.Surface
	last  *darwin.Surface // the one that previousFrame has locked, or nil
	pace  framePace       // the next frame's time
	clock cocoaClock      // cocoaclock_darwin.go
	gpu   cocoaRender     // cocoarender_darwin.go

	cursor    Cursor
	inContent bool
	held      []Button
	fingers   bool // a touchpad scroll the app knows of has not ended

	parent    *cocoaWindow // of a popup
	owner     *cocoaWindow // Options.Owner (cocoaowned_darwin.go)
	attached  bool         // a child window of owner now
	title     titleStyle   // cocoatitlebar_darwin.go
	floating  cocoaPlace   // from before the window was zoomed
	restyled  bool         // title has changed since then
	modals    int          // attached modal windows this one owns
	toolsDown bool         // its tool windows are hidden while it is minimized
	later     laterStates  // asked for while it is hidden (cocoashowhide_darwin.go)
	keepAbove bool         // SetKeepAbove(true)
	fx        cocoaEffects // see-through and blurred (cocoaeffects_darwin.go)
	grab      bool
	dismissed bool

	// Sheets (cocoaownedsheet_darwin.go): whether the window shows as
	// one, the sheets it takes as an owner, and the one on its way out.
	asSheet     bool
	sheets      sheetQueue[*cocoaWindow]
	endingSheet darwin.ID // retained (setEndingSheet)
	// seenVisible: the window has been on screen since it opened or was
	// shown (macSuspended).
	seenVisible bool

	text   *TextInputSpec // input method support, when enabled
	marked string         // the input method's uncommitted text
	// sourceMemo is the input source to select again when a password
	// field's Roman-only limit is lifted (passwordChanged).
	sourceMemo inputSourceMemo

	// screenFrame is the frame of the screen the window was on at the
	// last sync; screenSeen is set once it was read.
	screenFrame darwin.Rect
	screenSeen  bool
}

func (b *cocoaBackend) newWindow(w *Window, o Options) (windowBackend, error) {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	const styleTitled, styleClosable, styleMiniaturizable, styleResizable = 1, 2, 4, 8
	rect := darwin.Rect{Size: darwin.Size{W: float64(o.Width), H: float64(o.Height)}}
	win := darwin.Class("NSWindow").Send("alloc").Send("initWithContentRect:styleMask:backing:defer:",
		rect, ownedStyleMask(o, styleTitled|styleClosable|styleMiniaturizable|styleResizable), uint64(2), false)
	if win == 0 {
		return nil, errors.New("window: NSWindow init failed")
	}
	cw := &cocoaWindow{b: b, w: w, win: win, pace: framePace{interval: time.Second / 60}, ownCloseKey: o.HandleCloseKey}
	win.Send("setReleasedWhenClosed:", false)
	if b.app.opts.NoSystemTabs {
		win.Send("setTabbingMode:", int64(tabbingDisallowed))
	}
	win.Send("setTitle:", darwin.String(o.Title))
	win.Send("setAcceptsMouseMovedEvents:", true)
	if sheetWanted(o) {
		// A sheet has no title bar to drag or double-click, also after
		// SetDecorated.
		w.customOption, w.customTitle = false, false
	}
	if cw.title = w.titleStyle(); cw.title != titleSystem {
		setTitleStyle(win, cw.title) // cocoatitlebar_darwin.go
	}
	if o.MinWidth > 0 || o.MinHeight > 0 {
		win.Send("setContentMinSize:", darwin.Size{W: float64(max(o.MinWidth, 1)), H: float64(max(o.MinHeight, 1))})
	}
	if o.MaxWidth > 0 || o.MaxHeight > 0 {
		mw, mh := float64(o.MaxWidth), float64(o.MaxHeight)
		if mw <= 0 {
			mw = math.MaxFloat32
		}
		if mh <= 0 {
			mh = math.MaxFloat32
		}
		win.Send("setContentMaxSize:", darwin.Size{W: mw, H: mh})
	}
	cw.view = newContentView()
	win.Send("setContentView:", cw.view)
	win.Send("makeFirstResponder:", cw.view) // so input methods talk to it
	registerDragTypes(cw.view)
	cw.view.Send("setWantsLayer:", true)
	cw.layer = cw.view.Send("layer")
	// Keep stale frames pinned to the top left during live resize
	// instead of stretching them.
	cw.layer.Send("setContentsGravity:", darwin.String("topLeft"))
	area := darwin.Class("NSTrackingArea").Send("alloc").Send("initWithRect:options:owner:userInfo:",
		darwin.Rect{}, uint64(0x1|0x2|0x80|0x200), cw.view, darwin.ID(0)) // entered/exited, moved, always, in visible rect
	cw.view.Send("addTrackingArea:", area)
	area.Release()
	cw.closeBtn = win.Send("standardWindowButton:", 0)
	cw.closeBtn.Send("setTarget:", b.actions)
	cw.closeBtn.Send("setAction:", darwin.Sel("addObject:"))
	cw.readInterval()
	if !cw.attachOwned(o) && !cw.placeStart(o) { // cocoaowned_darwin.go
		win.Send("center")
	}
	if o.Maximized && !cw.asSheet {
		// Before the window is on the screen, so it is not seen growing.
		// AppKit keeps the frame it has now to go back to.
		cw.zoom()
	}
	if startsDown(o) { // its owner is minimized: shown when it is restored
		w.hidden, w.hiddenByOwner = true, true
	} else if !cw.asSheet { // a sheet is put up at the next Poll
		win.Send("makeKeyAndOrderFront:", darwin.ID(0))
	}
	b.windows = append(b.windows, cw)
	b.delegate.quit.opened()
	b.observeWindow(win)
	w.width, w.height = 0, 0 // so sync reports the first size
	cw.sync()
	w.wantFrame()
	return cw, nil
}

// sync reads the content size and backing scale and reports changes.
func (cw *cocoaWindow) sync() {
	w := cw.w
	cw.stayHidden() // cocoashowhide_darwin.go
	cw.syncFloating()
	cw.syncTitleStyle()
	fr := cw.view.SendRect("frame")
	nw, nh := max(1, int(math.Round(fr.Size.W))), max(1, int(math.Round(fr.Size.H)))
	s := cw.win.SendFloat("backingScaleFactor")
	if s <= 0 {
		s = 1
	}
	if s != w.scale {
		w.scale = s
		cw.b.app.push(ScaleEvent{w, s})
		w.width = -1 // force a ResizeEvent for the new framebuffer size
	}
	if nw != w.width || nh != w.height {
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		cw.b.app.push(ResizeEvent{w, nw, nh, fw, fh})
		w.wantFrame()
	}
	full := cw.win.SendUint("styleMask")&styleFullScreen != 0
	w.setState(WindowState{
		Maximized:  !full && !cw.asSheet && cw.zoomed(),
		Fullscreen: full,
		Minimized:  cw.win.SendBool("isMiniaturized"),
	})
	if w.state.Minimized {
		cw.offScreen()
	}
	cw.followMinimize(w.state.Minimized) // cocoaowned_darwin.go
	cw.syncSuspended()
	cw.checkScreen()
}

func (cw *cocoaWindow) setMaximized(on bool) {
	defer darwin.PoolPop(darwin.PoolPush())
	if cw.w.hidden && !cw.asSheet {
		cw.later.max = laterState(on)
		return
	}
	// Both have to differ: zooming a window that AppKit already calls
	// zoomed would send it back to an older size.
	if !cw.asSheet && cw.zoomed() != on && cw.win.SendBool("isZoomed") != on {
		cw.zoom()
	}
	cw.sync()
}

func (cw *cocoaWindow) setFullscreen(on bool) {
	defer darwin.PoolPop(darwin.PoolPush())
	if cw.w.hidden && !cw.asSheet { // it would come on the screen
		cw.later.full = laterState(on)
		return
	}
	if !cw.asSheet && (cw.win.SendUint("styleMask")&styleFullScreen != 0) != on {
		cw.win.Send("toggleFullScreen:", darwin.ID(0))
	}
}

func (cw *cocoaWindow) minimize() {
	defer darwin.PoolPop(darwin.PoolPush())
	if !cw.asSheet && !cw.w.hidden { // a hidden one would show in the Dock
		cw.win.Send("miniaturize:", darwin.ID(0))
	}
}

// pos returns the event's location in content coordinates, top-left
// origin, and whether it is inside the content.
func (cw *cocoaWindow) pos(ev darwin.ID) (x, y float64, inside bool) {
	loc := ev.SendPoint("locationInWindow")
	p := cw.view.SendPoint("convertPoint:fromView:", loc, darwin.ID(0))
	h := cw.view.SendRect("bounds").Size.H
	x, y = p.X, h-p.Y
	return x, y, x >= 0 && y >= 0 && x < float64(cw.w.width) && y < float64(cw.w.height)
}

// mouseButton reports a button event to the app, and returns whether
// AppKit is done with it: a press it was given here (sendTracked), or one
// a custom title bar took (titleBarPress), which it must not see.
func (cw *cocoaWindow) mouseButton(ev darwin.ID, typ uint64) (done bool) {
	b := cw.b
	x, y, inside := cw.pos(ev)
	pressed := isPress(typ)
	var btn Button
	switch typ {
	case evLeftDown, evLeftUp:
		btn = ButtonLeft
		if b.flags&darwin.FlagControl != 0 && pressed {
			btn = ButtonRight // Control-click is a right click on the Mac
		}
	case evRightDown, evRightUp:
		btn = ButtonRight
	default:
		switch ev.SendUint("buttonNumber") {
		case 2:
			btn = ButtonMiddle
		case 3:
			btn = ButtonBack
		case 4:
			btn = ButtonForward
		default:
			btn = ButtonOther
		}
	}
	if pressed {
		if !inside { // the title bar or a resize edge: AppKit's
			if typ != evLeftDown || b.hold.win != cw || ev.SendUint("clickCount") != 1 {
				return false
			}
			b.startEdgeDrag(ev)
			return true
		}
		if typ == evLeftDown && cw.w.customTitle && cw.onSystemButton(ev) {
			// On macOS 27 -sendEvent: returns before the button is
			// done with the mouse, so sendTracked would not tell.
			b.sendTracked(ev)
			b.dismissGrabs()
			return true
		}
		if cw.titleBarPress(ev, typ, x, y) {
			b.hold = edgeDrag{}
			return true
		}
		if typ == evLeftDown && b.hold.win == cw && ev.SendUint("clickCount") == 1 {
			if started, _ := b.startEdgeDrag(ev); started {
				return true
			}
		} else if b.sendTracked(ev) {
			b.hold = edgeDrag{}
			return true
		}
		if typ == evLeftDown && cw.onResizeBorder(x, y) {
			b.edge = edgePress{cw, btn, x, y, b.mods}
			return true
		}
		cw.held = append(cw.held, btn)
		b.app.push(ButtonEvent{cw.w, btn, true, x, y, b.mods})
		return true
	}
	// A release goes to the app only if it saw the press. Control-click
	// was reported as right, so a left release that matches no held left
	// press ends a held right press. The exact match is looked for first:
	// with left and the real right button both held, the left release
	// must not end the right press (#194).
	i := heldRelease(cw.held, btn, typ == evLeftUp)
	if i < 0 {
		return false
	}
	h := cw.held[i]
	cw.held = append(cw.held[:i], cw.held[i+1:]...)
	b.app.push(ButtonEvent{cw.w, h, false, x, y, b.mods})
	if typ == evLeftUp || len(cw.held) == 0 {
		cw.ups.add(b.app, typ == evLeftUp, eventPoint(ev)) // only the left button drags
	}
	if len(cw.held) == 0 && !inside && cw.inContent {
		cw.leave()
	}
	return false
}

// heldRelease returns the index in held of the press that a release of
// btn ends, newest first, or -1. leftUp is a left mouse-up event, which
// also ends a Control-click reported as a right press when no left press
// is held.
func heldRelease(held []Button, btn Button, leftUp bool) int {
	for i := len(held) - 1; i >= 0; i-- {
		if held[i] == btn {
			return i
		}
	}
	if btn == ButtonLeft && leftUp {
		for i := len(held) - 1; i >= 0; i-- {
			if held[i] == ButtonRight {
				return i
			}
		}
	}
	return -1
}

// moveTarget picks the window a pointer motion belongs to. AppKit
// attributes motion to the window that owns the tracking (often the key
// window, such as an open popup menu), not to the window under the
// pointer, so motion that leaves a popup for its parent would otherwise
// never reach the parent and a menu bar could not follow the pointer.
// Motion with a button held stays with its window (a drag).
func (b *cocoaBackend) moveTarget(cw *cocoaWindow, ev darwin.ID) *cocoaWindow {
	if cw != nil {
		if len(cw.held) > 0 {
			return cw
		}
		if _, _, inside := cw.pos(ev); inside {
			return cw
		}
	}
	if cw == nil && ev.Send("window").Send("sheetParent") != 0 {
		return nil // over a native sheet, whatever lies below it
	}
	sp := darwin.Class("NSEvent").SendPoint("mouseLocation")
	for i := len(b.windows) - 1; i >= 0; i-- { // popups come after their parents
		w := b.windows[i]
		if w == cw || len(w.held) > 0 || w.w.Toplevel().sheet ||
			w.w.hidden || !w.win.SendBool("isVisible") { // hidden, minimized, or a sheet that waits its turn
			continue
		}
		if _, _, inside := w.screenPos(sp); inside {
			if cw != nil && cw.inContent {
				cw.leave()
			}
			return w
		}
	}
	return cw
}

// screenPos converts a point in screen coordinates (bottom-left origin)
// to the window's content coordinates.
func (cw *cocoaWindow) screenPos(sp darwin.Point) (x, y float64, inside bool) {
	cr := cw.win.SendRect("contentRectForFrameRect:", cw.win.SendRect("frame"))
	x, y = sp.X-cr.Origin.X, cr.Origin.Y+cr.Size.H-sp.Y
	return x, y, x >= 0 && y >= 0 && x < float64(cw.w.width) && y < float64(cw.w.height)
}

func (cw *cocoaWindow) mouseMoved(ev darwin.ID) {
	cw.mouseMovedTo(cw.pos(ev))
}

func (cw *cocoaWindow) mouseMovedTo(x, y float64, inside bool) {
	b := cw.b
	if len(cw.held) > 0 {
		b.app.push(PointerEvent{cw.w, PointerMove, x, y, b.mods})
		return
	}
	if inside && !cw.w.Toplevel().sheet { // else a native sheet has the pointer
		kind := PointerMove
		if !cw.inContent {
			kind = PointerEnter
			cw.inContent = true
		}
		b.app.push(PointerEvent{cw.w, kind, x, y, b.mods})
		cw.applyCursor()
	} else if cw.inContent {
		cw.leave()
	}
}

func (cw *cocoaWindow) leave() {
	cw.inContent = false
	cw.b.app.push(PointerEvent{cw.w, PointerLeave, 0, 0, cw.b.mods})
	cw.b.showCursor(true)
	darwin.Class("NSCursor").Send("arrowCursor").Send("set")
}

func (cw *cocoaWindow) scroll(ev darwin.ID) {
	x, y, inside := cw.pos(ev)
	phase := ev.SendUint("phase")
	// The end of a scroll the app was told of counts from outside too.
	if !inside && len(cw.held) == 0 && !(cw.fingers && phase&nsPhaseOver != 0) {
		return
	}
	dx, dy := ev.SendFloat("scrollingDeltaX"), ev.SendFloat("scrollingDeltaY")
	precise := ev.SendBool("hasPreciseScrollingDeltas")
	if precise {
		dx, dy = dx/10, dy/10 // points to lines, matching the Wayland backend
	}
	end, momentum, report := cocoaScroll(phase, ev.SendUint("momentumPhase"), dx != 0 || dy != 0, &cw.fingers)
	if !report {
		return
	}
	at := time.Duration(ev.SendFloat("timestamp") * float64(time.Second)) // since the system started
	// AppKit's deltas are content motion (positive y moves content down,
	// which scrolls up); ours are scroll direction.
	cw.b.app.push(ScrollEvent{Window: cw.w, DX: -dx, DY: -dy, Precise: precise, X: x, Y: y, Mods: cw.b.mods, Time: at, End: end, Momentum: momentum})
}

func (cw *cocoaWindow) applyCursor() {
	b := cw.b
	if cw.cursor == CursorHidden || b.plock.win == cw {
		b.showCursor(false)
		return
	}
	b.showCursor(true)
	if cw.cursor.isCustom() {
		if c := b.customCursor(cw); c != 0 {
			c.Send("set")
			return
		}
	}
	if c := b.fileCursor(cw.cursor); c != 0 {
		c.Send("set")
		return
	}
	cls := darwin.Class("NSCursor")
	name := cursorTable[resolveCursor(cw.cursor, func(c Cursor) bool {
		n := cursorTable[c].ns
		return n != "" && cls.SendBool("respondsToSelector:", darwin.Sel(n))
	})].ns
	cls.Send(name).Send("set")
}

func (b *cocoaBackend) showCursor(show bool) {
	if show == !b.cursorHidden {
		return
	}
	b.cursorHidden = !show
	if show {
		darwin.Class("NSCursor").Send("unhide")
	} else {
		darwin.Class("NSCursor").Send("hide")
	}
}

func (cw *cocoaWindow) framebuffer() (*gfx.Surface, error) {
	defer darwin.PoolPop(darwin.PoolPush())
	stopRender(cw)
	if cw.cur != nil {
		return cw.curView, nil
	}
	fw, fh := cw.w.FramebufferSize()
	fw, fh = max(fw, 1), max(fh, 1)
	keep := cw.surfaces[:0]
	for _, s := range cw.surfaces {
		if (s.W != fw || s.H != fh) && s != cw.shown && !s.InUse() {
			delete(cw.frames, s)
			cw.releaseView(s)
			s.Release()
			continue
		}
		keep = append(keep, s)
	}
	cw.surfaces = keep
	// Buffers of other sizes that the window server still shows don't
	// count: while the window is resized, those can be all there are.
	fits := func(s *darwin.Surface) bool { return s.W == fw && s.H == fh }
	var pick *darwin.Surface
	for tries := 0; pick == nil; tries++ {
		n := 0
		for _, s := range cw.surfaces {
			if !fits(s) {
				continue
			}
			if n++; s != cw.shown && !s.InUse() {
				pick = s
				break
			}
		}
		if pick == nil && n < 3 {
			s, err := darwin.NewSurface(fw, fh)
			if err != nil {
				return nil, err
			}
			cw.surfaces = append(cw.surfaces, s)
			pick = s
		}
		if pick == nil {
			if tries > 50 {
				// The window server is holding every buffer; draw into
				// the oldest rather than stall the app.
				for _, s := range cw.surfaces {
					if fits(s) && s != cw.shown {
						pick = s
						break
					}
				}
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	pix, err := pick.Lock()
	if err != nil {
		return nil, err
	}
	cw.cur, cw.curView = pick, cw.viewOf(pick, pix)
	cw.age = 0
	if f := cw.frames[pick]; f != 0 {
		cw.age = int(cw.presents + 1 - f)
	}
	return cw.curView, nil
}

// viewOf returns the gfx.Surface for s, whose pixels are pix now that it
// is locked. It is the same one each time: the app may still hold it from
// an earlier frame, and releaseView has to empty it.
func (cw *cocoaWindow) viewOf(s *darwin.Surface, pix []byte) *gfx.Surface {
	v := gfx.NewSurfaceFrom(pix, s.W, s.H, s.Stride)
	if old := cw.views[s]; old != nil {
		old.Pix, old.Stride, old.W, old.H = v.Pix, v.Stride, v.W, v.H
		old.ResetState()
		return old
	}
	if cw.views == nil {
		cw.views = map[*darwin.Surface]*gfx.Surface{}
	}
	cw.views[s] = v
	return v
}

// releaseView empties the Surface handed out for s before s is
// released, so that a caller still holding it draws nothing instead of
// writing to freed memory (#158).
func (cw *cocoaWindow) releaseView(s *darwin.Surface) {
	emptySurface(cw.views[s])
	delete(cw.views, s)
}

// previousFrame returns the pixels of the IOSurface that is shown, and
// keeps it locked until the next present. The window server reads it
// meanwhile, which a lock for reading leaves it free to do.
func (cw *cocoaWindow) previousFrame() *gfx.Surface {
	s := cw.shown
	if s == nil || cw.presents == 0 || cw.frames[s] != cw.presents {
		return nil
	}
	if fw, fh := cw.w.FramebufferSize(); s.W != fw || s.H != fh {
		return nil
	}
	if cw.last != s {
		cw.unlockLast()
		pix, err := lockToRead(s)
		if err != nil {
			return nil // the app draws all of the frame instead
		}
		cw.last = s
		return cw.viewOf(s, pix)
	}
	return cw.views[s]
}

// unlockLast ends what previousFrame began.
func (cw *cocoaWindow) unlockLast() {
	if s := cw.last; s != nil {
		cw.last = nil
		ffi.Call(darwin.Func("IOSurfaceUnlock"), s.Ref, lockReadOnly, 0)
	}
}

const lockReadOnly = 1 // kIOSurfaceLockReadOnly

// lockToRead is s.Lock for reading only: the system then doesn't take the
// pixels for changed. End it with unlockLast.
func lockToRead(s *darwin.Surface) ([]byte, error) {
	if r := int32(ffi.Call(darwin.Func("IOSurfaceLock"), s.Ref, lockReadOnly, 0)); r != 0 {
		return nil, fmt.Errorf("window: IOSurfaceLock for reading: %#x", uint32(r))
	}
	base := ffi.Call(darwin.Func("IOSurfaceGetBaseAddress"), s.Ref)
	if base == 0 {
		ffi.Call(darwin.Func("IOSurfaceUnlock"), s.Ref, lockReadOnly, 0)
		return nil, errors.New("window: an IOSurface with no base address")
	}
	return unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), base)), s.Stride*s.H), nil
}

func (cw *cocoaWindow) framebufferAge() int {
	if cw.cur == nil {
		return 0
	}
	return cw.age
}

// present shows the current surface.
func (cw *cocoaWindow) present(damage []gfx.Rect) error {
	defer darwin.PoolPop(darwin.PoolPush())
	cw.gpu.wanted, cw.gpu.asked = cw.gpu.asked, false
	if cw.gpu.canvas != nil {
		cw.presentRender(damage)
		return nil
	}
	if _, err := cw.framebuffer(); err != nil {
		return err
	}
	s := cw.cur
	s.Unlock()
	cw.unlockLast()
	cw.cur, cw.curView = nil, nil
	cw.showContents(s.Ref, s == cw.shown)
	cw.shown = s
	if cw.frames == nil {
		cw.frames = map[*darwin.Surface]uint64{}
	}
	cw.presents++
	cw.frames[s] = cw.presents
	cw.wait()
	return nil
}

func (cw *cocoaWindow) setTitle(t string) {
	pool := darwin.PoolPush()
	cw.win.Send("setTitle:", darwin.String(t))
	darwin.PoolPop(pool)
}

func (cw *cocoaWindow) setCursor(c Cursor) {
	defer darwin.PoolPop(darwin.PoolPush())
	cw.cursor = c
	if cw.inContent && cw.b.sizing.win == nil { // else endEdgeDrag does it
		cw.applyCursor()
	}
}

func (cw *cocoaWindow) close() {
	// The app calls this with no pool: without one, what keyToOwner and
	// AppKit autorelease here would live as long as the program, and keep
	// other windows from being freed.
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	b := cw.b
	cw.endSheets()
	cw.dropLock()
	b.menus.windowClosed(cw.w)
	if b.edge.win == cw {
		b.edge = edgePress{}
	}
	if b.hold.win == cw {
		b.hold = edgeDrag{}
	}
	if b.sizing.win == cw {
		b.forgetEdgeDrag()
	}
	b.touchWindowClosed(cw)
	if b.kbFocus == cw {
		b.kbFocus = nil
		b.keysDown = b.keysDown[:0]
	}
	password := cw.text != nil && cw.text.Password
	composing := cw.text != nil && cw.marked != ""
	cw.text = nil // calls for this view are dropped from here on
	if composing {
		// The marked-text replies are shared by every view: clear them,
		// or the other windows keep reporting this composition (#165).
		cw.discardMarked()
	}
	if password {
		// Lift the Roman-only limit while the view still exists,
		// release secure input, and give the user back the input
		// source the password field switched away from (#61) if this is
		// the key window; a window closed in the background only
		// forgets it (passwordChanged).
		cw.passwordChanged(false)
		cw.sourceMemo.check = "" // no poll for a closed window
	}
	b.updateSecureInput()
	if cw.cur != nil {
		cw.cur.Unlock()
		cw.cur = nil
	}
	cw.unlockLast()
	if b.dnd.win == cw {
		b.forgetDrop()
	}
	if b.dnd.srcWin == cw {
		b.dnd.srcWin = nil
	}
	if b.dnd.backOver == cw {
		b.dnd.backOver = nil
	}
	b.ownDragClosed(cw)
	stopRender(cw)
	cw.clock.close()
	cw.layer.Send("setContents:", darwin.ID(0))
	if cw.closeBtn != 0 {
		cw.closeBtn.Send("setTarget:", darwin.ID(0))
	}
	if cw.parent != nil {
		cw.parent.win.Send("removeChildWindow:", cw.win)
	}
	b.unobserveWindow(cw.win)
	wasKey := cw.win.SendBool("isKeyWindow")
	cw.detachFromOwner()
	cw.setEndingSheet(0) // its own sheets are closed
	cw.win.Send("orderOut:", darwin.ID(0))
	cw.win.Send("close")
	if wasKey {
		cw.passKey()
	}
	cw.win.Release()
	cw.fx.release()
	cw.view.Release()
	for _, s := range cw.surfaces {
		cw.releaseView(s)
		s.Release()
	}
	cw.surfaces, cw.curView = nil, nil
	for i, x := range b.windows {
		if x == cw {
			b.windows = append(b.windows[:i], b.windows[i+1:]...)
			break
		}
	}
	if cw.w.renderer != nil {
		left := make([]*Window, 0, len(b.windows))
		for _, x := range b.windows {
			left = append(left, x.w)
		}
		b.renderers.drop(cw.w.renderer, left)
	}
}

func (cw *cocoaWindow) pending() bool {
	defer darwin.PoolPop(darwin.PoolPush())
	return cw.pace.waiting || cw.gpu.wanted && cw.gpu.canvas == nil && cw.startRender() && !renderReady(cw)
}

// --- clipboard ---

func (b *cocoaBackend) setClipboard(primary bool, s string) {
	if primary {
		b.primary = s // macOS has no primary selection; keep it in the app
		return
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	pb := darwin.Class("NSPasteboard").Send("generalPasteboard")
	pb.Send("clearContents")
	pb.Send("setString:forType:", darwin.String(s), darwin.Global("NSPasteboardTypeString"))
}

func (b *cocoaBackend) clipboard(primary bool) (string, bool) {
	if primary {
		return b.primary, b.primary != ""
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	pb := darwin.Class("NSPasteboard").Send("generalPasteboard")
	str := pb.Send("stringForType:", darwin.Global("NSPasteboardTypeString"))
	if str == 0 {
		return "", false
	}
	return str.GoString(), true
}

func (cw *cocoaWindow) exportHandle() string { return "" }

func (cw *cocoaWindow) native() uintptr { return uintptr(cw.view) }
