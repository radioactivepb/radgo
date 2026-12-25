//go:build darwin

package window

import (
	"os"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Input methods on macOS talk to an NSTextInputClient: the view that has
// the keyboard. AppKit calls its methods while -[NSTextInputContext
// handleEvent:] runs, which the bridge cannot route into Go. Instead the
// content view is an NSView subclass whose methods are all answered by
// radlib-go's ffi.Stub: questions (hasMarkedText, firstRectForCharacterRange:
// and the rest) get replies set here beforehand, and the calls that carry
// text (insertText:, setMarkedText:, unmarkText) are recorded and turned
// into events once handleEvent: returns.
//
// The replies are shared by every view, which is fine because only the
// window with the keyboard composes text.
//
// RADUI_COCOA_DEBUG=1 prints each recorded call to stderr, for checking
// what a particular input method or drag source sends. It logs the text
// typed or composed in ordinary fields; in a password field only the
// text's length is printed (imeDebugText).

var cocoaDebug = os.Getenv("RADUI_COCOA_DEBUG") != ""

const contentViewClass = "RaduiContentView"

var contentViewMethods = []darwin.Method{
	{Sel: "acceptsFirstResponder", Types: "B@:"},
	{Sel: "keyDown:", Types: "v@:@"},
	{Sel: "hasMarkedText", Types: "B@:"},
	{Sel: "markedRange", Types: "{_NSRange=QQ}@:"},
	{Sel: "selectedRange", Types: "{_NSRange=QQ}@:"},
	{Sel: "setMarkedText:selectedRange:replacementRange:", Types: "v@:@{_NSRange=QQ}{_NSRange=QQ}"},
	{Sel: "unmarkText", Types: "v@:"},
	{Sel: "validAttributesForMarkedText", Types: "@@:"},
	{Sel: "attributedSubstringForProposedRange:actualRange:", Types: "@@:{_NSRange=QQ}^{_NSRange=QQ}"},
	{Sel: "insertText:replacementRange:", Types: "v@:@{_NSRange=QQ}"},
	{Sel: "insertText:", Types: "v@:@"},
	{Sel: "characterIndexForPoint:", Types: "Q@:{CGPoint=dd}"},
	{Sel: "firstRectForCharacterRange:actualRange:", Types: "{CGRect={CGPoint=dd}{CGSize=dd}}@:{_NSRange=QQ}^{_NSRange=QQ}"},
	{Sel: "doCommandBySelector:", Types: "v@::"},
}

const nsNotFound = 1<<63 - 1 // NSNotFound on 64-bit

// newContentView returns a new layer-backed content view that can take
// input method text, or a plain NSView if the class can't be made.
func newContentView() darwin.ID {
	cls, err := darwin.DefineClass(contentViewClass, "NSView",
		[]string{"NSTextInputClient", "NSDraggingDestination", "NSDraggingSource"},
		append(append([]darwin.Method(nil), contentViewMethods...), dndMethods...))
	if err != nil {
		return darwin.Alloc("NSView")
	}
	setIMEDefaults()
	installDropAreas(cls)
	return cls.Send("alloc").Send("init")
}

var imeDefaultsSet bool

func setIMEDefaults() {
	if imeDefaultsSet {
		return
	}
	imeDefaultsSet = true
	empty := darwin.Class("NSArray").Send("array").Retain()
	darwin.SetReply("acceptsFirstResponder", darwin.Reply{R0: 1})
	darwin.SetReply("validAttributesForMarkedText", darwin.Reply{R0: uintptr(empty)})
	darwin.SetReply("attributedSubstringForProposedRange:actualRange:", darwin.Reply{})
	darwin.SetReply("characterIndexForPoint:", darwin.Reply{R0: nsNotFound})
	darwin.SetReply("selectedRange", darwin.Reply{R0: nsNotFound})
	// The text argument is copied: input methods may pass a mutable
	// string and reuse it after the call.
	const text = 1 << 2
	darwin.SetReply("setMarkedText:selectedRange:replacementRange:", darwin.Reply{Record: true, Copy: text})
	darwin.SetReply("insertText:replacementRange:", darwin.Reply{Record: true, Copy: text})
	darwin.SetReply("insertText:", darwin.Reply{Record: true, Copy: text})
	darwin.SetReply("unmarkText", darwin.Reply{Record: true})
	darwin.SetReply("doCommandBySelector:", darwin.Reply{Record: true})
	// Recorded so that sendModeKey's trigger fires. A key press that
	// reaches the view any other way is ignored (splitDnD).
	darwin.SetReply("keyDown:", darwin.Reply{Record: true})
	setMarked("")
	setDnDDefaults()
}

// setMarked updates the replies that describe the marked (uncommitted)
// text.
func setMarked(s string) {
	n := uintptr(len(utf16.Encode([]rune(s))))
	if n == 0 {
		darwin.SetReply("hasMarkedText", darwin.Reply{})
		darwin.SetReply("markedRange", darwin.Reply{R0: nsNotFound})
		return
	}
	darwin.SetReply("hasMarkedText", darwin.Reply{R0: 1})
	darwin.SetReply("markedRange", darwin.Reply{R0: 0, R1: n})
}

// textInput turns input method support on (spec non-nil) or off.
//
// A Password spec keeps the input method out of the field, as
// NSSecureTextField does (WebKit and Chromium take the same approach for
// password inputs, though they limit the sources with
// TSMSetDocumentProperty and an ASCII-capable source list):
// key presses skip -[NSTextInputContext handleEvent:] and are typed with
// the keyboard layout (handle in cocoa_darwin.go), marked text from the
// context is ignored (imeCalls), the context only allows Roman (ASCII-
// capable) input sources, and secure event input is on while the field
// has the keyboard and the app is active (updateSecureInput), so other
// processes can't read the keys. The view still has an input context:
// its replies are shared by every view, so it can't answer nil for one
// field only, and the context isn't given the presses anyway.
func (cw *cocoaWindow) textInput(spec *TextInputSpec) {
	defer darwin.PoolPop(darwin.PoolPush())
	wasPassword := cw.text != nil && cw.text.Password
	password := spec != nil && spec.Password
	if (spec == nil || password) && cw.text != nil && cw.marked != "" {
		cw.discardMarked()
		if spec != nil {
			// A composition carried into the password field is dropped,
			// not typed into it.
			cw.b.app.push(IMEEvent{Window: cw.w, CursorBegin: -1, CursorEnd: -1})
		}
	}
	if spec == nil {
		cw.text = nil
	} else {
		s := *spec
		cw.text = &s
	}
	if password != wasPassword {
		cw.passwordChanged(password)
	} else {
		cw.b.updateSecureInput()
	}
	cw.updateCaret()
}

// discardMarked drops the composition in progress: the input context
// discards it, and the replies every view shares stop reporting marked
// text (setMarked), which would otherwise mislead input methods in the
// other windows (#165).
func (cw *cocoaWindow) discardMarked() {
	if ctx := cw.view.Send("inputContext"); ctx != 0 {
		// Calls recorded before this one belong to the old spec; with
		// cw.text nil (close) they are dropped.
		cw.b.drainStub()
		ctx.Send("discardMarkedText")
		// An input method may answer discardMarkedText with
		// insertText: (committing instead of dropping, as Korean ones
		// are known to). Nothing it sends now may be typed into the
		// password field (or into a field enabled before the next
		// poll), so only drag and drop is kept.
		calls, _ := darwin.Recorded()
		releaseCallObjects(cw.b.splitDnD(darwin.Dispatch(calls)))
	}
	cw.marked = ""
	setMarked("")
}

// passwordChanged puts the Roman-only input source limit and secure
// event input on (password) or takes them off, and gives the user back
// the input source they had before the password field, in the order
// inputSourceMemo.passwordChanged gives.
//
// The limit is -[NSTextInputContext setAllowedInputSourceLocales:], as
// in NSSecureTextField's field editor: while the context is active the
// system switches the keyboard to an allowed source. It also shuts out
// non-Latin keyboard layouts (Russian, Greek, Hebrew), as in
// NSSecureTextField and Firefox; kept on purpose (DECISIONS.md, #61).
//
// Lifting the limit doesn't by itself select the source the user had
// before (check 82 on a real Mac, #61), so the source selected when the
// limit goes on is remembered and selected again when it is lifted, as
// NSSecureTextField does, after secure event input is off. That is only
// done while the window is the key window of the active app
// (inputSourceMemo.lift): the source is global, and a window without the
// keyboard would override a source the user has picked elsewhere since.
// The next poll checks once that it stayed selected (pollState).
//
// It runs in an autorelease pool of its own: the strings it makes are
// autoreleased, and it is reached from EnableTextInput, DisableTextInput
// and Close, which app code may call outside the run loop's pool.
func (cw *cocoaWindow) passwordChanged(password bool) {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	cw.sourceMemo.passwordChanged(cocoaSources{cw}, password)
	if cw.sourceMemo.check != "" {
		cw.b.wake() // run the recheck before the next key press is handled
	}
}

// pollSources runs a window's input source recheck, if one is due.
func (cw *cocoaWindow) pollSources() {
	if cw.sourceMemo.check != "" {
		cw.sourceMemo.poll(cocoaSources{cw})
	}
}

// cocoaSources is inputSourceSys for one window: Text Input Sources for
// the system-wide selection, the view's input context for the limit.
type cocoaSources struct{ cw *cocoaWindow }

func (s cocoaSources) current() string { return tisCurrentID() }

func (s cocoaSources) focused() bool {
	return s.cw.win.SendBool("isKeyWindow") && s.cw.b.nsapp.SendBool("isActive")
}

func (s cocoaSources) updateSecure() { s.cw.b.updateSecureInput() }

// selectSource selects the source system-wide with TISSelectInputSource
// and tells the view's input context, which keeps its own record of the
// selected source (it reselects that one when it is activated with
// per-document input sources on). Selecting through the context alone
// only changed that record in some cases, leaving the menu bar on ABC.
func (s cocoaSources) selectSource(id string) {
	ok := tisSelect(id)
	if ctx := s.cw.view.Send("inputContext"); ctx != 0 {
		ctx.Send("setSelectedKeyboardInputSource:", darwin.String(id))
	}
	if cocoaDebug {
		println("radui: input source restored:", id, "ok:", ok, "now:", tisCurrentID())
	}
}

func (s cocoaSources) romanOnly(on bool) {
	ctx := s.cw.view.Send("inputContext")
	if ctx == 0 {
		return
	}
	if !on {
		ctx.Send("setAllowedInputSourceLocales:", darwin.ID(0))
		return
	}
	roman := darwin.Global("NSAllRomanInputSourcesLocaleIdentifier")
	if roman == 0 {
		return
	}
	ctx.Send("setAllowedInputSourceLocales:", darwin.Class("NSArray").Send("arrayWithObject:", roman))
}

// tisCurrentID returns the ID of the selected keyboard input source
// (TISCopyCurrentKeyboardInputSource), or "" if it can't be read.
func tisCurrentID() string {
	f := darwin.Func("TISCopyCurrentKeyboardInputSource")
	if f == 0 {
		return ""
	}
	src := ffi.Call(f)
	if src == 0 {
		return ""
	}
	defer darwin.CFRelease(src)
	get, key := darwin.Func("TISGetInputSourceProperty"), darwin.Global("kTISPropertyInputSourceID")
	if get == 0 || key == 0 {
		return ""
	}
	return darwin.ID(ffi.Call(get, src, uintptr(key))).GoString() // not owned: no release
}

// tisLayoutID is the ID of the keyboard layout in use, also under an
// input method, or "" if it cannot be read.
func tisLayoutID() string {
	f := darwin.Func("TISCopyCurrentKeyboardLayoutInputSource")
	get, key := darwin.Func("TISGetInputSourceProperty"), darwin.Global("kTISPropertyInputSourceID")
	if f == 0 || get == 0 || key == 0 {
		return ""
	}
	src := ffi.Call(f)
	if src == 0 {
		return ""
	}
	defer darwin.CFRelease(src)
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	return darwin.ID(ffi.Call(get, src, uintptr(key))).GoString() // not owned: no release
}

// tisSelect selects the enabled input source with this ID
// (TISCreateInputSourceList, TISSelectInputSource) and reports whether
// the system took it.
func tisSelect(id string) bool {
	list, sel := darwin.Func("TISCreateInputSourceList"), darwin.Func("TISSelectInputSource")
	key := darwin.Global("kTISPropertyInputSourceID")
	if list == 0 || sel == 0 || key == 0 || id == "" {
		return false
	}
	props := darwin.Class("NSDictionary").Send("dictionaryWithObject:forKey:", darwin.String(id), key)
	arr := ffi.Call(list, uintptr(props), 0)
	if arr == 0 {
		return false
	}
	defer darwin.CFRelease(arr)
	a := darwin.ID(arr)
	if a.SendUint("count") == 0 {
		return false
	}
	return int32(ffi.Call(sel, uintptr(a.Send("objectAtIndex:", uint64(0))))) == 0
}

// newSecureEventInput returns the secure event input switch: Carbon's
// EnableSecureEventInput and DisableSecureEventInput, which hide key
// events from other processes (event taps and keyloggers) and show the
// secure input state to the user, as NSSecureTextField does while it
// edits. The system keeps a count per process, so every call is made
// through secureInput, which keeps it balanced. A process that exits
// drops its count.
func newSecureEventInput() secureInput {
	on, off := darwin.Func("EnableSecureEventInput"), darwin.Func("DisableSecureEventInput")
	if on == 0 || off == 0 {
		return secureInput{}
	}
	return secureInput{
		// EnableSecureEventInput returns an OSStatus. On failure the
		// system count did not go up, so it is not treated as held and
		// no Disable is owed; the next check tries again.
		enable: func() bool {
			st := int32(ffi.Call(on))
			if st != 0 && cocoaDebug {
				println("radui: EnableSecureEventInput failed:", st)
			}
			return st == 0
		},
		disable: func() { ffi.Call(off) },
	}
}

// updateSecureInput turns secure event input on while a password field
// has the keyboard and the app is active, and off otherwise. It runs
// after every focus check (pollState), spec change and window close.
//
// pollState doesn't run while AppKit runs a loop of its own, so code
// that blocks in one (runModal, as the file dialog in desktop_darwin.go
// does) must call b.secure.set(false) before it; the next pollState
// turns it back on if a password field still has the keyboard.
func (b *cocoaBackend) updateSecureInput() {
	cw := b.kbFocus
	var text *TextInputSpec
	if cw != nil {
		text = cw.text
	}
	active := cw != nil && b.nsapp.SendBool("isActive")
	b.secure.set(wantSecureInput(active, cw != nil, text))
}

// updateCaret points firstRectForCharacterRange: at the caret, in screen
// coordinates, so candidate windows open next to it.
func (cw *cocoaWindow) updateCaret() {
	if cw.text == nil {
		return
	}
	s := cw.text
	h := cw.view.SendRect("bounds").Size.H
	r := darwin.Rect{
		Origin: darwin.Point{X: s.CaretX, Y: h - s.CaretY - s.CaretH},
		Size:   darwin.Size{W: max(s.CaretW, 1), H: max(s.CaretH, 1)},
	}
	r = cw.view.SendRect("convertRect:toView:", r, darwin.ID(0))
	r = cw.win.SendRect("convertRectToScreen:", r)
	darwin.SetReply("firstRectForCharacterRange:actualRange:", darwin.Reply{
		F: [4]float64{r.Origin.X, r.Origin.Y, r.Size.W, r.Size.H}, Stret: true,
	})
}

// imeKeyDown gives a key press to the input method. It reports whether
// the input method consumed the press as part of composing (no KeyEvent
// should be sent), and otherwise the text the press typed. A press that
// ends a composition and is still a key of its own (Return after a dead
// key) sends its IMEEvent and reports false.
func (b *cocoaBackend) imeKeyDown(cw *cocoaWindow, ev darwin.ID) (composing bool, typed string) {
	ctx := cw.view.Send("inputContext")
	if ctx == 0 {
		return false, ""
	}
	cw.updateCaret()
	b.drainStub() // calls that came outside a key press, such as from the Character Viewer
	code := uint16(ev.SendUint("keyCode"))
	// appKey: a menu item's key must not choose the item (see handle),
	// and sendEvent: would let it. A drag of ours that AppKit runs has
	// the stub's one trigger.
	if imeModeKey(code, b.mods) && b.dnd.session == 0 && !b.menus.appKey(ev, KeyUnknown, b.mods, b.flags) {
		b.sendModeKey(ctx, ev)
	} else {
		ctx.SendBool("handleEvent:", ev)
	}
	calls, _ := darwin.Recorded()
	calls = darwin.Dispatch(calls)
	return b.imeCalls(cw, b.splitDnD(calls), int(code))
}

// sendModeKey gives a press of Eisu or Kana to the input method by way
// of -[NSApplication sendEvent:]. Given straight to handleEvent:, as
// other presses are, these two change no input mode (#494). AppKit sends
// the press on to the first responder's keyDown:, where NSTextView calls
// handleEvent:. The content view's keyDown: can't call into Go, so the
// stub makes that call itself while AppKit is still dispatching.
func (b *cocoaBackend) sendModeKey(ctx, ev darwin.ID) {
	darwin.TriggerRecorded("keyDown:", ctx, "handleEvent:", ev)
	b.nsapp.Send("sendEvent:", ev)
	darwin.TriggerRecorded("", 0, "", 0) // if it never got to a view
}

// drainStub handles the calls the content views recorded outside a key
// press: drag and drop, and text from the Character Viewer, a click in a
// candidate window or dictation.
//
// Each call is handled for the window whose view received it, with that
// window's text input spec, not for the key window: the key window may
// have changed since the call was recorded, and a call recorded in a
// password field must not be printed by RADUI_COCOA_DEBUG (#81) or typed
// with another window's spec. Calls for a window that is gone or has no
// text input are dropped.
func (b *cocoaBackend) drainStub() {
	calls, _ := darwin.Recorded()
	calls = darwin.Dispatch(calls)
	if len(calls) == 0 {
		return
	}
	calls = b.splitDnD(calls)
	for len(calls) > 0 {
		// The run of consecutive calls received by one view.
		n := 1
		for n < len(calls) && calls[n].Self == calls[0].Self {
			n++
		}
		run := calls[:n]
		calls = calls[n:]
		cw := b.windowForView(run[0].Self)
		if cw == nil || cw.text == nil {
			if cocoaDebug {
				// No text: the field may be gone or have been a
				// password field. The count shows text that arrived
				// (from the Character Viewer, say) while no text field
				// had the keyboard.
				println("radui ime: dropped", len(run), "calls: no text field has the keyboard in that window")
			}
			releaseCallObjects(run)
			continue
		}
		if _, typed := b.imeCalls(cw, run, -1); typed != "" && printable(typed) {
			b.app.push(TextEvent{cw.w, typed})
		}
	}
}

// splitDnD handles the drag-and-drop calls and returns the rest, without
// those of keyDown:, which carry nothing (sendModeKey).
func (b *cocoaBackend) splitDnD(calls []darwin.Call) []darwin.Call {
	var dnd, rest []darwin.Call
	for _, c := range calls {
		if isDnDCall(c.Sel) {
			dnd = append(dnd, c)
		} else if c.Sel != darwin.Sel("keyDown:") {
			rest = append(rest, c)
		}
	}
	if len(dnd) > 0 {
		b.dndCalls(dnd)
	}
	return rest
}

func isTextCall(sel darwin.SEL) bool {
	return sel == darwin.Sel("insertText:replacementRange:") || sel == darwin.Sel("insertText:") ||
		sel == darwin.Sel("setMarkedText:selectedRange:replacementRange:")
}

func releaseCallObjects(calls []darwin.Call) {
	for _, c := range calls {
		if isTextCall(c.Sel) {
			c.Arg(2).Release()
		}
	}
}

// imeCalls turns the recorded NSTextInputClient calls into events. Text
// inserted with nothing marked before or after is plain typing, returned
// for the caller to send as a TextEvent; anything else is composition,
// sent as one IMEEvent. key is the virtual key code of the press that made
// the calls, or -1; composing is false when the app is to get that press
// too (imeKeyEnds).
func (b *cocoaBackend) imeCalls(cw *cocoaWindow, calls []darwin.Call, key int) (composing bool, typed string) {
	password := cw.text != nil && cw.text.Password
	if cocoaDebug {
		for _, c := range calls {
			txt := ""
			if isTextCall(c.Sel) {
				// A call received by another view (dropped below) is
				// hidden too: its window's spec is not known here.
				txt = imeDebugText(c.Arg(2).Text(), c.Arg(2).Send("className").GoString(), password || c.Self != cw.view)
			}
			println("radui ime:", darwin.SelName(c.Sel), txt, c.Ints[3], c.Ints[4])
		}
	}
	wasMarked := cw.marked != ""
	var commit string
	marked, markedChanged := cw.marked, false
	curBegin, curEnd := -1, -1
	command := false // the key came back as a command
	for _, c := range calls {
		if c.Self != cw.view {
			if isTextCall(c.Sel) {
				c.Arg(2).Release()
			}
			continue
		}
		switch c.Sel {
		case darwin.Sel("insertText:replacementRange:"), darwin.Sel("insertText:"):
			t := c.Arg(2)
			commit += t.Text()
			t.Release()
			if marked != "" {
				marked, markedChanged = "", true
			}
		case darwin.Sel("setMarkedText:selectedRange:replacementRange:"):
			t := c.Arg(2)
			if password {
				t.Release() // no composing in a password field
				continue
			}
			marked, markedChanged = t.Text(), true
			t.Release()
			loc, n := c.Ints[3], c.Ints[4]
			curBegin = utf16ToByte(marked, int(loc))
			curEnd = utf16ToByte(marked, int(loc+n))
		case darwin.Sel("unmarkText"):
			if password {
				continue
			}
			// The marked text becomes final as it is.
			commit += marked
			marked, markedChanged = "", true
		case darwin.Sel("doCommandBySelector:"):
			// noop: is a key that has no command.
			command = command || darwin.SEL(c.Ints[2]) != darwin.Sel("noop:")
		}
	}
	if !wasMarked && !markedChanged {
		return false, commit
	}
	pass := false
	if key >= 0 && wasMarked && marked == "" {
		commit, pass = imeKeyEnds(cw.marked, commit, command, macKeys[uint16(key)] == KeyBackspace)
	}
	cw.marked = marked
	setMarked(marked)
	if marked == "" {
		curBegin, curEnd = -1, -1
	}
	b.app.push(IMEEvent{Window: cw.w, Preedit: marked, CursorBegin: curBegin, CursorEnd: curEnd, Commit: commit})
	return !pass, ""
}
