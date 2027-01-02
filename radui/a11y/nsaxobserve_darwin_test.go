//go:build darwin

package a11y_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/window"
)

// axNote is one notification an axObserver got.
type axNote struct {
	name string
	elem darwin.ID // AXUIElementRef, retained
	info darwin.ID // user info dictionary, retained, or 0
}

// axObserver listens to this process's accessibility notifications with
// an AXObserver, as VoiceOver does. The notes arrive while the main
// thread polls.
type axObserver struct {
	app, obs darwin.ID
	cb       *ffi.Callback
	mu       sync.Mutex
	notes    []axNote
}

// observe starts an axObserver, or returns nil where the system does not let
// this process be an accessibility client. Main thread only.
func observe(t *testing.T, names ...string) *axObserver {
	o := &axObserver{}
	t.Helper()
	// On a CI runner the test binary may be a client: failing there keeps
	// this from passing without having looked.
	refused := t.Logf
	if os.Getenv("CI") != "" {
		refused = t.Errorf
	}
	cb, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		// (observer, element, notification, info, refcon): keep only,
		// the main thread waits for this.
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		n := axNote{name: darwin.ID(a.Ints[2]).GoString(), elem: darwin.ID(a.Ints[1]).Retain(), info: darwin.ID(a.Ints[3]).Retain()}
		o.mu.Lock()
		o.notes = append(o.notes, n)
		o.mu.Unlock()
	})
	if err != nil {
		t.Error(err)
		return nil
	}
	o.cb = cb
	pid := uintptr(os.Getpid())
	o.app = darwin.ID(ffi.Call(darwin.Func("AXUIElementCreateApplication"), pid))
	if e := int32(ffi.Call(darwin.Func("AXObserverCreateWithInfoCallback"), pid, cb.Addr(), uintptr(unsafe.Pointer(&o.obs)))); e != 0 {
		refused("no AXObserver: error %d", e)
		return nil
	}
	for _, n := range names {
		if e := int32(ffi.Call(darwin.Func("AXObserverAddNotification"), uintptr(o.obs), uintptr(o.app), uintptr(darwin.String(n)), 0)); e != 0 {
			refused("cannot listen for %s: error %d (allow the terminal under Privacy & Security > Accessibility)", n, e)
			return nil
		}
	}
	src := ffi.Call(darwin.Func("AXObserverGetRunLoopSource"), uintptr(o.obs))
	ffi.Call(darwin.Func("CFRunLoopAddSource"), ffi.Call(darwin.Func("CFRunLoopGetMain")), src, uintptr(darwin.Global("kCFRunLoopCommonModes")))
	return o
}

// take returns the notes since the last take, after polling for a while.
func (o *axObserver) take(app *window.App) []axNote {
	pump(app, 100*time.Millisecond)
	o.mu.Lock()
	defer o.mu.Unlock()
	n := o.notes
	o.notes = nil
	return n
}

func (o *axObserver) close() {
	src := ffi.Call(darwin.Func("AXObserverGetRunLoopSource"), uintptr(o.obs))
	ffi.Call(darwin.Func("CFRunLoopRemoveSource"), ffi.Call(darwin.Func("CFRunLoopGetMain")), src, uintptr(darwin.Global("kCFRunLoopCommonModes")))
	o.obs.Release()
	o.app.Release()
	// The callback's slot is not freed: a late call must find it.
}

// axAttr asks an AXUIElementRef for an attribute, or 0.
func axAttr(e darwin.ID, name string) darwin.ID {
	var v darwin.ID
	ffi.Call(darwin.Func("AXUIElementCopyAttributeValue"), uintptr(e), uintptr(darwin.String(name)), uintptr(unsafe.Pointer(&v)))
	return v.Send("autorelease")
}

// axNames is what the notes were about, as "notification role name".
func axNames(notes []axNote) []string {
	var out []string
	for _, n := range notes {
		s := n.name + " " + axAttr(n.elem, "AXRole").GoString()
		if d := axAttr(n.elem, "AXDescription"); d != 0 {
			s += " " + d.GoString()
		} else if v := axAttr(n.elem, "AXValue"); v.SendBool("isKindOfClass:", darwin.Class("NSString")) {
			s += " " + v.GoString()
		}
		out = append(out, s)
	}
	return out
}

