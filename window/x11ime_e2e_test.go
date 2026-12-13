//go:build linux

package window

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/internal/ibus"
	"git.radon.win/radon/radui-go/internal/ibus/ibustest"
	"git.radon.win/radon/radui-go/internal/x11"
)

// TestX11IMEE2E drives the X11 input method glue against the fake IBus
// daemon on a private dbus-daemon, with keys typed through XTEST (#47,
// docs/x11/IME_DESIGN.md section 8). Run with
//
//	Xvfb :99 -noreset & RADUI_E2E=1 DISPLAY=:99 go test -run X11IME ./window
//
// The fake is reached through IBUS_ADDRESS; StartBus makes that bus the
// session bus too, so the client takes Fcitx5's form (sender checked,
// NameOwnerChanged watched).
func TestX11IMEE2E(t *testing.T) {
	t.Run("compose", x11IMECompose)
	t.Run("password", x11IMEPassword)
	t.Run("stale", x11IMEStale)
	t.Run("timeout", x11IMETimeout)
	t.Run("daemon-dies", x11IMEDaemonDies)
	t.Run("focus-loss", x11IMEFocusLoss)
	t.Run("unfocused", x11IMEUnfocused)
	t.Run("popup", x11IMEPopup)
	t.Run("empty-preedit", x11IMEEmptyPreedit)
	t.Run("forward-shifted", x11IMEForwardShifted)
}

// imeRig is a focused window with the fake daemon's address set, before
// any EnableTextInput.
type imeRig struct {
	t    *testing.T
	a    *App
	w    *Window
	xb   *x11Backend
	ctl  *x11.Conn
	d    *ibustest.Daemon
	poll func(time.Duration) []Event
	evs  []Event
}

func newIMERig(t *testing.T) *imeRig {
	t.Helper()
	needX11E2E(t)
	addr := ibustest.StartBus(t)
	d, err := ibustest.New(addr, ibustest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	t.Setenv("IBUS_ADDRESS", addr)
	t.Setenv("RADUI_X11_NOIME", "")
	a, w, ctl, poll := x11E2EWindow(t)
	r := &imeRig{t: t, a: a, w: w, xb: a.be.(*x11Backend), ctl: ctl, d: d, poll: poll}
	ctl.SetInputFocus(uint32(w.Native()))
	ctl.Sync()
	r.until("focus", func(e Event) bool { f, ok := e.(FocusEvent); return ok && f.Focused })
	r.evs = nil
	return r
}

// until polls until ok accepts an event, keeping all events in r.evs.
func (r *imeRig) until(what string, ok func(Event) bool) Event {
	r.t.Helper()
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		for e := range r.a.PollTimeout(10 * time.Millisecond) {
			r.evs = append(r.evs, e)
			if ok(e) {
				return e
			}
		}
	}
	r.t.Fatalf("no %s; events: %s", what, fmtEvents(r.evs))
	return nil
}

// seen is until for an event that may already be in r.evs.
func (r *imeRig) seen(what string, ok func(Event) bool) Event {
	r.t.Helper()
	for _, e := range r.evs {
		if ok(e) {
			return e
		}
	}
	return r.until(what, ok)
}

// settle polls for d, keeping the events in r.evs.
func (r *imeRig) settle(d time.Duration) { r.evs = append(r.evs, r.poll(d)...) }

func fmtEvents(evs []Event) string {
	s := ""
	for _, e := range evs {
		s += fmt.Sprintf("\n\t%T%+v", e, e)
	}
	return s
}

// tap presses and releases the key whose first keysym is sym.
func (r *imeRig) tap(sym uint32) {
	r.t.Helper()
	kc := x11FindKey(r.xb, sym)
	if kc == 0 {
		r.t.Fatalf("no keycode for keysym %#x", sym)
	}
	r.ctl.FakeInput(x11.EvKeyPress, kc, 0, 0)
	r.ctl.FakeInput(x11.EvKeyRelease, kc, 0, 0)
	r.ctl.Sync()
}

// calls returns the members the fake got on input contexts, with their
// arguments, from index from on.
func (r *imeRig) calls(from int) []string {
	var out []string
	for i, c := range r.d.Calls() {
		if i >= from {
			out = append(out, fmt.Sprint(c.Member, c.Args))
		}
	}
	return out
}

