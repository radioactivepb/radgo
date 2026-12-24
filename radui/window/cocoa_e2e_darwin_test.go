//go:build darwin

package window

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The macOS end-to-end tests open real windows. They need a logged-in
// session and take keyboard focus for a moment, so they only run with
// RADUI_E2E=1. Input is synthesized with posted NSEvents, so nothing the
// user types is involved.

func needE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
}

// pump runs the loop for d and returns the events it saw.
func pump(a *App, d time.Duration) []Event {
	var out []Event
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		for ev := range a.PollTimeout(10 * time.Millisecond) {
			out = append(out, ev)
		}
	}
	return out
}

func find[T Event](evs []Event) (T, bool) {
	for _, e := range evs {
		if v, ok := e.(T); ok {
			return v, true
		}
	}
	var zero T
	return zero, false
}

func findAll[T Event](evs []Event) []T {
	var out []T
	for _, e := range evs {
		if v, ok := e.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

func post(ev darwin.ID) {
	darwin.Class("NSApplication").Send("sharedApplication").Send("postEvent:atStart:", ev, false)
}

// postKey posts a key press or release to window number win. The last two
// arguments of keyEventWithType:... (BOOL isARepeat, unsigned short
// keyCode) fall past the eight integer registers on arm64, where Apple's
// ABI packs them into one stack slot; on amd64 they still fit registers.
func postKey(win int, down bool, code uint16, flags uint64, chars string) {
	postKeyFull(win, down, code, flags, chars, chars)
}

// postKeyFull is postKey with separate charactersIgnoringModifiers.
func postKeyFull(win int, down bool, code uint16, flags uint64, chars, plain string) {
	typ := uint64(evKeyUp)
	if down {
		typ = evKeyDown
	}
	f := new(ffi.Frame)
	f.Int(uintptr(darwin.Class("NSEvent"))).
		Int(uintptr(darwin.Sel("keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:"))).
		Int(uintptr(typ)).Float(0).Float(0).Int(uintptr(flags)).Float(0).Int(uintptr(win)).Int(0).
		Int(uintptr(darwin.String(chars))).Int(uintptr(darwin.String(plain)))
	if isArm64 {
		f.Stack(uintptr(code) << 16) // isARepeat=NO at byte 0, keyCode at byte 2
	} else {
		f.Int(0).Int(uintptr(code))
	}
	if err := f.Call(darwin.Func("objc_msgSend")); err != nil {
		panic(err)
	}
	post(darwin.ID(f.R0))
}

// postMouse posts a mouse event at x, y in window coordinates (y up).
func postMouse(win int, typ uint64, x, y float64) {
	ev := darwin.Class("NSEvent").Send("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
		typ, darwin.Point{X: x, Y: y}, uint64(0), 0.0, win, darwin.ID(0), 0, 1, 1.0)
	post(ev)
}

func TestCocoaWindowE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e", Width: 320, Height: 240})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		evs := pump(a, 300*time.Millisecond)
		r, ok := find[ResizeEvent](evs)
		if !ok || r.Width != 320 || r.Height != 240 {
			t.Errorf("first resize = %+v, %v", r, ok)
		}
		if w.Scale() <= 0 {
			t.Errorf("scale %v", w.Scale())
		}
		fw, fh := w.FramebufferSize()
		if fw != int(320*w.Scale()+0.5) || fh != int(240*w.Scale()+0.5) {
			t.Errorf("framebuffer %dx%d at scale %v", fw, fh, w.Scale())
		}

		// A presented frame becomes the layer's contents, and the
		// IOSurface holds what was drawn.
		w.Framebuffer().Clear(gfx.RGBA(10, 200, 30, 255))
		if err := w.Present(); err != nil {
			t.Error(err)
		}
		if got := darwin.ID(cw.layer.Send("contents")); got != darwin.ID(cw.shown.Ref) {
			t.Errorf("layer contents %#x, want surface %#x", got, cw.shown.Ref)
		}
		pix, err := cw.shown.Lock()
		if err == nil {
			t.Logf("first pixel bytes % x", pix[:4])
			cw.shown.Unlock()
		}
		evs = pump(a, 300*time.Millisecond)
		if !w.Focused() {
			t.Log("window did not become key (another app kept focus); keyboard checks skipped")
		}
		num := int(cw.win.SendUint("windowNumber"))

		// Keyboard: 'a' (key code 0) types "a".
		if w.Focused() {
			postKey(num, true, 0, 0, "a")
			postKey(num, false, 0, 0, "a")
			evs = pump(a, 200*time.Millisecond)
			keys := findAll[KeyEvent](evs)
			if len(keys) != 2 || keys[0].Key != KeyA || !keys[0].Pressed || keys[1].Pressed {
				t.Errorf("key events %+v", keys)
			}
			if te, ok := find[TextEvent](evs); !ok || te.Text != "a" {
				t.Errorf("text event %+v, %v", te, ok)
			}
			// Shift+2 types "@" on a US layout; the layout decides, so only log.
			postKey(num, true, 0x13, darwin.FlagShift, "@")
			postKey(num, false, 0x13, darwin.FlagShift, "@")
			te, _ := find[TextEvent](pump(a, 200*time.Millisecond))
			t.Logf("shift+2 typed %q", te.Text)
			// Command-W goes through the Window menu and closes.
			postKey(num, true, 0x0D, darwin.FlagCommand, "w")
			postKey(num, false, 0x0D, darwin.FlagCommand, "w")
			if c, ok := find[CloseEvent](pump(a, 200*time.Millisecond)); !ok || c.Window != w {
				t.Errorf("Command-W: close event %v", ok)
			}
		}

		// Mouse: a click at (50, 40) from the top left.
		postMouse(num, evMouseMoved, 50, 200)
		postMouse(num, evLeftDown, 50, 200)
		postMouse(num, evLeftUp, 50, 200)
		evs = pump(a, 200*time.Millisecond)
		btns := findAll[ButtonEvent](evs)
		if len(btns) != 2 || btns[0].Button != ButtonLeft || !btns[0].Pressed || btns[0].X != 50 || btns[0].Y != 40 || btns[1].Pressed {
			t.Errorf("button events %+v", btns)
		}
		if p, ok := find[PointerEvent](evs); !ok || p.X != 50 || p.Y != 40 {
			t.Errorf("pointer event %+v, %v", p, ok)
		}

		// The close button reports a CloseEvent instead of closing.
		cw.closeBtn.Send("performClick:", darwin.ID(0))
		if c, ok := find[CloseEvent](pump(a, 200*time.Millisecond)); !ok || c.Window != w {
			t.Errorf("close button: close event %v", ok)
		}
		if !cw.win.SendBool("isVisible") {
			t.Error("window hid itself on the close button")
		}

		// Title, state and resize from the app.
		w.SetTitle("renamed")
		if got := cw.win.Send("title").GoString(); got != "renamed" {
			t.Errorf("title %q", got)
		}
		cw.win.Send("setContentSize:", darwin.Size{W: 400, H: 300})
		if r, ok := find[ResizeEvent](pump(a, 200*time.Millisecond)); !ok || r.Width != 400 || r.Height != 300 {
			t.Errorf("resize after setContentSize: %+v, %v", r, ok)
		}
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}

func TestCocoaClipboardE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		// Save every item and type on the clipboard as raw data, and put
		// them all back afterwards.
		pb := darwin.Class("NSPasteboard").Send("generalPasteboard")
		type saved struct {
			types, data []darwin.ID
		}
		var items []saved
		list := pb.Send("pasteboardItems")
		for i := range int(list.SendUint("count")) {
			it := list.Send("objectAtIndex:", i)
			var sv saved
			types := it.Send("types")
			for j := range int(types.SendUint("count")) {
				ty := types.Send("objectAtIndex:", j)
				if d := it.Send("dataForType:", ty); d != 0 {
					sv.types = append(sv.types, ty.Retain())
					sv.data = append(sv.data, d.Retain())
				}
			}
			items = append(items, sv)
		}
		defer func() {
			pb.Send("clearContents")
			arr := darwin.Class("NSMutableArray").Send("array")
			for _, sv := range items {
				it := darwin.Alloc("NSPasteboardItem")
				for k := range sv.types {
					it.Send("setData:forType:", sv.data[k], sv.types[k])
					sv.types[k].Release()
					sv.data[k].Release()
				}
				arr.Send("addObject:", it)
				it.Release()
			}
			if len(items) > 0 && !pb.SendBool("writeObjects:", arr) {
				t.Error("could not restore the clipboard")
			}
		}()
		want := "radui ✓ clipboard\nline 2"
		a.SetClipboard(want)
		if got, ok := a.Clipboard(); !ok || got != want {
			t.Errorf("clipboard = %q, %v", got, ok)
		}
		a.SetPrimarySelection("primary")
		if got, _ := a.PrimarySelection(); got != "primary" {
			t.Errorf("primary = %q", got)
		}
	})
}

