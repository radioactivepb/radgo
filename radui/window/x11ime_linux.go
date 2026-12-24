//go:build linux

package window

import (
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radui/internal/ibus"
	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// Input methods on X11 (issue #47, docs/x11/IME_DESIGN.md section 5):
// the IBus protocol over D-Bus through internal/ibus, which also reaches
// Fcitx5's IBus frontend. With no daemon, or RADUI_X11_NOIME set, keys
// take the core keymap and Compose path as before.
//
// Everything here runs on the app's goroutine. The client's goroutines
// reach it only through Conn.Wake; wait then calls imePump, which takes
// the client's events in the order the daemon sent them.

// x11IMEKeyTimeout bounds the daemon's answer to any call, keys
// included: past it the client closes the connection, and the key and
// those queued behind it take the local path. 500 ms until check 101's
// timings from real engines settle it (#47 comment 6532 S6). Tests
// lower it.
var x11IMEKeyTimeout = ibus.DefaultCallTimeout

// x11IMERetry is the shortest time between two connection attempts.
var x11IMERetry = 5 * time.Second

// x11IME is what the glue needs of an input method connection;
// *ibus.Client is the one implementation. Its calls never block, and
// their answers and the daemon's signals come back as Events.
type x11IME interface {
	ProcessKey(keyval, keycode, state uint32) (ibus.Token, error)
	FocusIn() (ibus.Token, error)
	FocusOut() (ibus.Token, error)
	Reset() (ibus.Token, error)
	SetCursorLocation(x, y, w, h int32) (ibus.Token, error)
	Events(dst []ibus.Event) []ibus.Event
	Close() error
}

// x11IMEKey is a key event offered to the daemon or waiting to be.
type x11IMEKey struct {
	ww              *x11Window
	kc              uint8
	state           uint16
	pressed, repeat bool
	// after is App.pushed when the key was held: the events the app
	// must have handled before the key is offered.
	after uint64
}

// x11IMEStarting is one connection attempt, shared with the goroutine
// that makes it.
type x11IMEStarting struct {
	mu     sync.Mutex
	done   bool
	conn   x11IME
	closed bool // the backend closed first: the goroutine closes conn
}

type x11IMEState struct {
	conn  x11IME
	start *x11IMEStarting // an attempt in progress
	tried time.Time       // when the last attempt started

	// want is the window whose field should have the context: the last
	// one enabled with a non-password spec. win is the window that has
	// the context's focus (FocusIn sent), or nil: want once it, or its
	// top-level for a popup, has the X keyboard focus (#47 comment 6544
	// S2).
	want, win *x11Window
	// dropUntil is the stale signal rule (design note 5.6): signals read
	// before the answer to this FocusOut are dropped.
	dropUntil ibus.Token
	cursor    [4]int32 // the caret last sent, in root pixels
	cursorOK  bool     // cursor was sent to win

	// One key is out at a time (key, answered by keyTok); later keys
	// wait in queue, unsent, in order. A key that could be offered is
	// also held until the app has handled the events pushed before it
	// (App.handled has reached the key's after), and offered when the
	// app is back in wait: an event in front of it may move the focus,
	// and the EnableTextInput or DisableTextInput the app makes in
	// answer must be in effect before the key is offered (#47 comment
	// 6544 B1). Events pushed after the key do not hold it, so an app
	// that always has events waiting still gets its keys (6585 B1).
	key    *x11IMEKey
	keyTok ibus.Token
	queue  []x11IMEKey

	// The composition the daemon shows: the glue keeps it because an
	// IMEEvent is the whole state and CommitText says nothing about it.
	pre        string
	preCursor  int
	preVisible bool
	// The batch of signals not yet pushed as one IMEEvent.
	commit string
	dirty  bool
	// What the last IMEEvent showed, so a connection that ends can clear
	// it (#47 comment 6532 S6) and unchanged states are not pushed.
	// shownCursor is -1 when nothing is shown, as in the IMEEvent.
	shown       string
	shownCursor int

	evs []ibus.Event
}

// imeUsable reports whether ww has a field that may use the input
// method: enabled, and not a password field (design note section 6).
func imeUsable(ww *x11Window) bool {
	return ww != nil && ww.tiSpec != nil && !ww.tiSpec.Password
}

func (ww *x11Window) textInput(spec *TextInputSpec) {
	ww.tiSpec = spec
	ww.b.imeUpdate(ww)
}

// imeUpdate brings the context's focus and caret in line with ww's spec.
func (b *x11Backend) imeUpdate(ww *x11Window) {
	m := &b.ime
	usable := imeUsable(ww)
	if usable {
		m.want = ww
		b.imeConnect()
	} else if m.want == ww {
		m.want = nil
	}
	if m.conn == nil {
		return
	}
	if usable {
		if !b.imeHasFocus(ww) {
			// Not the window with the keyboard focus: the context stays
			// where it is, and follows when ww gets the focus (FocusIn).
			return
		}
		if m.win != ww {
			if old := m.win; old != nil {
				// The context moves between a top-level and its popup:
				// the old field's composition is reset, so it is
				// cleared there too (#47 comment 6585 N3).
				shown := m.shown != ""
				b.imeUnfocus(true)
				if shown && old.tiSpec != nil {
					b.app.push(IMEEvent{Window: old.w, CursorBegin: -1, CursorEnd: -1})
				}
			}
			b.imeFocus(ww)
		}
		b.imeCursor(ww)
		return
	}
	if m.win == ww {
		shown := m.shown != ""
		b.imeUnfocus(true)
		if ww.tiSpec != nil && shown {
			// A password field: the composition carried in is dropped,
			// as on macOS. On disable the field (widget.Root) commits
			// what it shows itself.
			b.app.push(IMEEvent{Window: ww.w, CursorBegin: -1, CursorEnd: -1})
		}
	}
}

// imeHasFocus reports whether ww has the X keyboard focus: it is the
// focused top-level, or a popup of it (keys of a popup come to its
// top-level, which has the focus).
func (b *x11Backend) imeHasFocus(ww *x11Window) bool {
	return ww != nil && b.kbFocus != nil && imeTop(ww) == b.kbFocus
}

// imeTop is the top-level of a popup, or ww itself.
func imeTop(ww *x11Window) *x11Window {
	if ww.pop != nil {
		return ww.pop.top
	}
	return ww
}

// imeFocusIn runs when ww gets the X keyboard focus: the context goes to
// the window that wants it if that is ww or one of its popups, else to
// ww's own field.
func (b *x11Backend) imeFocusIn(ww *x11Window) {
	if w := b.ime.want; imeUsable(w) && imeTop(w) == ww {
		b.imeUpdate(w)
	} else if imeUsable(ww) {
		b.imeUpdate(ww)
	}
}

// imeConnect starts connecting, off the app's goroutine, unless a
// connection is up or being made, the last attempt was too recent, or
// RADUI_X11_NOIME is set. Keys take the local path meanwhile.
func (b *x11Backend) imeConnect() {
	m := &b.ime
	if m.conn != nil || m.start != nil || os.Getenv("RADUI_X11_NOIME") != "" {
		return
	}
	if !m.tried.IsZero() && time.Since(m.tried) < x11IMERetry {
		return
	}
	m.tried = time.Now()
	st := &x11IMEStarting{}
	m.start = st
	wake := b.c.Wake
	opts := ibus.Options{Wake: wake, CallTimeout: x11IMEKeyTimeout}
	ibus.Start(ibus.DefaultConnectTimeout, opts, func(c *ibus.Client, err error) {
		st.mu.Lock()
		if st.closed {
			st.mu.Unlock()
			if c != nil {
				c.Close()
			}
			return
		}
		st.done = true
		if err == nil {
			st.conn = c
		}
		st.mu.Unlock()
		wake()
	})
}

// imeFocus gives ww's field the context.
func (b *x11Backend) imeFocus(ww *x11Window) {
	m := &b.ime
	m.conn.FocusIn()
	m.win, m.cursorOK = ww, false
	m.shown, m.shownCursor = "", -1
}

// imeUnfocus takes the focus from the context, with Reset first when
// the field is disabled or changed. The daemon may commit its
// composition in answer; the stale signal rule drops that, because the
// field (widget.Root) commits what it shows itself (design note 5.6).
func (b *x11Backend) imeUnfocus(reset bool) {
	m := &b.ime
	if reset {
		m.conn.Reset()
	}
	if tok, err := m.conn.FocusOut(); err == nil {
		m.dropUntil = tok
	}
	m.win, m.cursorOK = nil, false
	m.pre, m.preCursor, m.preVisible = "", 0, false
	m.commit, m.dirty = "", false
	m.shown, m.shownCursor = "", -1
}

// imeCursor sends the caret of ww's field in root pixels, when it
// changed since the last time.
func (b *x11Backend) imeCursor(ww *x11Window) {
	m := &b.ime
	sp := ww.tiSpec
	if sp == nil || m.conn == nil {
		return
	}
	s := ww.w.scale
	ox, oy := ww.rootX, ww.rootY
	if p := ww.pop; p != nil {
		// A popup's framebuffer starts at its logical position in the
		// top-level.
		x, y := ww.w.Position()
		ox = p.top.rootX + int(math.Round(float64(x)*s))
		oy = p.top.rootY + int(math.Round(float64(y)*s))
	}
	r := [4]int32{
		int32(ox + int(math.Round(sp.CaretX*s))), int32(oy + int(math.Round(sp.CaretY*s))),
		int32(max(1, math.Round(sp.CaretW*s))), int32(max(1, math.Round(sp.CaretH*s))),
	}
	if m.cursorOK && r == m.cursor {
		return
	}
	m.conn.SetCursorLocation(r[0], r[1], r[2], r[3])
	m.cursor, m.cursorOK = r, true
}

// imeKey offers a key to the input method, or queues it behind the key
// that is out or waiting, or until the app has handled the events
// pushed before it. It reports whether it took the key; if not, the key
// takes the local path now. A key that could not be offered now is not
// held when no key is out or waiting: it goes local at once, in the
// order typed, and that can never send a password key (#47 comment 6585
// B1).
func (b *x11Backend) imeKey(ww *x11Window, kc uint8, state uint16, pressed, repeat bool) bool {
	m := &b.ime
	k := x11IMEKey{ww: ww, kc: kc, state: state, pressed: pressed, repeat: repeat, after: b.app.pushed}
	if m.conn == nil {
		return false
	}
	if m.key != nil || len(m.queue) > 0 || b.imeCan(k) && b.app.handled < k.after {
		m.queue = append(m.queue, k)
		return true
	}
	return b.imeOffer(k)
}

// imeCan reports whether k may be sent now: the context is with a
// usable field of the window k came to, or of a popup of it (keys come
// to the window with the X focus, so a popup's field takes those of its
// top-level, #47 comment 6544 S3), and that window has not set a
// password field since (the last spec set says where the user types,
// 6585 S2).
func (b *x11Backend) imeCan(k x11IMEKey) bool {
	m := &b.ime
	if m.conn == nil || m.win == nil || imeTop(m.win) != k.ww || !imeUsable(m.win) {
		return false
	}
	return k.ww.tiSpec == nil || !k.ww.tiSpec.Password
}

// imeOffer sends k when its window's field has the context, and reports
// whether it did. Whether it may be sent is decided here, when it is
// sent, and not when it was queued: a key that waited while its field
// was disabled or became a password field is never sent (design note
// section 6).
func (b *x11Backend) imeOffer(k x11IMEKey) bool {
	m := &b.ime
	if !b.imeCan(k) {
		return false
	}
	state := uint32(k.state)
	if !k.pressed {
		state |= ibus.ReleaseMask
	}
	var code uint32
	if k.kc >= 8 {
		code = uint32(k.kc) - 8
	}
	tok, err := m.conn.ProcessKey(b.keys.lookup(k.kc, k.state), code, state)
	if err != nil {
		return false // the connection ended; its Closed event follows
	}
	m.key, m.keyTok = &k, tok
	return true
}

// imeNext sends the keys that waited, in order, until one is out or the
// first of them must wait for the app; those that may not be sent take
// the local path. With no connection every key waiting goes local at
// once.
func (b *x11Backend) imeNext() {
	m := &b.ime
	for m.key == nil && len(m.queue) > 0 {
		k := m.queue[0]
		if b.imeCan(k) && b.app.handled < k.after {
			break // the app has events from before k to handle first
		}
		m.queue = m.queue[1:]
		if !b.imeOffer(k) {
			b.imeLocal(k)
			b.imeAfter()
		}
	}
	if len(m.queue) == 0 {
		m.queue = nil
	}
}

// imeAfter makes the keys waiting wait for the events pushed so far:
// what the key in front of them did (a local key, an IMEEvent, a
// forwarded key) must be handled before the next one is offered.
func (b *x11Backend) imeAfter() {
	for i := range b.ime.queue {
		b.ime.queue[i].after = b.app.pushed
	}
}

// imeResume runs at the top of wait, when the app is back from handling
// the events it was given: the keys held for the app's turn are offered
// now (#47 comment 6544 B1). The caller does not block while the app
// has events.
func (b *x11Backend) imeResume() {
	if m := &b.ime; m.key == nil && len(m.queue) > 0 {
		b.imeNext()
	}
}

// imeLocal runs a key through the core keymap and Compose path, if its
// window is still open.
func (b *x11Backend) imeLocal(k x11IMEKey) {
	if b.windows[k.ww.id] == k.ww {
		b.keyLocal(k.ww, k.kc, k.state, k.pressed, k.repeat)
	}
}

// imeFocusOut runs when ww loses the X keyboard focus, before the
// releases of the keys still down and the FocusEvent are reported. The
// signals read so far are pushed, and a composition still shown is
// committed into the field, as GTK does with IBus (#47 comment 6544 S1,
// lead decision); the context then loses the focus (no Reset), and what
// the daemon commits at FocusOut is dropped by the stale signal rule.
// Keys waiting are reported now, in order, as they were typed while ww
// had the focus; the key that is out is forgotten, its answer and
// signals dropped, as a click that moves the focus would (design note
// 5.4, N5), so the next window's keys do not wait for it (6544 N2).
func (b *x11Backend) imeFocusOut(ww *x11Window) {
	m := &b.ime
	if m.conn != nil && m.win != nil && imeTop(m.win) == ww {
		b.imeFlush()
		if m.shown != "" {
			b.app.push(IMEEvent{Window: m.win.w, Commit: m.shown, CursorBegin: -1, CursorEnd: -1})
		}
		b.imeUnfocus(false)
	}
	if m.key != nil && m.key.ww == ww {
		m.key = nil
	}
	q := m.queue
	m.queue = nil
	for _, k := range q {
		b.imeLocal(k)
	}
}

// imeClosed forgets a closed window.
func (b *x11Backend) imeClosed(ww *x11Window) {
	m := &b.ime
	if m.want == ww {
		m.want = nil
	}
	if m.win == ww && m.conn != nil {
		b.imeUnfocus(true)
	}
	if m.key != nil && m.key.ww == ww {
		m.key = nil // its answer is dropped
	}
	m.queue = slices.DeleteFunc(m.queue, func(k x11IMEKey) bool { return k.ww == ww })
}

// imePump runs after each batch of X events: it takes a finished
// connection attempt, handles the daemon's answers and signals, and
// sends the caret again if the window moved (design note 5.5, N2).
func (b *x11Backend) imePump() {
	m := &b.ime
	if st := m.start; st != nil {
		st.mu.Lock()
		done, c := st.done, st.conn
		st.mu.Unlock()
		if done {
			m.start = nil
			if c != nil {
				m.conn = c
				if b.kbFocus != nil {
					b.imeFocusIn(b.kbFocus)
				}
			}
		}
	}
	if m.conn == nil {
		return
	}
	m.evs = m.conn.Events(m.evs[:0])
	for i := range m.evs {
		ev := m.evs[i]
		m.evs[i] = ibus.Event{}
		b.imeEvent(ev)
		if m.conn == nil {
			break // Closed: the last event
		}
	}
	if m.key == nil {
		// With a key out, its signals wait for its answer: they are
		// one IMEEvent, as one done is on Wayland (design note 5.5).
		b.imeFlush()
	}
	if m.conn != nil && m.win != nil {
		b.imeCursor(m.win)
	}
}

func (b *x11Backend) imeEvent(ev ibus.Event) {
	m := &b.ime
	switch ev.Kind {
	case ibus.Reply:
		if ev.Token == m.dropUntil {
			m.dropUntil = 0
		}
		if m.key != nil && ev.Token == m.keyTok {
			// The signals up to a key's answer are one IMEEvent, and
			// they come before what the key does locally.
			b.imeFlush()
			k := *m.key
			m.key = nil
			handled := ev.Handled && ev.Err == nil
			switch {
			case !handled:
				b.imeLocal(k)
			case !k.pressed && slices.Contains(b.keysDown, k.kc):
				// The app saw this key's press: it gets the release.
				b.imeLocal(k)
			}
			b.imeAfter()
			b.imeNext()
		}
		return
	case ibus.Closed:
		b.imeFlush()
		b.imeDown()
		return
	}
	if m.dropUntil != 0 || m.win == nil {
		return // stale: from before the last FocusOut's answer
	}
	switch ev.Kind {
	case ibus.Commit:
		m.commit += ev.Text
		m.dirty = true
	case ibus.Preedit:
		m.pre, m.preCursor, m.preVisible = ev.Text, ev.Cursor, ev.Visible
		m.dirty = true
	case ibus.HidePreedit:
		m.preVisible = false
		m.dirty = true
	case ibus.ShowPreedit:
		m.preVisible = true
		m.dirty = true
	case ibus.Forward:
		b.imeFlush()
		b.imeForward(m.win, ev)
	}
}

// imeFlush pushes the batch as one IMEEvent, if it changes anything.
func (b *x11Backend) imeFlush() {
	m := &b.ime
	if !m.dirty {
		return
	}
	m.dirty = false
	pre, cur := "", -1
	if m.preVisible && m.pre != "" {
		pre, cur = m.pre, m.preCursor
	}
	commit := m.commit
	m.commit = ""
	if m.win == nil || commit == "" && pre == m.shown && cur == m.shownCursor {
		return
	}
	m.shown, m.shownCursor = pre, cur
	b.app.push(IMEEvent{Window: m.win.w, Preedit: pre, CursorBegin: cur, CursorEnd: cur, Commit: commit})
}

// imeDown handles the end of the connection, for any reason: a shown
// composition is cleared (#47 comment 6532 S6), the key that was out and
// those waiting take the local path, and a later EnableTextInput tries
// again (at most every x11IMERetry).
func (b *x11Backend) imeDown() {
	m := &b.ime
	if m.win != nil && m.shown != "" && m.win.tiSpec != nil {
		b.app.push(IMEEvent{Window: m.win.w, CursorBegin: -1, CursorEnd: -1})
	}
	m.conn.Close()
	m.conn, m.win, m.cursorOK, m.dropUntil = nil, nil, false, 0
	m.pre, m.preCursor, m.preVisible = "", 0, false
	m.commit, m.dirty, m.shown, m.shownCursor = "", false, "", -1
	if k := m.key; k != nil {
		m.key = nil
		b.imeLocal(*k)
	}
	b.imeNext() // with no connection, every key waiting goes local
}

// imeForward reports a key the daemon sent with ForwardKeyEvent. It is
// not one of the keys offered: engines make up keys this way (BackSpace,
// Return, arrows), often with keycode 0 and a press with no release. So
// it is built from the keysym, as a KeyEvent with Code the evdev keycode
// IBus gives (X keycode minus 8, as for typed keys) and a TextEvent
// under the shortcut rule of typed keys, with no keysDown change and no
// Compose (design note 5.4, review 6519 S3). Key is the unshifted keysym
// of the keycode, as for typed keys, when the keycode types the
// forwarded keysym; else it comes from the keysym itself (6544 N5).
// It goes to the window keys come to: a popup's top-level.
func (b *x11Backend) imeForward(ww *x11Window, ev ibus.Event) {
	state := uint16(ev.State)
	pressed := ev.State&ibus.ReleaseMask == 0
	mods := b.keys.mods(state)
	key, layout := keyFromKeysym(ev.Keyval), KeyLayout{}
	if nonLatin(ev.Keyval) {
		key = evdevPosition(ev.Keycode)
	}
	if ev.Keycode != 0 && ev.Keycode <= 255-8 {
		if kc := uint8(ev.Keycode + 8); b.keys.lookup(kc, state) == ev.Keyval {
			key, layout = b.keys.key(kc, state), b.keys.layout(kc, state, pressed)
		}
	}
	ww = imeTop(ww)
	b.app.push(KeyEvent{Window: ww.w, Key: key, Code: ev.Keycode, Pressed: pressed, Mods: mods, Layout: layout})
	if !pressed || xkb.IsModifier(ev.Keyval) || mods&(ModCtrl|ModAlt|ModSuper) != 0 {
		return
	}
	if r := xkb.Rune(ev.Keyval); r != 0 && printable(string(r)) {
		b.app.push(TextEvent{ww.w, string(r)})
	}
}

// imeClose ends the connection, or the attempt, with the backend.
func (b *x11Backend) imeClose() {
	m := &b.ime
	if st := m.start; st != nil {
		st.mu.Lock()
		st.closed = true
		c := st.conn
		st.conn = nil
		st.mu.Unlock()
		if c != nil {
			c.Close()
		}
		m.start = nil
	}
	if m.conn != nil {
		m.conn.Close()
		m.conn = nil
	}
}