// tapIME taps a key that goes to the fake and waits until the fake got
// its release too.
func (r *imeRig) tapIME(sym uint32) {
	r.t.Helper()
	n := len(r.d.Calls())
	r.tap(sym)
	r.waitCall(n, fmt.Sprint("ProcessKeyEvent", []any{sym, uint32(x11FindKey(r.xb, sym)) - 8, uint32(ibus.ReleaseMask)}))
}

func hasKey(cs []string) bool {
	return slices.ContainsFunc(cs, func(c string) bool { return strings.HasPrefix(c, "ProcessKeyEvent") })
}

// waitCall waits until the fake got a call that starts with want, after
// index from, and returns the number of calls then.
func (r *imeRig) waitCall(from int, want string) int {
	r.t.Helper()
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		cs := r.calls(0)
		for _, c := range cs[min(from, len(cs)):] {
			if len(c) >= len(want) && c[:len(want)] == want {
				return len(cs)
			}
		}
		r.settle(10 * time.Millisecond)
	}
	r.t.Fatalf("the fake never got %s; calls: %q", want, r.calls(from))
	return 0
}

// enable turns text input on with a plain field and waits until the
// fake has the focus and the caret.
func (r *imeRig) enable(spec TextInputSpec) {
	r.t.Helper()
	n := len(r.d.Calls())
	r.w.EnableTextInput(spec)
	r.waitCall(n, "FocusIn")
}

func imeEvents(evs []Event) []IMEEvent {
	var out []IMEEvent
	for _, e := range evs {
		if ie, ok := e.(IMEEvent); ok {
			out = append(out, ie)
		}
	}
	return out
}

func textEvents(evs []Event) []string {
	var out []string
	for _, e := range evs {
		if te, ok := e.(TextEvent); ok {
			out = append(out, te.Text)
		}
	}
	return out
}

// onPress sets the fake's answer to key presses by keysym; releases and
// other keys are not handled.
func (r *imeRig) onPress(f map[uint32]func(ctx *ibustest.Context) bool) {
	r.d.OnKey(func(ctx *ibustest.Context, keyval, _, state uint32) bool {
		if state&ibus.ReleaseMask != 0 {
			return false
		}
		if h := f[keyval]; h != nil {
			return h(ctx)
		}
		return false
	})
}

// composing is the fake engine of most cases: n starts "かな" with the
// cursor after it, k commits "仮名" and ends the composition, b sends a
// made-up BackSpace with keycode 0 and no release.
func composing(r *imeRig) {
	r.onPress(map[uint32]func(*ibustest.Context) bool{
		'n': func(ctx *ibustest.Context) bool { ctx.Preedit("かな", 2, true); return true },
		'k': func(ctx *ibustest.Context) bool {
			ctx.Commit("仮名")
			ctx.Preedit("", 0, false)
			return true
		},
		'b': func(ctx *ibustest.Context) bool { ctx.Forward(0xff08, 0, 0); return true },
	})
}

func isPreedit(want string) func(Event) bool {
	return func(e Event) bool { ie, ok := e.(IMEEvent); return ok && ie.Preedit == want }
}