func TestCocoaAppearanceE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		look := a.Appearance()
		t.Logf("appearance %+v", look)
		if !look.HasAccent {
			t.Error("no accent colour")
		}
	})
}

func TestCocoaPopupE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "popups", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 200*time.Millisecond)
		p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, Width: 100, Height: 80, Margin: 5})
		if err != nil {
			t.Error(err)
			return
		}
		p.Framebuffer().Clear(gfx.RGBA(0, 0, 255, 255))
		p.Present()
		pump(a, 200*time.Millisecond)
		if x, y := p.Position(); x != 15 || y != 45 {
			t.Errorf("popup at %d,%d, want 15,45", x, y)
		}
		if pw, ph := p.Size(); pw != 110 || ph != 90 {
			t.Errorf("popup size %dx%d", pw, ph)
		}
		// Its screen frame sits at the anchor below the parent's top edge.
		pcw, tcw := p.be.(*cocoaWindow), w.be.(*cocoaWindow)
		pf := pcw.win.SendRect("frame")
		cr := tcw.win.SendRect("contentRectForFrameRect:", tcw.win.SendRect("frame"))
		if dx, dy := pf.Origin.X-cr.Origin.X, (cr.Origin.Y+cr.Size.H)-(pf.Origin.Y+pf.Size.H); dx != 15 || dy != 45 {
			t.Errorf("popup frame offset %v,%v from content top left, want 15,45", dx, dy)
		}
		if pcw.win.Send("parentWindow") != tcw.win {
			t.Error("popup is not a child window")
		}
		sub, err := p.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 60, W: 100, H: 20}, Side: PopupRight, Width: 50, Height: 40})
		if err != nil {
			t.Error(err)
			return
		}
		sub.Framebuffer().Clear(gfx.RGBA(255, 0, 0, 255))
		sub.Present()
		pump(a, 100*time.Millisecond)
		if x, y := sub.Position(); x != 120 || y != 60 {
			t.Errorf("submenu at %d,%d, want 120,60", x, y)
		}
		sub.Close()
		p.Close()
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}

var isArm64 = runtime.GOARCH == "arm64"