// axDump is everything an AXUIElementRef answers for its attributes, and
// the names of its attributes with a parameter.
func axDump(e darwin.ID) string {
	var names, params darwin.ID
	ffi.Call(darwin.Func("AXUIElementCopyAttributeNames"), uintptr(e), uintptr(unsafe.Pointer(&names)))
	ffi.Call(darwin.Func("AXUIElementCopyParameterizedAttributeNames"), uintptr(e), uintptr(unsafe.Pointer(&params)))
	var b strings.Builder
	for i := range names.SendUint("count") {
		n := names.Send("objectAtIndex:", int(i)).GoString()
		b.WriteString(n + "=" + axAttr(e, n).Send("description").GoString() + "\n")
	}
	for i := range params.SendUint("count") {
		b.WriteString(params.Send("objectAtIndex:", int(i)).GoString() + "()\n")
	}
	names.Send("autorelease")
	params.Send("autorelease")
	return b.String()
}

// TestVoiceOverE2E checks what VoiceOver needs to speak the letter the
// caret moves to, an item of a list under the arrow keys and a dialog
// that opens (issue #110), by listening to the notifications and asking
// back as it does, and that no letter of a password gets out.
func TestVoiceOverE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		var reqs []a11y.Request
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			OnRequest: func(r a11y.Request) { reqs = append(reqs, r) },
			Native:    func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)

		const secret = "ζψξ" // letters no attribute's name has
		text := func(s string, a, b int) *a11y.Text { return &a11y.Text{Value: s, Caret: b, SelStart: a, SelEnd: b} }
		tree := func(name, pass *a11y.Text, focus uint64, dialog bool) *a11y.Tree {
			nodes := map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{2, 3, 4}},
				2: {ID: 2, Role: a11y.RoleTextField, Name: "Name", States: a11y.Focusable | a11y.Editable,
					Bounds: gfx.Rect{X: 10, Y: 10, W: 200, H: 24}, Text: name},
				3: {ID: 3, Role: a11y.RolePassword, Name: "Password", States: a11y.Focusable | a11y.Editable,
					Bounds: gfx.Rect{X: 10, Y: 40, W: 200, H: 24}, Text: pass},
				4: {ID: 4, Role: a11y.RoleList, Name: "Emoji", Children: []uint64{5, 6}, Bounds: gfx.Rect{X: 10, Y: 70, W: 200, H: 50}},
				5: {ID: 5, Role: a11y.RoleListItem, Name: "grinning face", Bounds: gfx.Rect{X: 10, Y: 70, W: 20, H: 20}},
				6: {ID: 6, Role: a11y.RoleListItem, Name: "winking face", Bounds: gfx.Rect{X: 30, Y: 70, W: 20, H: 20}},
			}
			if dialog {
				nodes[1].Children = append(nodes[1].Children, 7)
				nodes[7] = &a11y.Node{ID: 7, Role: a11y.RoleDialog, Name: "Delete note?", States: a11y.Modal, Children: []uint64{8, 9}, Bounds: gfx.Rect{W: 200, H: 100}}
				nodes[8] = &a11y.Node{ID: 8, Role: a11y.RoleLabel, Name: "This cannot be undone.", Bounds: gfx.Rect{W: 200, H: 20}}
				nodes[9] = &a11y.Node{ID: 9, Role: a11y.RoleButton, Name: "Cancel", States: a11y.Focusable, Bounds: gfx.Rect{W: 80, H: 20}}
			}
			return &a11y.Tree{Root: 1, Nodes: nodes, Focus: focus}
		}
		name := func(s string, a, b int) *a11y.Text {
			tx := text(s, a, b)
			ln := a11y.TextLine{End: len(s), Bounds: gfx.Rect{X: 12, Y: 14, W: float64(8 * len(s)), H: 16}}
			for i := range len(s) + 1 {
				ln.X = append(ln.X, 12+float64(8*i))
			}
			tx.Lines = []a11y.TextLine{ln}
			return tx
		}
		ad.Update(1, tree(name("ab", 2, 2), text("", 0, 0), 2, false))
		view := darwin.ID(w.Native())
		kids := view.Send("accessibilityChildren")
		field, pass, list := kids.Send("objectAtIndex:", 0), kids.Send("objectAtIndex:", 1), kids.Send("objectAtIndex:", 2)

		// The questions about the text, and what may be set.
		ad.Update(1, tree(name("a😀bc", 7, 7), text("", 0, 0), 2, false))
		str := func(loc, n uint64) string {
			return field.Send("accessibilityStringForRange:", darwin.Range{Loc: loc, Len: n}).GoString()
		}
		if a, b := str(1, 2), str(4, 1); a != "😀" || b != "c" {
			t.Errorf("strings for ranges %q %q, want the emoji and c", a, b)
		}
		if s := field.Send("accessibilityStringForRange:", darwin.Range{Loc: 4, Len: 9}); s != 0 {
			t.Errorf("a range past the end gave %q", s.GoString())
		}
		{
			tx := name("a😀bc", 7, 7)
			// The first letter stands for a picture.
			tx.Runs = []a11y.TextRun{{Start: 0, End: 1, Image: 10}, {Start: 5, End: 6, Attrs: a11y.TextBold | a11y.TextStrikethrough}}
			pictured := tree(tx, text("", 0, 0), 2, false)
			pictured.Nodes[2].Children = []uint64{10}
			pictured.Nodes[10] = &a11y.Node{ID: 10, Role: a11y.RoleImage, Name: "cat"}
			ad.Update(1, pictured)
			attrs := field.Send("accessibilityAttributedStringForRange:", darwin.Range{Loc: 0, Len: 5})
			has := func(at uint64, key string) bool {
				d := attrs.Send("attributesAtIndex:effectiveRange:", at, uintptr(0))
				return d.Send("objectForKey:", darwin.Global(key)) != 0
			}
			if key := "NSAccessibilityAttachmentTextAttribute"; !has(0, key) || has(1, key) {
				t.Errorf("%s: want it on the picture only", key)
			}
			for _, key := range []string{"NSAccessibilityFontTextAttribute", "NSAccessibilityStrikethroughTextAttribute"} {
				if !has(3, key) || has(4, key) {
					t.Errorf("%s: want it on the bold letter only", key)
				}
			}
		}
		cf := view.Send("window").SendRect("contentRectForFrameRect:", view.Send("window").SendRect("frame"))
		want := darwin.Rect{Origin: darwin.Point{X: cf.Origin.X + 60, Y: cf.Origin.Y + 200 - 30}, Size: darwin.Size{W: 8, H: 16}}
		if r := field.SendRect("accessibilityFrameForRange:", darwin.Range{Loc: 4, Len: 1}); r != want {
			t.Errorf("frame of the last letter %+v, want %+v", r, want)
		}
		allowed := func(e darwin.ID, sel string) bool {
			return e.SendBool("isAccessibilitySelectorAllowed:", darwin.Sel(sel))
		}
		if !allowed(field, "setAccessibilitySelectedTextRange:") || !allowed(field, "setAccessibilityValue:") {
			t.Error("the field's selection or text cannot be set: VoiceOver reads no letter")
		}
		if allowed(field, "setAccessibilityMaxValue:") {
			t.Error("everything about the field can be set")
		}
		if allowed(pass, "setAccessibilitySelectedTextRange:") || allowed(pass, "setAccessibilityValue:") {
			t.Error("the password field's text can be set")
		}
		field.Send("setAccessibilitySelectedTextRange:", darwin.Range{Loc: 1, Len: 2})
		field.Send("setAccessibilityValue:", darwin.String("new"))
		pump(app, 50*time.Millisecond)
		if !slices.Equal(reqs, []a11y.Request{
			{Window: 1, Node: 2, Kind: a11y.SetSelection, Start: 1, End: 5},
			{Window: 1, Node: 2, Kind: a11y.SetText, Str: "new"},
		}) {
			t.Errorf("requests %+v", reqs)
		}
		// A selection set right after a text is a range of that text.
		reqs = nil
		field.Send("setAccessibilityValue:", darwin.String("éa long one"))
		field.Send("setAccessibilitySelectedTextRange:", darwin.Range{Loc: 11, Len: 0})
		pump(app, 50*time.Millisecond)
		if len(reqs) != 2 || reqs[1] != (a11y.Request{Window: 1, Node: 2, Kind: a11y.SetSelection, Start: 12, End: 12}) {
			t.Errorf("text, then selection: %+v", reqs)
		}

		o := observe(t, "AXSelectedTextChanged", "AXValueChanged", "AXFocusedUIElementChanged", "AXSelectedChildrenChanged", "AXAnnouncementRequested")
		if o == nil {
			return
		}
		defer o.close()

		// VoiceOver moves the keyboard to another field (#244).
		var other darwin.ID
		all := axAttr(axAttr(axAttr(o.app, "AXFocusedUIElement"), "AXParent"), "AXChildren")
		for i := range all.SendUint("count") {
			if e := all.Send("objectAtIndex:", int(i)); axAttr(e, "AXDescription").GoString() == "Password" {
				other = e
			}
		}
		if other == 0 {
			t.Errorf("no password field among the %d elements beside the focused one", all.SendUint("count"))
		} else {
			reqs = nil
			var can uint8
			ffi.Call(darwin.Func("AXUIElementIsAttributeSettable"), uintptr(other), uintptr(darwin.String("AXFocused")), uintptr(unsafe.Pointer(&can)))
			e := int32(ffi.Call(darwin.Func("AXUIElementSetAttributeValue"), uintptr(other), uintptr(darwin.String("AXFocused")), uintptr(darwin.Global("kCFBooleanTrue"))))
			pump(app, 50*time.Millisecond)
			if can == 0 || e != 0 || !slices.Equal(reqs, []a11y.Request{{Window: 1, Node: 3, Kind: a11y.DoAction, Action: a11y.Focus}}) {
				t.Errorf("focus set by a client: settable %d, error %d, requests %+v; want one Focus of the password field", can, e, reqs)
			}
		}
		step := func(what string, tr *a11y.Tree, want ...string) []axNote {
			o.take(app)
			ad.Update(1, tr)
			notes := o.take(app)
			got := axNames(notes)
			if !slices.Equal(got, want) {
				t.Errorf("%s: notifications %q, want %q", what, got, want)
			}
			for _, n := range notes {
				if s := axDump(n.elem) + n.info.Send("description").GoString(); strings.ContainsAny(s, secret) {
					t.Errorf("%s: %s tells the password: %s", what, n.name, s)
				}
			}
			return notes
		}
		step("caret left", tree(name("a😀bc", 6, 6), text("", 0, 0), 2, false), "AXSelectedTextChanged AXTextField Name")
		step("typing", tree(name("a😀bdc", 7, 7), text("", 0, 0), 2, false),
			"AXSelectedTextChanged AXTextField Name", "AXValueChanged AXTextField Name")

		// The password, even if a tree carries it in the clear.
		step("to the password", tree(name("a", 1, 1), text(secret, 0, 0), 3, false),
			"AXSelectedTextChanged AXTextField Name", "AXValueChanged AXTextField Name", "AXFocusedUIElementChanged AXTextField Password")
		step("caret in the password", tree(name("a", 1, 1), text(secret, 2, 2), 3, false))
		step("typing a password", tree(name("a", 1, 1), text(secret+secret, 4, 8), 3, false))
		if s := pass.Send("accessibilityValue"); s != 0 {
			t.Errorf("password value %q", s.GoString())
		}
		client := axAttr(o.app, "AXFocusedUIElement")
		if d := axDump(client); strings.ContainsAny(d, secret) || strings.Contains(d, "AXStringForRange") || !strings.Contains(d, "AXSecureTextField") {
			t.Errorf("the password field answers:\n%s", d)
		}

		// A list says which item the arrow keys are on.
		step("into the list", tree(name("a", 1, 1), text(secret, 0, 0), 5, false),
			"AXFocusedUIElementChanged AXStaticText grinning face", "AXSelectedChildrenChanged AXList Emoji")
		step("next item", tree(name("a", 1, 1), text(secret, 0, 0), 6, false),
			"AXFocusedUIElementChanged AXStaticText winking face", "AXSelectedChildrenChanged AXList Emoji")
		picked := list.Send("accessibilitySelectedChildren")
		if n := picked.SendUint("count"); n != 1 || picked.Send("objectAtIndex:", 0).Send("accessibilityValue").GoString() != "winking face" {
			t.Errorf("the list has %d selected children, want the winking face", n)
		}

		// An item that goes away is let go of, though its list stays.
		gone := tree(name("a", 1, 1), text(secret, 0, 0), 2, false)
		gone.Nodes[4].Children = []uint64{5}
		delete(gone.Nodes, 6)
		ad.Update(1, gone)
		if n := list.Send("accessibilitySelectedChildren").SendUint("count"); n != 0 {
			t.Errorf("the list kept %d selected children that are gone", n)
		}
		o.take(app)

		// A dialog is announced once, some time after its button got the
		// focus, or VoiceOver would cut the announcement off.
		var notes []axNote
		ad.Update(1, tree(name("a", 1, 1), text(secret, 0, 0), 9, true))
		for end := time.Now().Add(20 * time.Second); len(notes) < 2 && time.Now().Before(end); {
			notes = append(notes, o.take(app)...)
		}
		if got := axNames(notes); !slices.Equal(got, []string{"AXFocusedUIElementChanged AXButton Cancel", "AXAnnouncementRequested AXApplication"}) {
			t.Errorf("dialog: notifications %q, want the focus and then an announcement", got)
		} else {
			said := notes[1].info.Send("objectForKey:", darwin.String("AXAnnouncementKey")).GoString()
			if !strings.HasPrefix(said, "Delete note? ") || !strings.HasSuffix(said, ". This cannot be undone.") {
				t.Errorf("announced %q", said)
			}
			t.Logf("announced %q", said)
		}
		step("dialog again", tree(name("a", 1, 1), text(secret, 0, 0), 9, true))
		if n := list.Send("accessibilitySelectedChildren").SendUint("count"); n != 0 {
			t.Errorf("the list kept %d selected children after the focus left", n)
		}
	})
}