func x11IMECompose(t *testing.T) {
	r := newIMERig(t)
	composing(r)
	spec := TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16}
	r.enable(spec)
	// The window is at 100,100 on the root (x11E2EWindow).
	r.waitCall(0, "SetCursorLocation[110 120 1 16]")
	if cs := r.calls(0); len(cs) < 3 || cs[0] != "CreateInputContext[radui]" || cs[1] != "SetCapabilities[9]" {
		t.Fatalf("calls %q", cs)
	}

	r.tap('n')
	ie := r.until("preedit", isPreedit("かな")).(IMEEvent)
	if ie.CursorBegin != 6 || ie.CursorEnd != 6 || ie.Commit != "" {
		t.Fatalf("preedit event %+v", ie)
	}
	r.tap('k')
	ie = r.until("commit", func(e Event) bool { ie, ok := e.(IMEEvent); return ok && ie.Commit != "" }).(IMEEvent)
	if ie.Commit != "仮名" || ie.Preedit != "" {
		t.Fatalf("commit event %+v", ie)
	}
	// A key the engine does not take goes the local way.
	r.tap('x')
	r.until("text x", func(e Event) bool { te, ok := e.(TextEvent); return ok && te.Text == "x" })
	r.settle(100 * time.Millisecond)
	if ies := imeEvents(r.evs); len(ies) != 2 {
		t.Fatalf("%d IMEEvents, want 2: %s", len(ies), fmtEvents(r.evs))
	}
	for _, e := range r.evs {
		if k, ok := e.(KeyEvent); ok && (k.Key == KeyN || k.Key == KeyK) {
			t.Fatalf("a key the input method took was reported: %+v", k)
		}
	}
	if got := textEvents(r.evs); !slices.Equal(got, []string{"x"}) {
		t.Fatalf("text events %q, want [x]", got)
	}

	// A forwarded BackSpace with keycode 0 and no release.
	r.evs = nil
	r.tap('b')
	k := r.until("forwarded BackSpace", func(e Event) bool { k, ok := e.(KeyEvent); return ok && k.Key == KeyBackspace }).(KeyEvent)
	if !k.Pressed || k.Code != 0 {
		t.Fatalf("forwarded key %+v", k)
	}
	r.settle(100 * time.Millisecond)
	for _, e := range r.evs {
		if k, ok := e.(KeyEvent); ok && (k.Key == KeyB || !k.Pressed) {
			t.Fatalf("unexpected key event %+v", k)
		}
	}

	// The window moves: the caret is sent again (design note N2).
	n := len(r.d.Calls())
	r.ctl.ConfigureWindow(uint32(r.w.Native()), x11.Values{{Bit: x11.ConfigX, Val: 200}, {Bit: x11.ConfigY, Val: 150}})
	r.ctl.Sync()
	r.waitCall(n, "SetCursorLocation[210 170 1 16]")
	// At scale 2 the caret is in device pixels.
	r.ctl.ChangeProperty(r.ctl.Screen().Root, x11.AtomResourceManager, x11.AtomString, 8, []byte("Xft.dpi:\t192\n"))
	r.ctl.Sync()
	t.Cleanup(func() { r.ctl.DeleteProperty(r.ctl.Screen().Root, x11.AtomResourceManager); r.ctl.Sync() })
	r.until("scale 2", func(e Event) bool { s, ok := e.(ScaleEvent); return ok && s.Scale == 2 })
	n = len(r.d.Calls())
	r.w.EnableTextInput(spec)
	r.waitCall(n, "SetCursorLocation[220 190 2 32]")
	// The same spec again sends nothing.
	n = len(r.d.Calls())
	r.w.EnableTextInput(spec)
	r.settle(100 * time.Millisecond)
	if cs := r.calls(n); len(cs) != 0 {
		t.Fatalf("calls for an unchanged spec: %q", cs)
	}
}