// TestCocoaFileDialogE2E runs the real panels. The open panel is
// cancelled by aborting the modal session after a second. With
// RADUI_E2E_DIALOG=1 a save panel then waits for a person to click Save,
// which must choose the suggested name in a temporary folder.
func TestCocoaFileDialogE2E(t *testing.T) {
	needE2E(t)
	dir := t.TempDir()
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "dialogs", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 200*time.Millisecond)
		nsapp := darwin.Class("NSApplication").Send("sharedApplication")
		modes := darwin.Class("NSArray").Send("arrayWithObject:", darwin.Global("NSModalPanelRunLoopMode"))

		nsapp.Send("performSelector:withObject:afterDelay:inModes:", darwin.Sel("abortModal"), darwin.ID(0), 1.0, modes)
		id := w.ShowFileDialog(FileDialog{Mode: OpenFiles, Title: "radui test: cancelled automatically",
			Filters: []FileFilter{{Name: "Text", Patterns: []string{"*.txt"}}}})
		ev, ok := find[FileDialogEvent](pump(a, 100*time.Millisecond))
		if !ok || ev.ID != id || ev.Err != ErrDialogCancelled || len(ev.Paths) != 0 {
			t.Errorf("open panel: %+v, %v", ev, ok)
		}

		// The panels' contents run in a separate service process, so
		// nothing synthesized here can press Save. Accepting is checked by
		// hand: RADUI_E2E_DIALOG=1 waits for a person to click Save.
		if os.Getenv("RADUI_E2E_DIALOG") == "" {
			w.Close()
			pump(a, 100*time.Millisecond)
			return
		}
		id = w.ShowFileDialog(FileDialog{Mode: SaveFile, Title: "radui test: click Save",
			Folder: dir, Name: "radui-test.txt", Filters: []FileFilter{{Name: "Text", Patterns: []string{"*.txt"}}}, Filter: 0})
		ev, ok = find[FileDialogEvent](pump(a, 100*time.Millisecond))
		want := dir + "/radui-test.txt"
		if !ok || ev.ID != id || ev.Err != nil || len(ev.Paths) != 1 {
			t.Errorf("save panel: %+v, %v", ev, ok)
		} else if real, _ := filepath.EvalSymlinks(filepath.Dir(ev.Paths[0])); filepath.Join(real, filepath.Base(ev.Paths[0])) != mustEval(want) {
			t.Errorf("save panel chose %q, want %q", ev.Paths[0], want)
		}
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}

func mustEval(p string) string {
	d, err := filepath.EvalSymlinks(filepath.Dir(p))
	if err != nil {
		return p
	}
	return filepath.Join(d, filepath.Base(p))
}

// TestCocoaIMEE2E checks text input through the NSTextInputClient view:
// plain typing through the input context, marked text and commits as an
// input method sends them, text from outside a key press, and the caret
// rectangle candidate windows are placed by.
func TestCocoaIMEE2E(t *testing.T) {
	needE2E(t)
	notKey := false
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "ime", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 300*time.Millisecond)
		if !w.Focused() {
			notKey = true
			return
		}
		cw := w.be.(*cocoaWindow)
		if cw.view.Send("className").GoString() != contentViewClass {
			t.Errorf("content view is %s", cw.view.Send("className").GoString())
		}
		w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})
		num := int(cw.win.SendUint("windowNumber"))

		// Plain typing still gives KeyEvent and TextEvent.
		postKey(num, true, 0, 0, "a")
		postKey(num, false, 0, 0, "a")
		evs := pump(a, 200*time.Millisecond)
		if te, ok := find[TextEvent](evs); !ok || te.Text != "a" {
			t.Errorf("plain key: text %+v, %v (events %v)", te, ok, evs)
		}
		if k, ok := find[KeyEvent](evs); !ok || k.Key != KeyA {
			t.Errorf("plain key: key event %+v, %v", k, ok)
		}

		// An input method composing: AppKit calls the view's
		// NSTextInputClient methods, here directly, as an input method
		// would during or between key presses.
		cw.view.Send("setMarkedText:selectedRange:replacementRange:", darwin.String("にほ"), uint64(2), uint64(0), uint64(nsNotFound), uint64(0))
		evs = pump(a, 100*time.Millisecond)
		im, ok := find[IMEEvent](evs)
		if !ok || im.Preedit != "にほ" || im.CursorBegin != 6 || im.CursorEnd != 6 || im.Commit != "" {
			t.Errorf("marked text: IME event %+v, %v", im, ok)
		}
		if !cw.view.SendBool("hasMarkedText") {
			t.Error("hasMarkedText is NO while composing")
		}
		f := new(ffi.Frame)
		f.Int(uintptr(cw.view)).Int(uintptr(darwin.Sel("markedRange")))
		f.Call(darwin.Func("objc_msgSend"))
		if f.R0 != 0 || f.R1 != 2 {
			t.Errorf("markedRange = %d, %d", f.R0, f.R1)
		}
		cw.view.Send("insertText:replacementRange:", darwin.String("日本"), uint64(nsNotFound), uint64(0))
		evs = pump(a, 100*time.Millisecond)
		im, ok = find[IMEEvent](evs)
		if !ok || im.Commit != "日本" || im.Preedit != "" || im.CursorBegin != -1 {
			t.Errorf("commit: IME event %+v, %v", im, ok)
		}
		if _, ok := find[TextEvent](evs); ok {
			t.Error("commit also sent a TextEvent")
		}
		if cw.view.SendBool("hasMarkedText") {
			t.Error("hasMarkedText is YES after the commit")
		}
		// Text inserted outside composition (the Character Viewer) is
		// plain text.
		cw.view.Send("insertText:replacementRange:", darwin.String("😀"), uint64(nsNotFound), uint64(0))
		if te, ok := find[TextEvent](pump(a, 100*time.Millisecond)); !ok || te.Text != "😀" {
			t.Errorf("inserted emoji: %+v, %v", te, ok)
		}
		// Disabling text input while composing discards the marked text.
		cw.view.Send("setMarkedText:selectedRange:replacementRange:", darwin.String("x"), uint64(1), uint64(0), uint64(nsNotFound), uint64(0))
		pump(a, 50*time.Millisecond)
		w.DisableTextInput()
		if cw.view.SendBool("hasMarkedText") {
			t.Error("marked text survived DisableTextInput")
		}
		w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})

		// The caret rectangle the input method asks for is in screen
		// coordinates.
		r := cw.view.SendRect("firstRectForCharacterRange:actualRange:", uint64(0), uint64(0), darwin.ID(0))
		t.Logf("caret rect on screen %+v", r)
		if r.Size.H != 16 || r.Size.W != 1 {
			t.Errorf("caret rect %+v", r)
		}
		w.DisableTextInput()
		w.Close()
		pump(a, 100*time.Millisecond)
	})
	if notKey {
		t.Skip("the window did not become key: another app keeps the keyboard, or the runner's session is locked")
	}
}