// TestTerminalE2E checks that what the focused terminal prints is
// announced, once it has paused and before the terminal tells that its
// text and caret changed (radgo #544), and that a terminal that takes no
// selection says that it can have one, so that VoiceOver reads the letter
// at its cursor (radgo #545).
func TestTerminalE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		var reqs []a11y.Request
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			OnRequest: func(r a11y.Request) { reqs = append(reqs, r) },
			Native:    func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)

		var typed a11y.TypedKeys
		focus := uint64(2)
		show := func(s string, caret int) {
			ad.Update(1, &a11y.Tree{Root: 1, Focus: focus, Nodes: map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", States: a11y.Active, Children: []uint64{2, 3}},
				3: {ID: 3, Role: a11y.RoleButton, Name: "Close", States: a11y.Focusable},
				2: {ID: 2, Role: a11y.RoleTerminal, Name: "Terminal", States: a11y.Focusable | a11y.Focused | a11y.Editable | a11y.Multiline,
					Bounds: gfx.Rect{W: 300, H: 200}, Text: &a11y.Text{Value: s, Caret: caret, SelStart: caret, SelEnd: caret, Typed: typed},
					Refuses: a11y.KindsOf(a11y.SetText, a11y.InsertText, a11y.DeleteText, a11y.SetSelection)},
			}})
		}
		show("$ make", 6)
		term := darwin.ID(w.Native()).Send("accessibilityChildren").Send("objectAtIndex:", 0)
		allowed := func(sel string) bool { return term.SendBool("isAccessibilitySelectorAllowed:", darwin.Sel(sel)) }
		if !allowed("setAccessibilitySelectedTextRange:") || allowed("setAccessibilityValue:") {
			t.Error("want the terminal's selection settable and its text not")
		}
		term.Send("setAccessibilitySelectedTextRange:", darwin.Range{Loc: 1, Len: 2})
		pump(app, 50*time.Millisecond)
		if len(reqs) > 0 {
			t.Errorf("a selection that the terminal refuses came as %+v", reqs)
		}
		if r := term.SendUint("accessibilitySelectedTextRange"); r != 6 {
			t.Errorf("the caret went to %d", r)
		}

		o := observe(t, "AXSelectedTextChanged", "AXValueChanged", "AXAnnouncementRequested")
		if o == nil {
			return
		}
		defer o.close()
		names := func(d time.Duration) (out []string) {
			pump(app, d)
			for _, n := range o.take(app) {
				s := n.name
				if n.info != 0 && s == "AXAnnouncementRequested" {
					s += " " + n.info.Send("objectForKey:", darwin.String("AXAnnouncementKey")).GoString()
				}
				out = append(out, s)
			}
			return out
		}
		names(0)
		show("$ mak", 5) // the caret's row tells of itself at once
		if got, want := names(0), []string{"AXSelectedTextChanged", "AXValueChanged"}; !slices.Equal(got, want) {
			t.Errorf("erased a letter: %q, want %q", got, want)
		}
		const out = "$ mak\nbuild failed\n$ "
		show("$ mak\nbuild failed\n", 19)
		show(out, len(out))
		// Nothing else follows: VoiceOver would read the caret's row over
		// the announcement.
		if got, want := names(time.Second), []string{"AXAnnouncementRequested build failed\n$"}; !slices.Equal(got, want) {
			t.Errorf("output: %q, want %q", got, want)
		}
		// What Tab completed is told of first, so that VoiceOver knows what
		// is erased later, and the announcement cuts that off.
		typed.Tab()
		show(out+"Documents/", len(out)+10)
		if got, want := names(time.Second), []string{"AXSelectedTextChanged", "AXValueChanged", "AXAnnouncementRequested Documents/"}; !slices.Equal(got, want) {
			t.Errorf("completed: %q, want %q", got, want)
		}
		typed = a11y.TypedKeys{}
		show(out, len(out))
		names(0)
		show(out, len(out)-1)
		if got, want := names(0), []string{"AXSelectedTextChanged"}; !slices.Equal(got, want) {
			t.Errorf("the caret moved: %q, want %q", got, want)
		}
		// A shell that starts in a blank terminal is no user who edits.
		ad.Remove(1)
		show("", 0)
		names(0)
		show("%"+strings.Repeat(" ", 78), 79)
		show(" ", 1)
		show("", 0)
		show("~ % ", 4)
		if got, want := names(time.Second), []string{"AXAnnouncementRequested ~ %"}; !slices.Equal(got, want) {
			t.Errorf("a shell starts: %q, want %q", got, want)
		}
		show("~ % l", 5)
		if got, want := names(0), []string{"AXSelectedTextChanged", "AXValueChanged"}; !slices.Equal(got, want) {
			t.Errorf("typed at its prompt: %q, want %q", got, want)
		}

		// The focus comes to it from elsewhere: it shows the caret's row for
		// a while, and tells of no change then or later.
		const full = "$ seq 2\n1\n2\n$ "
		focus = 3
		show(full, len(full))
		names(0)
		focus = 2
		show(full, len(full))
		shown := func(what, text string, caret uint64) {
			t.Helper()
			all := darwin.Range{Len: uint64(len(text))}
			if got := term.Send("accessibilityValue").GoString(); got != text {
				t.Errorf("%s: the value is %q, want %q", what, got, text)
			}
			if got := term.Send("accessibilityStringForRange:", all).GoString(); got != text {
				t.Errorf("%s: the text is %q, want %q", what, got, text)
			}
			if got := term.SendUint("accessibilityNumberOfCharacters"); got != uint64(len(text)) {
				t.Errorf("%s: %d characters, want %d", what, got, len(text))
			}
			if got := term.SendUint("accessibilitySelectedTextRange"); got != caret {
				t.Errorf("%s: the caret is at %d, want %d", what, got, caret)
			}
		}
		term = darwin.ID(w.Native()).Send("accessibilityChildren").Send("objectAtIndex:", 0)
		shown("the focus came", "$ ", 2)
		show(full+"l", len(full)+1)
		shown("typed", "$ l", 3)
		if got, want := names(0), []string{"AXSelectedTextChanged", "AXValueChanged"}; !slices.Equal(got, want) {
			t.Errorf("typed: %q, want %q", got, want)
		}
		if got := names(2 * time.Second); len(got) > 0 {
			t.Errorf("after a while: %q", got)
		}
		shown("after a while", full+"l", uint64(len(full))+1)
		if darwin.Class("NSWorkspace").Send("sharedWorkspace").SendBool("isVoiceOverEnabled") {
			return // it asks at once
		}
		// Not asked for its text, it goes on showing the row.
		focus = 3
		show(full, len(full))
		focus = 2
		show(full, len(full))
		names(2 * time.Second)
		shown("asked late", "$ ", 2)
		names(2 * time.Second)
		shown("after that", full, uint64(len(full)))
	})
}