// x11IMEPassword: a password field keeps the input method out (design
// note section 6), and so does no field at all.
func x11IMEPassword(t *testing.T) {
	r := newIMERig(t)
	composing(r)
	r.enable(TextInputSpec{CaretH: 16})
	r.tapIME('n')
	r.seen("preedit", isPreedit("かな"))
	n := len(r.d.Calls())
	r.w.EnableTextInput(TextInputSpec{CaretH: 16, Password: true})
	// The composition carried in is dropped, as on macOS.
	r.until("empty IMEEvent", func(e Event) bool { ie, ok := e.(IMEEvent); return ok && ie.Preedit == "" && ie.Commit == "" })
	r.waitCall(n, "FocusOut")
	if cs := r.calls(n); !slices.Equal(cs, []string{"Reset[]", "FocusOut[]"}) {
		t.Fatalf("calls for a password field %q, want Reset, FocusOut", cs)
	}
	r.evs = nil
	for _, sym := range []uint32{'a', 'n', 'k'} {
		r.tap(sym)
	}
	r.until("text k", func(e Event) bool { te, ok := e.(TextEvent); return ok && te.Text == "k" })
	if got := textEvents(r.evs); !slices.Equal(got, []string{"a", "n", "k"}) {
		t.Fatalf("text in the password field %q, want a n k", got)
	}
	// No field: shortcuts and keys never reach the fake.
	r.w.DisableTextInput()
	r.tap('a')
	r.until("text a", func(e Event) bool { te, ok := e.(TextEvent); return ok && te.Text == "a" })
	r.settle(100 * time.Millisecond)
	if cs := r.calls(n); hasKey(cs) {
		t.Fatalf("a key reached the fake: %q", cs)
	}
	if ies := imeEvents(r.evs); len(ies) != 0 {
		t.Fatalf("IMEEvents with no field: %+v", ies)
	}
	// Keys that wait behind a key the daemon is still thinking about
	// when the field becomes a password field are never sent (design
	// note 5.4 and section 6): the daemon would take the focus back.
	release := make(chan struct{})
	r.onPress(map[uint32]func(*ibustest.Context) bool{
		'n': func(*ibustest.Context) bool { <-release; return false },
	})
	r.enable(TextInputSpec{CaretH: 16})
	n = len(r.d.Calls())
	r.evs = nil
	r.tap('n')
	r.tap('a')
	r.waitCall(n, "ProcessKeyEvent")
	r.settle(100 * time.Millisecond) // a is read and queued
	if q := len(r.xb.ime.queue); q == 0 {
		t.Fatal("no key waiting behind n")
	}
	r.w.EnableTextInput(TextInputSpec{CaretH: 16, Password: true})
	close(release)
	r.until("text a", func(e Event) bool { te, ok := e.(TextEvent); return ok && te.Text == "a" })
	if got := textEvents(r.evs); !slices.Equal(got, []string{"n", "a"}) {
		t.Fatalf("text %q, want n a", got)
	}
	r.settle(100 * time.Millisecond)
	for _, c := range r.calls(n) {
		if strings.HasPrefix(c, "ProcessKeyEvent") && !strings.HasPrefix(c, "ProcessKeyEvent[110 ") {
			t.Fatalf("a key queued before the password field was sent: %q", r.calls(n))
		}
	}

	// Rollover typing (#47 comment 6544 B1): Tab down, p down, Tab up,
	// p up, and the app answers the Tab with a password field. p must
	// not reach the daemon, whether the engine would take it or not,
	// and it is typed into the password field.
	r.rollover(false)
	r.rollover(true)
}

// rollover types Tab and p rolled over (Tab down, p down, Tab up, p up)
// into an enabled field; the app enables a password field when it sees
// the Tab press. With takeP the engine would compose p.
func (r *imeRig) rollover(takeP bool) {
	t := r.t
	t.Helper()
	r.onPress(map[uint32]func(*ibustest.Context) bool{
		'p': func(ctx *ibustest.Context) bool {
			if !takeP {
				return false
			}
			ctx.Preedit("ぷ", 1, true)
			return true
		},
	})
	r.enable(TextInputSpec{CaretH: 16})
	r.settle(50 * time.Millisecond)
	n := len(r.d.Calls())
	r.evs = nil
	tab, p := x11FindKey(r.xb, 0xff09), x11FindKey(r.xb, 'p')
	if tab == 0 || p == 0 {
		t.Fatal("no keycode for Tab or p")
	}
	r.ctl.FakeInput(x11.EvKeyPress, tab, 0, 0)
	r.ctl.FakeInput(x11.EvKeyPress, p, 0, 0)
	r.ctl.FakeInput(x11.EvKeyRelease, tab, 0, 0)
	r.ctl.FakeInput(x11.EvKeyRelease, p, 0, 0)
	r.ctl.Sync()
	r.until("text p", func(e Event) bool {
		if k, ok := e.(KeyEvent); ok && k.Key == KeyTab && k.Pressed {
			r.w.EnableTextInput(TextInputSpec{CaretH: 16, Password: true})
		}
		te, ok := e.(TextEvent)
		return ok && te.Text == "p"
	})
	r.settle(100 * time.Millisecond)
	for _, c := range r.calls(n) {
		if strings.HasPrefix(c, "ProcessKeyEvent[112 ") {
			t.Fatalf("takeP %v: a password key reached the daemon: %q", takeP, r.calls(n))
		}
	}
	if got := textEvents(r.evs); !slices.Equal(got, []string{"p"}) {
		t.Fatalf("takeP %v: text %q, want p", takeP, got)
	}
	if ies := imeEvents(r.evs); len(ies) != 0 {
		t.Fatalf("takeP %v: IMEEvents %+v", takeP, ies)
	}
}