// TestCocoaDeadKeyE2E types Option+E, the US layout's acute accent, and
// then a key that types no character: the commit has no control character
// (#376).
func TestCocoaDeadKeyE2E(t *testing.T) {
	needE2E(t)
	skip := ""
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "dead key", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 300*time.Millisecond)
		if !w.Focused() {
			skip = "the window did not become key: another app keeps the keyboard, or the runner's session is locked"
			return
		}
		cw := w.be.(*cocoaWindow)
		w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})
		num := int(cw.win.SendUint("windowNumber"))
		for _, c := range []struct {
			name   string
			code   uint16
			chars  string
			commit string
			key    Key // the KeyEvent that follows, if any
		}{
			{"Backspace", 0x33, "\x7f", "", KeyUnknown},
			{"Return", 0x24, "\r", "´", KeyEnter},
			{"Escape", 0x35, "\x1b", "´", KeyEscape},
			{"E", 0x0e, "e", "é", KeyUnknown},
		} {
			const option = 1 << 19
			postKeyFull(num, true, 0x0e, option, "", "e")
			postKeyFull(num, false, 0x0e, option, "", "e")
			evs := pump(a, 200*time.Millisecond)
			if im, ok := find[IMEEvent](evs); !ok || im.Preedit != "´" {
				skip = "Option+E is no dead key here (another keyboard layout)"
				t.Logf("events %v", evs)
				return
			}
			postKey(num, true, c.code, 0, c.chars)
			postKey(num, false, c.code, 0, c.chars)
			evs = pump(a, 200*time.Millisecond)
			t.Logf("%s: %+v", c.name, evs)
			im, ok := find[IMEEvent](evs)
			if !ok || im.Preedit != "" || im.Commit != c.commit {
				t.Errorf("%s: IME event %+v, %v, want commit %q", c.name, im, ok, c.commit)
			}
			if k, _ := find[KeyEvent](evs); k.Key != c.key {
				t.Errorf("%s: key event %v, want %v", c.name, k.Key, c.key)
			}
			if te, ok := find[TextEvent](evs); ok {
				t.Errorf("%s: text %q", c.name, te.Text)
			}
		}
	})
	if skip != "" && !t.Failed() {
		t.Skip(skip)
	}
}

// TestCocoaCloseComposingE2E closes a window in the middle of a
// composition: the marked-text replies, shared by every view, must not
// keep reporting it to the other windows (#165).
func TestCocoaCloseComposingE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		other, err := a.NewWindow(Options{Title: "other", Width: 200, Height: 100})
		if err != nil {
			t.Error(err)
			return
		}
		w, err := a.NewWindow(Options{Title: "composing", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 300*time.Millisecond)
		cw, ocw := w.be.(*cocoaWindow), other.be.(*cocoaWindow)
		w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})
		cw.view.Send("setMarkedText:selectedRange:replacementRange:", darwin.String("にほ"), uint64(2), uint64(0), uint64(nsNotFound), uint64(0))
		pump(a, 100*time.Millisecond)
		if !ocw.view.SendBool("hasMarkedText") {
			t.Log("the replies are not shared here; nothing to check")
			return
		}
		w.Close()
		pump(a, 100*time.Millisecond)
		if ocw.view.SendBool("hasMarkedText") {
			t.Error("another window reports marked text after the composing window closed")
		}
		f := new(ffi.Frame)
		f.Int(uintptr(ocw.view)).Int(uintptr(darwin.Sel("markedRange")))
		f.Call(darwin.Func("objc_msgSend"))
		if f.R0 != nsNotFound {
			t.Errorf("markedRange = %d, %d after the composing window closed", f.R0, f.R1)
		}
	})
}

