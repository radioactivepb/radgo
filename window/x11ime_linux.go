//go:build linux

package window

import (
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radui-go/internal/ibus"
	"git.radon.win/radon/radui-go/platform/wayland/xkb"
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
	lost            bool // the focus left while it was out: its answer is dropped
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

	// want is the window whose focused field should have the context:
	// the last one enabled with a non-password spec. win is the window
	// that has the context's focus (FocusIn sent), or nil.
	want, win *x11Window
	// dropUntil is the stale signal rule (design note 5.6): signals read
	// before the answer to this FocusOut are dropped.
	dropUntil ibus.Token
	cursor    [4]int32 // the caret last sent, in root pixels
	cursorOK  bool     // cursor was sent to win

	// One key is out at a time (key, answered by keyTok); later keys
	// wait in queue, unsent, in order.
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
		if m.win != ww {
			if m.win != nil {
				b.imeUnfocus(true)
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
	m.shown, m.shownCursor = "", 0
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
// that is out. It reports whether it took the key; if not, the key takes
// the local path now.
func (b *x11Backend) imeKey(ww *x11Window, kc uint8, state uint16, pressed, repeat bool) bool {
	m := &b.ime
	k := x11IMEKey{ww: ww, kc: kc, state: state, pressed: pressed, repeat: repeat}
	if m.key != nil || len(m.queue) > 0 {
		m.queue = append(m.queue, k)
		return true
	}
	return b.imeOffer(k)
}

// imeOffer sends k when its window's field has the context, and reports
// whether it did. Whether it may be sent is decided here, when it is
// sent, and not when it was queued: a key that waited while its field
// was disabled or became a password field is never sent (design note
// section 6).
func (b *x11Backend) imeOffer(k x11IMEKey) bool {
	m := &b.ime
	if m.conn == nil || m.win != k.ww || !imeUsable(k.ww) {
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

// imeNext sends the keys that waited, in order, until one is out; those
// that may not be sent take the local path.
func (b *x11Backend) imeNext() {
	m := &b.ime
	for m.key == nil && len(m.queue) > 0 {
		k := m.queue[0]
		m.queue = m.queue[1:]
		if !b.imeOffer(k) {
			b.imeLocal(k)
		}
	}
	if len(m.queue) == 0 {
		m.queue = nil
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
// releases of the keys still down are reported. The context loses the
// focus too (no Reset: the field keeps its composition). Keys waiting
// are reported now, in order, as they were typed while ww had the
// focus; the key that is out is lost, or typed, as a click that moves
// the focus would (design note 5.4, N5).
func (b *x11Backend) imeFocusOut(ww *x11Window) {
	m := &b.ime
	if m.conn != nil && m.win != nil && (m.win == ww || m.win.pop != nil && m.win.pop.top == ww) {
		b.imeUnfocus(false)
	}
	if m.key != nil {
		m.key.lost = true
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
		m.key.lost = true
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
				if imeUsable(m.want) {
					b.imeFocus(m.want)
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
			case k.lost:
			case !handled:
				b.imeLocal(k)
			case !k.pressed && slices.Contains(b.keysDown, k.kc):
				// The app saw this key's press: it gets the release.
				b.imeLocal(k)
			}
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
	m.commit, m.dirty, m.shown, m.shownCursor = "", false, "", 0
	if k := m.key; k != nil {
		m.key = nil
		if !k.lost {
			b.imeLocal(*k)
		}
	}
	b.imeNext() // with no connection, every key waiting goes local
}

// imeForward reports a key the daemon sent with ForwardKeyEvent. It is
// not one of the keys offered: engines make up keys this way (BackSpace,
// Return, arrows), often with keycode 0 and a press with no release. So
// it is built from the keysym, as a KeyEvent with Code the evdev keycode
// IBus gives (X keycode minus 8, as for typed keys) and a TextEvent
// under the shortcut rule of typed keys, with no keysDown change and no
// Compose (design note 5.4, review 6519 S3).
func (b *x11Backend) imeForward(ww *x11Window, ev ibus.Event) {
	state := uint16(ev.State)
	pressed := ev.State&ibus.ReleaseMask == 0
	mods := b.keys.mods(state)
	b.app.push(KeyEvent{Window: ww.w, Key: keyFromKeysym(ev.Keyval), Code: ev.Keycode, Pressed: pressed, Mods: mods})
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