// x11IMEStale is the stale signal rule (design note 5.6): an engine in
// commit mode commits its composition on Reset and FocusOut, and the
// field (widget.Root) commits what it shows too. A Tab to the next field
// is a disable and an enable at once; the text must be committed once,
// by the field, so the daemon's commit is dropped.
func x11IMEStale(t *testing.T) {
	r := newIMERig(t)
	composing(r)
	composed := false
	r.d.OnCall(func(ctx *ibustest.Context, member string) {
		if (member == "Reset" || member == "FocusOut") && composed {
			composed = false
			ctx.Commit("かな")
		}
	})
	r.enable(TextInputSpec{CaretH: 16})
	r.tapIME('n')
	r.seen("preedit", isPreedit("かな"))
	composed = true
	n := len(r.d.Calls())
	r.w.DisableTextInput()
	r.w.EnableTextInput(TextInputSpec{CaretX: 50, CaretH: 16})
	r.waitCall(n, "FocusIn")
	r.settle(200 * time.Millisecond)
	for _, ie := range imeEvents(r.evs) {
		if ie.Commit != "" {
			t.Fatalf("the daemon's commit on FocusOut reached the app: %+v", ie)
		}
	}
	if cs := r.calls(n); len(cs) < 3 || !slices.Equal(cs[:3], []string{"Reset[]", "FocusOut[]", "FocusIn[]"}) {
		t.Fatalf("calls %q", cs)
	}
	// The next field composes normally.
	r.tap('n')
	r.until("preedit in the next field", isPreedit("かな"))
}

// x11IMETimeout: a daemon that does not answer a key in time loses the
// connection, and that key and the keys behind it take the local path,
// in order. A later EnableTextInput connects again.
func x11IMETimeout(t *testing.T) {
	old, oldRetry := x11IMEKeyTimeout, x11IMERetry
	x11IMEKeyTimeout, x11IMERetry = 200*time.Millisecond, 0
	t.Cleanup(func() { x11IMEKeyTimeout, x11IMERetry = old, oldRetry })
	r := newIMERig(t)
	release := make(chan struct{})
	r.onPress(map[uint32]func(*ibustest.Context) bool{
		'q': func(ctx *ibustest.Context) bool {
			<-release
			ctx.Commit("late")
			return true
		},
	})
	r.enable(TextInputSpec{CaretH: 16})
	start := time.Now()
	r.tap('q')
	r.tap('w')
	r.until("text w", func(e Event) bool { te, ok := e.(TextEvent); return ok && te.Text == "w" })
	if el := time.Since(start); el < 150*time.Millisecond {
		t.Errorf("local path after %v, before the timeout", el)
	}
	if got := textEvents(r.evs); !slices.Equal(got, []string{"q", "w"}) {
		t.Fatalf("text %q, want q w", got)
	}
	close(release)
	r.settle(200 * time.Millisecond)
	if ies := imeEvents(r.evs); len(ies) != 0 {
		t.Fatalf("IMEEvents after the timeout: %+v", ies)
	}
	if r.xb.ime.conn != nil {
		t.Fatal("connection still up after the timeout")
	}
	r.enable(TextInputSpec{CaretX: 1, CaretH: 16})
	if got := len(r.d.Contexts()); got != 2 {
		t.Fatalf("%d input contexts, want 2 after the reconnect", got)
	}
}

// x11IMEDaemonDies: the daemon leaves the bus with a composition shown.
// The field's preedit is cleared (#47 comment 6532 S6) and keys go the
// local way.
func x11IMEDaemonDies(t *testing.T) {
	r := newIMERig(t)
	composing(r)
	r.enable(TextInputSpec{CaretH: 16})
	r.tap('n')
	r.until("preedit", isPreedit("かな"))
	r.evs = nil
	r.d.Close()
	ie := r.until("cleared preedit", func(e Event) bool { _, ok := e.(IMEEvent); return ok }).(IMEEvent)
	if ie.Preedit != "" || ie.Commit != "" {
		t.Fatalf("event at the daemon's end %+v", ie)
	}
	r.tap('z')
	r.until("text z", func(e Event) bool { te, ok := e.(TextEvent); return ok && te.Text == "z" })
}