// TestCocoaPasswordE2E checks that a Password spec keeps the input
// method out (issue #61): marked text is ignored, keys are typed with the
// layout, the context allows only Roman sources, and secure event input
// is held only while the field has the keyboard.
func TestCocoaPasswordE2E(t *testing.T) {
	needE2E(t)
	notKey := false
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "password", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 300*time.Millisecond)
		if !w.Focused() {
			notKey = true
			return
		}
		cw := w.be.(*cocoaWindow)
		b := cw.b
		secureOn := func() bool { return ffi.Call(darwin.Func("IsSecureEventInputEnabled"))&0xff != 0 }
		pw := TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16, Password: true}

		// A composition carried into the password field is dropped.
		w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})
		cw.view.Send("setMarkedText:selectedRange:replacementRange:", darwin.String("にほ"), uint64(2), uint64(0), uint64(nsNotFound), uint64(0))
		pump(a, 100*time.Millisecond)
		w.EnableTextInput(pw)
		if cw.view.SendBool("hasMarkedText") {
			t.Error("marked text survived the switch to a password field")
		}
		if im, ok := find[IMEEvent](pump(a, 100*time.Millisecond)); !ok || im.Preedit != "" || im.Commit != "" {
			t.Errorf("switch to password: IME event %+v, %v", im, ok)
		}
		if !b.secure.on || !secureOn() {
			t.Errorf("secure input: held %v, system %v; want both on", b.secure.on, secureOn())
		}
		locales := cw.view.Send("inputContext").Send("allowedInputSourceLocales")
		if locales == 0 || locales.SendUint("count") != 1 {
			t.Errorf("allowed input source locales %v", locales)
		}

		// Typing gives KeyEvent and TextEvent without the input method.
		num := int(cw.win.SendUint("windowNumber"))
		postKey(num, true, 0, 0, "a")
		postKey(num, false, 0, 0, "a")
		evs := pump(a, 200*time.Millisecond)
		if te, ok := find[TextEvent](evs); !ok || te.Text != "a" {
			t.Errorf("password key: text %+v, %v (events %v)", te, ok, evs)
		}
		// An input method's marked text is ignored; inserted text is typed.
		cw.view.Send("setMarkedText:selectedRange:replacementRange:", darwin.String("x"), uint64(1), uint64(0), uint64(nsNotFound), uint64(0))
		evs = pump(a, 100*time.Millisecond)
		if im, ok := find[IMEEvent](evs); ok {
			t.Errorf("marked text in a password field sent %+v", im)
		}
		if cw.view.SendBool("hasMarkedText") {
			t.Error("hasMarkedText is YES in a password field")
		}
		cw.view.Send("insertText:replacementRange:", darwin.String("b"), uint64(nsNotFound), uint64(0))
		if te, ok := find[TextEvent](pump(a, 100*time.Millisecond)); !ok || te.Text != "b" {
			t.Errorf("inserted text: %+v, %v", te, ok)
		}

		// Caret updates resend the spec without a second Enable.
		pw.CaretX = 20
		w.EnableTextInput(pw)
		// A plain spec releases secure input and the locale limit.
		w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})
		if b.secure.on {
			t.Error("secure input held after the spec lost Password")
		}
		if l := cw.view.Send("inputContext").Send("allowedInputSourceLocales"); l != 0 {
			t.Errorf("allowed input source locales still %v", l)
		}
		// Leaving the password field selects the input source the user
		// had before it (#61, desktop-testing check 82). Needs a
		// non-Roman input method (Japanese, Pinyin) in Input Sources;
		// without one there is nothing to restore and this is skipped.
		// The selection is read system-wide (Text Input Sources, as the
		// menu bar shows it), not from the context's own record, which
		// could say Japanese while the menu bar stayed on ABC.
		ictx := cw.view.Send("inputContext")
		orig := tisCurrentID()
		im := ""
		if srcs := ictx.Send("keyboardInputSources"); srcs != 0 {
			for i := uint64(0); i < srcs.SendUint("count"); i++ {
				if id := srcs.Send("objectAtIndex:", i).GoString(); strings.Contains(id, ".inputmethod.") {
					im = id
					break
				}
			}
		}
		if im == "" {
			t.Log("no input method in Input Sources; source restore not checked")
		} else {
			tisSelect(im)
			pump(a, 100*time.Millisecond)
			w.EnableTextInput(pw)
			pump(a, 100*time.Millisecond)
			inPw := tisCurrentID()
			if inPw == im {
				t.Errorf("password field kept input method %s selected", im)
			}
			w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})
			pump(a, 100*time.Millisecond)
			if got := tisCurrentID(); got != im {
				t.Errorf("after the password field: input source %s, want %s back (in the field: %s)", got, im, inPw)
			}
			tisSelect(orig)
		}
		w.EnableTextInput(pw)
		w.DisableTextInput()
		if b.secure.on {
			t.Error("secure input held after DisableTextInput")
		}
		w.EnableTextInput(pw)
		w.Close()
		if b.secure.on {
			t.Error("secure input held after the window closed")
		}
		pump(a, 100*time.Millisecond)
		if secureOn() {
			t.Log("IsSecureEventInputEnabled still reports on: another process may hold it")
		}
	})
	if notKey {
		t.Skip("the window did not become key: another app keeps the keyboard, or the runner's session is locked")
	}
}

// lastDrop returns the last DropEvent of evs.
func lastDrop(evs []Event) (last DropEvent) {
	for _, ev := range evs {
		if e, ok := ev.(DropEvent); ok {
			last = e
		}
	}
	return last
}