// TestDescriptionE2E changes the description of a focused row, as a setting's
// value changes, and of a focused field, as a palette's first match does: the
// row says it in its label and in the text in it, and each is told once.
func TestDescriptionE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		ad, err := a11y.Open(context.Background(), &a11y.Options{Native: func(uint32) uintptr { return w.Native() }})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		show := func(focus uint64, match, name, value string) {
			t := &a11y.Tree{Root: 1, Focus: focus, Nodes: map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", States: a11y.Active, Children: []uint64{2, 3}},
				2: {ID: 2, Role: a11y.RoleTextField, Name: "Search", Description: match, States: a11y.Focusable | a11y.Editable,
					Bounds: gfx.Rect{W: 200, H: 20}, Text: &a11y.Text{}},
				3: {ID: 3, Role: a11y.RoleList, Name: "Settings", Bounds: gfx.Rect{Y: 20, W: 200, H: 20}, Children: []uint64{4}},
				4: {ID: 4, Role: a11y.RoleListItem, Name: name, Description: value, Pos: 1, SetSize: 1, States: a11y.Focusable,
					Bounds: gfx.Rect{Y: 20, W: 200, H: 20}},
			}}
			t.Nodes[focus].States |= a11y.Focused
			ad.Update(1, t)
		}
		show(4, "", "Size", "11")
		o := observe(t, "AXTitleChanged", "AXAnnouncementRequested")
		if o == nil {
			return
		}
		defer o.close()
		told := func() (out []string) {
			pump(app, 600*time.Millisecond) // a field's waits for a pause
			for _, n := range o.take(app) {
				s := n.name
				if n.info != 0 && s == "AXAnnouncementRequested" {
					s += " " + n.info.Send("objectForKey:", darwin.String("AXAnnouncementKey")).GoString()
				}
				out = append(out, s)
			}
			return out
		}
		first := func(e darwin.ID, name string) darwin.ID {
			if a := axAttr(e, name); a.SendUint("count") > 0 {
				return a.Send("objectAtIndex:", 0)
			}
			return 0
		}
		row := func(want string) {
			t.Helper()
			list := axAttr(first(o.app, "AXWindows"), "AXChildren").Send("objectAtIndex:", 1)
			r := first(list, "AXRows")
			text := first(first(r, "AXChildren"), "AXChildren")
			if l, v, h := axAttr(r, "AXDescription").GoString(), axAttr(text, "AXValue").GoString(), axAttr(r, "AXHelp").GoString(); l != want || v != want || h != "" {
				t.Errorf("the row is %q with the text %q and the help %q, want %q in both and no help", l, v, h, want)
			}
		}
		told()
		row("Size, 11")
		for _, c := range []struct {
			what               string
			focus              uint64
			match, name, value string
			want               []string
		}{
			{"value", 4, "", "Size", "11.5", []string{"AXAnnouncementRequested 11.5"}},
			{"nothing", 4, "", "Size", "11.5", nil},
			{"another row in its place", 4, "", "Family", "Go Mono", []string{"AXTitleChanged"}},
			{"to the field", 2, "", "Family", "Go Mono", nil},
			{"value without the focus", 2, "", "Family", "Hack", nil},
			{"match", 2, "New Tab", "Family", "Hack", []string{"AXAnnouncementRequested New Tab"}},
		} {
			show(c.focus, c.match, c.name, c.value)
			if got := told(); !slices.Equal(got, c.want) {
				t.Errorf("%s: %q, want %q", c.what, got, c.want)
			}
			row(c.name + ", " + c.value)
		}
		ad.Remove(1)
	})
}