// focusOther moves the X focus to the root window and waits for the
// window's FocusEvent.
func (r *imeRig) focusOther() {
	r.t.Helper()
	r.ctl.SetInputFocus(r.ctl.Screen().Root)
	r.ctl.Sync()
	r.until("focus out", func(e Event) bool { f, ok := e.(FocusEvent); return ok && !f.Focused })
}

func (r *imeRig) focusBack() {
	r.t.Helper()
	r.ctl.SetInputFocus(uint32(r.w.Native()))
	r.ctl.Sync()
	r.until("focus in", func(e Event) bool { f, ok := e.(FocusEvent); return ok && f.Focused })
}

// x11IMEFocusLoss: a composition shown when the window loses the X focus
// is committed into the field before the FocusEvent, as GTK does with
// IBus (#47 comment 6544 S1, lead decision), and the daemon's own commit
// at FocusOut is dropped. A key that was out is forgotten at once (N2).
func x11IMEFocusLoss(t *testing.T) {
	r := newIMERig(t)
	composing(r)
	composed := false
	r.d.OnCall(func(ctx *ibustest.Context, member string) {
		if member == "FocusOut" && composed {
			composed = false
			ctx.Commit("かな")
		}
	})
	r.enable(TextInputSpec{CaretH: 16})
	r.tapIME('n')
	r.seen("preedit", isPreedit("かな"))
	composed = true
	// A key the daemon is slow to answer is out when the focus goes.
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	r.onPress(map[uint32]func(*ibustest.Context) bool{
		'q': func(*ibustest.Context) bool { <-release; return false },
		'n': func(ctx *ibustest.Context) bool { ctx.Preedit("かな", 2, true); return true },
	})
	n := len(r.d.Calls())
	r.tap('q')
	r.waitCall(n, "ProcessKeyEvent[113 ")
	r.evs = nil
	r.focusOther()
	if r.xb.ime.key != nil {
		t.Error("the key that was out is still waited for after the focus left")
	}
	var order []string
	for _, e := range r.evs {
		switch e := e.(type) {
		case IMEEvent:
			order = append(order, fmt.Sprintf("ime %q %q %d", e.Commit, e.Preedit, e.CursorBegin))
		case FocusEvent:
			order = append(order, fmt.Sprint("focus ", e.Focused))
		}
	}
	if want := []string{`ime "かな" "" -1`, "focus false"}; !slices.Equal(order, want) {
		t.Fatalf("events at focus loss %q, want %q", order, want)
	}
	close(release)
	r.settle(200 * time.Millisecond)
	if ies := imeEvents(r.evs); len(ies) != 1 {
		t.Fatalf("the daemon's commit at FocusOut reached the app: %s", fmtEvents(r.evs))
	}
	if got := textEvents(r.evs); len(got) != 0 {
		t.Fatalf("the key that was out was typed: %q", got)
	}
	// Back in the window, the next composition starts afresh.
	n = len(r.d.Calls())
	r.focusBack()
	r.waitCall(n, "FocusIn")
	r.evs = nil
	r.tap('n')
	r.until("preedit after the focus came back", isPreedit("かな"))
}

// x11IMEUnfocused: EnableTextInput on a window without the keyboard
// focus sends nothing to the daemon; the context follows when the window
// gets the focus (#47 comment 6544 S2).
func x11IMEUnfocused(t *testing.T) {
	r := newIMERig(t)
	r.enable(TextInputSpec{CaretH: 16})
	r.focusOther()
	r.settle(50 * time.Millisecond)
	n := len(r.d.Calls())
	r.w.EnableTextInput(TextInputSpec{CaretX: 40, CaretH: 16})
	r.settle(100 * time.Millisecond)
	if cs := r.calls(n); len(cs) != 0 {
		t.Fatalf("calls for a window without the focus: %q", cs)
	}
	r.focusBack()
	r.waitCall(n, "FocusIn")
	r.waitCall(n, "SetCursorLocation[140 100 1 16]")
}