// TestCocoaDropE2E drives the content view's NSDraggingDestination
// methods with a stand-in for AppKit's NSDraggingInfo, as AppKit does
// during a drag from another app.
func TestCocoaDropE2E(t *testing.T) {
	needE2E(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	refFile := filepath.Join(dir, "b c.txt")
	if err := os.WriteFile(refFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "drop", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 200*time.Millisecond)
		cw := w.be.(*cocoaWindow)

		info, err := darwin.DefineClass("RaduiTestDragInfo", "NSObject", nil, []darwin.Method{
			{Sel: "draggingPasteboard", Types: "@@:"},
			{Sel: "draggingLocation", Types: "{CGPoint=dd}@:"},
			{Sel: "draggingSequenceNumber", Types: "q@:"},
		})
		if err != nil {
			t.Error(err)
			return
		}
		pb := darwin.Class("NSPasteboard").Send("pasteboardWithUniqueName")
		defer pb.Send("releaseGlobally")
		item1 := darwin.Class("NSPasteboardItem").Send("alloc").Send("init")
		item1.SendBool("setString:forType:", darwin.String("hello drop"), darwin.String("public.utf8-plain-text"))
		item1.SendBool("setString:forType:", darwin.String("file:///tmp/a.txt"), darwin.String("public.file-url"))
		// Finder drags file reference URLs (file:///.file/id=...), which
		// must arrive as path URLs.
		item2 := darwin.Class("NSPasteboardItem").Send("alloc").Send("init")
		fileURL := darwin.Class("NSURL").Send("fileURLWithPath:", darwin.String(refFile))
		refURL := fileURL.Send("fileReferenceURL")
		wantURL := fileURL.Send("absoluteString").GoString()
		if refURL == 0 || !strings.Contains(refURL.Send("absoluteString").GoString(), "/.file/") {
			t.Errorf("no file reference URL for %s", refFile)
		} else {
			item2.SendBool("setString:forType:", refURL.Send("absoluteString"), darwin.String("public.file-url"))
		}
		pb.Send("clearContents")
		items := darwin.Class("NSMutableArray").Send("array")
		items.Send("addObject:", item1)
		items.Send("addObject:", item2)
		pb.SendBool("writeObjects:", items)
		darwin.SetReply("draggingPasteboard", darwin.Reply{R0: uintptr(pb)})
		at := func(x, y float64) { // content coordinates, top left
			darwin.SetReply("draggingLocation", darwin.Reply{F: [4]float64{x, 200 - y}})
		}
		drag := info.Send("alloc").Send("init")

		at(50, 40)
		if op := cw.view.SendUint("draggingEntered:", drag); op != dragOpCopy {
			t.Errorf("draggingEntered: = %d, want copy until the app has answered", op)
		}
		evs := pump(a, 100*time.Millisecond)
		enter, ok := find[DropEvent](evs)
		if !ok || enter.Kind != DropEnter || enter.X != 50 || enter.Y != 40 {
			t.Errorf("enter: %+v, %v", enter, ok)
		}
		t.Logf("offered %q", enter.Mimes)
		hasText, hasURIs := false, false
		for _, m := range enter.Mimes {
			hasText = hasText || m == "text/plain;charset=utf-8"
			hasURIs = hasURIs || m == "text/uri-list"
		}
		if !hasText || !hasURIs {
			t.Errorf("offered %q", enter.Mimes)
		}
		if op := cw.view.SendUint("draggingUpdated:", drag); op != dragOpNone {
			t.Errorf("draggingUpdated: = %d after the app dealt with the DropEnter and took nothing", op)
		}
		w.AcceptDrop("text/plain;charset=utf-8")
		at(60, 45)
		if op := cw.view.SendUint("draggingUpdated:", drag); op != dragOpCopy {
			t.Errorf("draggingUpdated: = %d after AcceptDrop", op)
		}
		if mv, ok := find[DropEvent](pump(a, 100*time.Millisecond)); !ok || mv.Kind != DropMove || mv.X != 60 || mv.Y != 45 {
			t.Errorf("move: %+v, %v", mv, ok)
		}
		if !cw.view.SendBool("performDragOperation:", drag) {
			t.Error("performDragOperation: said NO")
		}
		if dr, ok := find[DropEvent](pump(a, 100*time.Millisecond)); !ok || dr.Kind != DropDrop || dr.Mime != "text/plain;charset=utf-8" || string(dr.Data) != "hello drop" {
			t.Errorf("drop: %+v, %v", dr, ok)
		}

		// Files arrive as a URI list of every dragged item.
		cw.view.SendUint("draggingEntered:", drag)
		pump(a, 50*time.Millisecond)
		w.AcceptDrop("text/uri-list")
		cw.view.SendBool("performDragOperation:", drag)
		if dr, ok := find[DropEvent](pump(a, 100*time.Millisecond)); !ok || dr.Kind != DropDrop || string(dr.Data) != "file:///tmp/a.txt\r\n"+wantURL+"\r\n" {
			t.Errorf("file drop: %+v, %v (%q)", dr, ok, dr.Data)
		}

		// A type that wasn't offered isn't accepted, and leaving reports
		// DropLeave.
		cw.view.SendUint("draggingEntered:", drag)
		pump(a, 50*time.Millisecond)
		w.AcceptDrop("image/png")
		if op := cw.view.SendUint("draggingUpdated:", drag); op != dragOpNone {
			t.Errorf("draggingUpdated: = %d for a type not offered", op)
		}
		cw.view.Send("draggingExited:", drag)
		if lv, ok := find[DropEvent](pump(a, 100*time.Millisecond)); !ok || lv.Kind != DropLeave {
			t.Errorf("leave: %+v, %v", lv, ok)
		}

		// Let go before the app has heard of the drag, or of its last place
		// (#231): the app is asked first.
		const text, files = "text/plain;charset=utf-8", "text/uri-list"
		for _, tc := range []struct {
			name         string
			moved        bool // the app hears of the drag at 50,40, and it moves on
			first, there string
			want         DropKind
		}{
			{"taken", false, "", text, DropDrop},
			{"refused", false, "", "", DropLeave},
			{"taken after a move", true, text, text, DropDrop},
			{"another type where it was dropped", true, files, text, DropDrop},
			{"refused where it was dropped", true, text, "", DropLeave},
		} {
			var got []DropEvent
			poll := func() {
				for ev := range a.PollTimeout(10 * time.Millisecond) {
					if e, ok := ev.(DropEvent); ok {
						got = append(got, e)
						switch {
						case e.Kind != DropEnter && e.Kind != DropMove:
						case e.X == 150:
							w.AcceptDrop(tc.there)
						default:
							w.AcceptDrop(tc.first)
						}
					}
				}
			}
			want := []DropKind{DropEnter, tc.want}
			if tc.moved {
				want = []DropKind{DropEnter, DropMove, tc.want}
				at(50, 40)
			} else {
				at(150, 90)
			}
			if op := cw.view.SendUint("draggingEntered:", drag); op != dragOpCopy {
				t.Errorf("%s: draggingEntered: = %d", tc.name, op)
			}
			if tc.moved {
				poll()
				at(150, 90)
			}
			if op := cw.view.SendUint("draggingUpdated:", drag); op != dragOpCopy {
				t.Errorf("%s: draggingUpdated: = %d before the app has answered", tc.name, op)
			}
			cw.view.SendBool("performDragOperation:", drag)
			for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); {
				poll()
			}
			var kinds []DropKind
			for _, e := range got {
				kinds = append(kinds, e.Kind)
			}
			if last := got[max(len(got)-1, 0):]; !slices.Equal(kinds, want) || last[0].X != 150 || last[0].Y != 90 ||
				tc.want == DropDrop && string(last[0].Data) != "hello drop" {
				t.Errorf("%s: %+v, want %v, the last at 150,90", tc.name, got, want)
			}
			if d := &cw.b.dnd; d.win != nil || d.pb != 0 {
				t.Errorf("%s: a drop is left over", tc.name)
			}
		}

		// A source that takes its data back once its drag has ended.
		cw.view.SendUint("draggingEntered:", drag)
		pump(a, 50*time.Millisecond)
		w.AcceptDrop(text)
		at(140, 80)
		cw.view.SendBool("performDragOperation:", drag)
		cw.b.drainStub()
		pb.Send("clearContents")
		if dr := lastDrop(pump(a, 100*time.Millisecond)); dr.Kind != DropDrop || string(dr.Data) != "hello drop" {
			t.Errorf("a drop whose source cleared the pasteboard: %+v", dr)
		}
		again := darwin.Class("NSPasteboardItem").Send("alloc").Send("init")
		again.SendBool("setString:forType:", darwin.String("hello drop"), darwin.String("public.utf8-plain-text"))
		pb.SendBool("writeObjects:", darwin.Class("NSArray").Send("arrayWithObject:", again))
		again.Release()

		// The answer to a drag that has left is none to the next one.
		cw.view.SendUint("draggingEntered:", drag)
		cw.view.Send("draggingExited:", drag)
		cw.view.SendUint("draggingEntered:", drag)
		cw.view.SendBool("performDragOperation:", drag)
		enters := 0
		var end DropEvent
		for till := time.Now().Add(100 * time.Millisecond); time.Now().Before(till); {
			for ev := range a.PollTimeout(10 * time.Millisecond) {
				if e, ok := ev.(DropEvent); ok {
					if end = e; e.Kind == DropEnter {
						if enters++; enters == 1 {
							w.AcceptDrop(text)
						}
					}
				}
			}
		}
		if enters != 2 || end.Kind != DropLeave {
			t.Errorf("%d enters, then %+v; want two and a DropLeave, for only the first was accepted", enters, end)
		}

		// While a file panel runs, the app cannot answer.
		cw.b.runModal(func() {
			if a, b := cw.view.SendUint("draggingEntered:", drag), cw.view.SendUint("draggingUpdated:", drag); a != dragOpNone || b != dragOpNone {
				t.Errorf("behind a panel a drag is told %d and %d, want none", a, b)
			}
			cw.view.Send("draggingExited:", drag)
		})
		pump(a, 50*time.Millisecond)

		// The window closes with a drop waiting for its answer.
		cw.view.SendUint("draggingEntered:", drag)
		cw.view.SendBool("performDragOperation:", drag)
		cw.b.drainStub()
		if cw.b.dnd.pb == 0 {
			t.Error("the drop does not wait for the app's answer")
		}
		drag.Release()
		w.Close()
		if d := &cw.b.dnd; d.win != nil || d.pb != 0 {
			t.Error("the closed window still has a drop")
		}
		pump(a, 100*time.Millisecond)
	})
}