// x11IMEPopup: a text field in a popup gets the input method, with the
// keys that come to its top-level (#47 comment 6544 S3), for a plain
// popup and for a grabbing one.
func x11IMEPopup(t *testing.T) {
	r := newIMERig(t)
	composing(r)
	for _, grab := range []bool{false, true} {
		if grab {
			// A grab needs a recent press.
			r.ctl.FakeInput(x11.EvMotionNotify, 0, 150, 150)
			r.ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
			r.ctl.Sync()
			r.settle(50 * time.Millisecond)
		}
		p, err := r.w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20}, Width: 100, Height: 80, Grab: grab})
		if err != nil {
			t.Fatal(err)
		}
		if grab {
			r.ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
			r.ctl.Sync()
			if !r.xb.kbGrab {
				t.Fatal("no keyboard grab")
			}
		}
		r.settle(50 * time.Millisecond)
		n := len(r.d.Calls())
		p.EnableTextInput(TextInputSpec{CaretX: 5, CaretH: 16})
		r.waitCall(n, "FocusIn")
		r.evs = nil
		r.tap('n')
		ie := r.until("preedit in the popup", isPreedit("かな")).(IMEEvent)
		if ie.Window != p {
			t.Fatalf("grab %v: preedit for %v, want the popup", grab, ie.Window)
		}
		r.tap('k')
		ie = r.until("commit in the popup", func(e Event) bool { ie, ok := e.(IMEEvent); return ok && ie.Commit != "" }).(IMEEvent)
		if ie.Window != p || ie.Commit != "仮名" {
			t.Fatalf("grab %v: commit %+v", grab, ie)
		}
		if got := textEvents(r.evs); len(got) != 0 {
			t.Fatalf("grab %v: keys typed locally: %q", grab, got)
		}
		n = len(r.d.Calls())
		p.Close()
		r.waitCall(n, "FocusOut")
		r.settle(50 * time.Millisecond)
	}
}

// x11IMEEmptyPreedit: daemons send an empty, hidden preedit at focus in;
// it changes nothing and pushes no IMEEvent (#47 comment 6544 N1).
func x11IMEEmptyPreedit(t *testing.T) {
	r := newIMERig(t)
	r.d.OnCall(func(ctx *ibustest.Context, member string) {
		if member == "FocusIn" {
			ctx.Preedit("", 0, false)
		}
	})
	r.enable(TextInputSpec{CaretH: 16})
	r.settle(200 * time.Millisecond)
	if ies := imeEvents(r.evs); len(ies) != 0 {
		t.Fatalf("IMEEvents for an empty preedit: %+v", ies)
	}
}

// x11IMEForwardShifted: a key the engine forwards with Shift takes Key
// from the unshifted keysym, as typed keys do (#47 comment 6544 N5).
func x11IMEForwardShifted(t *testing.T) {
	r := newIMERig(t)
	one, a := x11FindKey(r.xb, '1'), x11FindKey(r.xb, 'a')
	r.onPress(map[uint32]func(*ibustest.Context) bool{
		'm': func(ctx *ibustest.Context) bool { ctx.Forward('!', uint32(one)-8, 1); return true },
		'j': func(ctx *ibustest.Context) bool { ctx.Forward('A', uint32(a)-8, 1); return true },
	})
	r.enable(TextInputSpec{CaretH: 16})
	r.tap('m')
	r.tap('j')
	r.until("text A", func(e Event) bool { te, ok := e.(TextEvent); return ok && te.Text == "A" })
	var keys []Key
	for _, e := range r.evs {
		if k, ok := e.(KeyEvent); ok && k.Pressed {
			keys = append(keys, k.Key)
		}
	}
	if !slices.Equal(keys, []Key{Key1, KeyA}) {
		t.Fatalf("forwarded keys %v, want [Key1 KeyA]", keys)
	}
	if got := textEvents(r.evs); !slices.Equal(got, []string{"!", "A"}) {
		t.Fatalf("text %q, want ! A", got)
	}
}