func TestCocoaMenuE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui menu e2e", Width: 320, Height: 240})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		pump(a, 300*time.Millisecond)
		cmd := func(k Key) Shortcut { return Shortcut{Mods: ModSuper, Key: k} }
		menus := []MenuItem{{Label: "File", Submenu: []MenuItem{
			{Label: "New", ID: 1, Shortcut: cmd(KeyN)},
			{Label: "Off", ID: 2, Shortcut: cmd(KeyD), Disabled: true},
			{Label: "Wrap", ID: 4, Checked: true},
			{Label: "Copy", ID: 5, Shortcut: cmd(KeyC)},
			{Label: "Quit", ID: 3, Role: MenuRoleQuit},
		}}}
		if !w.SetMenu(menus) {
			t.Error("SetMenu reported no native menu bar")
			return
		}
		bar := cw.b.nsapp.Send("mainMenu")
		if n := bar.SendUint("numberOfItems"); n != 4 { // app, File, Edit, Window
			t.Errorf("%d menus in the bar", n)
		}
		file := bar.Send("itemAtIndex:", 1).Send("submenu")
		if got := file.Send("title").GoString(); got != "File" {
			t.Errorf("second menu %q", got)
		}
		item := func(i int) darwin.ID { return file.Send("itemAtIndex:", i) }
		if k := item(0).Send("keyEquivalent").GoString(); k != "n" {
			t.Errorf("New key equivalent %q", k)
		}
		if item(1).SendBool("isEnabled") {
			t.Error("disabled item enabled")
		}
		if item(2).SendUint("state") != 1 {
			t.Error("checked item not on")
		}
		file.Send("performActionForItemAtIndex:", 0)
		if e, ok := find[MenuEvent](pump(a, 200*time.Millisecond)); !ok || e.ID != 1 || e.Window != w {
			t.Errorf("clicked New: %+v, %v", e, ok)
		}

		// State changes update the shown items in place.
		old := item(1)
		menus[0].Submenu[1].Disabled = false
		w.SetMenu(menus)
		if item(1) != old || !item(1).SendBool("isEnabled") {
			t.Error("enable did not update the item in place")
		}

		// A native file dialog disables the app's items, Quit and Close
		// included, and gives them back their own state afterwards.
		cw.b.menus.setModal(true)
		appMenu := bar.Send("itemAtIndex:", 0).Send("submenu")
		quit := appMenu.Send("itemAtIndex:", appMenu.SendUint("numberOfItems")-1)
		if item(0).SendBool("isEnabled") || quit.SendBool("isEnabled") {
			t.Error("modal: app item or Quit still enabled")
		}
		// The panel's text fields find the editing keys in the bar, and no
		// item of the app's with the same key, also when the bar is built
		// again.
		editing := func(when string, want bool) {
			first := cw.b.nsapp.Send("mainMenu").Send("itemAtIndex:", 0).Send("submenu").Send("itemAtIndex:", 0)
			if got := first.Send("keyEquivalent").GoString() == "z" && first.SendBool("isHidden"); got != want {
				t.Errorf("%s: editing keys in the bar: %v, want %v", when, got, want)
			}
			own := cw.b.nsapp.Send("mainMenu").Send("itemAtIndex:", 1).Send("submenu").Send("itemAtIndex:", 3)
			if got := own.Send("keyEquivalent").GoString(); (got == "") != want || (got != "" && got != "c") {
				t.Errorf("%s: the app's Copy item has the key %q", when, got)
			}
		}
		editing("modal", true)
		w.SetMenu(append(menus, MenuItem{Label: "More", Submenu: []MenuItem{{Label: "X", ID: 9}}}))
		editing("modal, menus changed", true)
		cw.b.menus.setModal(false)
		editing("after modal", false)
		w.SetMenu(menus)
		// The bar is a new one: look its items up again.
		cw.b.menus.setModal(true)
		bar = cw.b.nsapp.Send("mainMenu")
		file = bar.Send("itemAtIndex:", 1).Send("submenu")
		appMenu = bar.Send("itemAtIndex:", 0).Send("submenu")
		quit = appMenu.Send("itemAtIndex:", appMenu.SendUint("numberOfItems")-1)
		menus[0].Submenu[1].Disabled = true
		w.SetMenu(menus)
		cw.b.menus.setModal(false)
		if !item(0).SendBool("isEnabled") || item(1).SendBool("isEnabled") || !quit.SendBool("isEnabled") {
			t.Error("after modal: states not restored")
		}
		editing("after the second modal", false)

		num := int(cw.win.SendUint("windowNumber"))
		if w.Focused() {
			// The app items' key equivalents are only shown: the keys
			// arrive as KeyEvents, so a focused widget sees them first
			// (issue #94 review, finding 1), and choose nothing.
			postKey(num, true, 0x2D, darwin.FlagCommand, "n") // N
			postKey(num, false, 0x2D, darwin.FlagCommand, "n")
			evs := pump(a, 200*time.Millisecond)
			if e, ok := find[MenuEvent](evs); ok {
				t.Errorf("Command-N chose the menu item: %+v", e)
			}
			if k, ok := find[KeyEvent](evs); !ok || k.Key != KeyN || !k.Pressed || k.Mods&^ModCapsLock != ModSuper {
				t.Errorf("Command-N: key event %+v, %v", k, ok)
			}
			// The Quit role item has no Shortcut, so it gets Command-Q,
			// which chooses it natively: a MenuEvent, no CloseEvent.
			postKey(num, true, 0x0C, darwin.FlagCommand, "q") // Q
			postKey(num, false, 0x0C, darwin.FlagCommand, "q")
			evs = pump(a, 200*time.Millisecond)
			if e, ok := find[MenuEvent](evs); !ok || e.ID != 3 {
				t.Errorf("Command-Q: %+v, %v", e, ok)
			}
			if _, ok := find[CloseEvent](evs); ok {
				t.Error("Command-Q with a Quit item closed the window")
			}
			// A standard item's key equivalent still works natively:
			// Command-W (no app item has it) closes through the menu.
			postKey(num, true, 0x0D, darwin.FlagCommand, "w")
			postKey(num, false, 0x0D, darwin.FlagCommand, "w")
			if c, ok := find[CloseEvent](pump(a, 200*time.Millisecond)); !ok || c.Window != w {
				t.Errorf("Command-W: close event %v", ok)
			}
		} else {
			t.Log("window did not become key; key equivalents skipped")
		}

		w.SetMenu(nil)
		if n := cw.b.nsapp.Send("mainMenu").SendUint("numberOfItems"); n != 3 {
			t.Errorf("after SetMenu(nil): %d menus", n)
		}
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}

// Command-A reaches a text field in a native window, whether or not the app
// has an item with that key, and the app's own window again after it.
func TestCocoaEditKeysE2E(t *testing.T) {
	needE2E(t)
	for _, own := range []bool{false, true} {
		onMain(func() {
			a := NewApp()
			if a.Err() != nil {
				t.Error(a.Err())
				return
			}
			defer a.Close()
			w, err := a.NewWindow(Options{Title: "radui edit keys e2e", Width: 320, Height: 240})
			if err != nil {
				t.Error(err)
				return
			}
			if own {
				w.SetMenu([]MenuItem{{Label: "Edit", Submenu: []MenuItem{
					{Label: "Select All", ID: 1, Shortcut: Shortcut{Mods: ModSuper, Key: KeyA}}}}})
			}
			cw := w.be.(*cocoaWindow)
			pump(a, 300*time.Millisecond)

			const codeA = 0
			rect := darwin.Rect{Size: darwin.Size{W: 200, H: 100}}
			native := darwin.Class("NSWindow").Send("alloc").Send("initWithContentRect:styleMask:backing:defer:",
				rect, uint64(1), uint64(2), false)
			native.Send("setReleasedWhenClosed:", false)
			defer native.Release()
			text := darwin.Alloc("NSTextView")
			defer text.Release()
			text.Send("setString:", darwin.String("some text"))
			native.Send("setContentView:", text)
			native.Send("makeKeyAndOrderFront:", darwin.ID(0))
			native.Send("makeFirstResponder:", text)
			pump(a, 300*time.Millisecond)
			if !native.SendBool("isKeyWindow") {
				t.Error("the native window did not become key")
				return
			}
			n := int(native.SendUint("windowNumber"))
			postKey(n, true, codeA, darwin.FlagCommand, "a")
			postKey(n, false, codeA, darwin.FlagCommand, "a")
			if e, ok := find[KeyEvent](pump(a, 200*time.Millisecond)); ok {
				t.Errorf("own item %v: the app got %+v, meant for the native window", own, e)
			}
			text.Send("delete:", darwin.ID(0)) // what is selected
			if got := text.Send("string").GoString(); got != "" {
				t.Errorf("own item %v: Command-A did not select all: %q is left", own, got)
			}

			native.Send("orderOut:", darwin.ID(0))
			cw.win.Send("makeKeyAndOrderFront:", darwin.ID(0))
			pump(a, 300*time.Millisecond)
			n = int(cw.win.SendUint("windowNumber"))
			postKey(n, true, codeA, darwin.FlagCommand, "a")
			postKey(n, false, codeA, darwin.FlagCommand, "a")
			if e, ok := find[KeyEvent](pump(a, 200*time.Millisecond)); !ok || e.Key != KeyA {
				t.Errorf("own item %v: Command-A in the app's window: %+v, %v", own, e, ok)
			}
		})
	}
}
