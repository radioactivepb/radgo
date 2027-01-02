//go:build linux

package a11y

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/gfx"
)

const (
	pathPrefix = "/org/a11y/atspi/accessible/"
	rootPath   = pathPrefix + "root"
	nullPath   = "/org/a11y/atspi/null"
	ifAcc      = "org.a11y.atspi.Accessible"
	ifApp      = "org.a11y.atspi.Application"
	ifComp     = "org.a11y.atspi.Component"
	ifAction   = "org.a11y.atspi.Action"
	ifValue    = "org.a11y.atspi.Value"
	ifText     = "org.a11y.atspi.Text"
	ifEdit     = "org.a11y.atspi.EditableText"
	ifHyper    = "org.a11y.atspi.Hypertext"
	ifLink     = "org.a11y.atspi.Hyperlink"
	ifProps    = "org.freedesktop.DBus.Properties"
	evObject   = "org.a11y.atspi.Event.Object"
	evWindow   = "org.a11y.atspi.Event.Window"
)

// Adapter serves trees to AT-SPI. Make one with Open and call Close when
// done. On Linux the adapter locks its window table, so Update, Remove
// and Active may be called from any goroutine; trees passed to Update
// belong to the adapter afterwards.
type Adapter struct {
	o       Options
	session *conn // for org.a11y.Status
	bus     *conn // the accessibility bus
	desktop []any // (so) of the registry's root, our parent

	status  atomic.Bool // the desktop says assistive technologies run
	queried atomic.Bool // something has asked us a question
	appID   atomic.Int32

	mu      sync.RWMutex
	windows map[uint32]*window
	order   []uint32

	// events is held while events are sent, so that those of one change
	// stay together. It is taken before mu.
	events sync.Mutex
	held   map[heldText]*Text // what a terminal's events last told of
	timer  *time.Timer        // sends the held ones; nil when none are

	closeOnce sync.Once
	closing   atomic.Bool   // Close is ending the connections itself
	lost      atomic.Bool   // the accessibility bus went away
	done      chan struct{} // closed by end
	endOnce   sync.Once
	// activeMu is held while OnActive is called from the session bus's
	// reader or for a lost bus, so that no activity is reported after
	// the loss.
	activeMu sync.Mutex
}

type heldText struct {
	win uint32
	id  uint64
}

type window struct {
	tree   *Tree
	parent map[uint64]uint64
}

// conn is a D-Bus connection with a reader that matches replies to
// calls and hands everything else to handle.
type conn struct {
	c       *dbus.Conn
	mu      sync.Mutex
	replies map[uint32]chan *dbus.Message
	handle  func(*dbus.Message)
	ended   func() // if set, runs on the reader when it ends
	done    chan struct{}
}

// newConn starts reading c. ended, if not nil, is called on the reader
// goroutine when the connection can no longer be read, whether close
// ended it or the bus did; close waits for it to return.
func newConn(c *dbus.Conn, handle func(*dbus.Message), ended func()) *conn {
	k := &conn{c: c, replies: map[uint32]chan *dbus.Message{}, handle: handle, ended: ended, done: make(chan struct{})}
	go k.read()
	return k
}

func (k *conn) read() {
	defer close(k.done)
	for {
		m, err := k.c.Read()
		var tooLarge *dbus.TooLargeError
		if errors.As(err, &tooLarge) {
			k.skipped(tooLarge.Header)
			continue
		}
		if err != nil {
			// Leave the bus also when it is the stream that is broken
			// and not the socket: nothing would answer from here on.
			// First, as it fails a write that holds mu.
			k.c.Close()
			k.mu.Lock()
			for s, ch := range k.replies {
				close(ch)
				delete(k.replies, s)
			}
			k.mu.Unlock()
			if k.ended != nil {
				k.ended()
			}
			return
		}
		if m.Type == dbus.MethodReturn || m.Type == dbus.Error {
			k.mu.Lock()
			ch := k.replies[m.ReplySerial]
			delete(k.replies, m.ReplySerial)
			k.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		k.handle(m)
	}
}

// skipped handles a message that was too large and was dropped unread,
// which leaves the connection usable: the call it answers fails, and a
// method call that wants a reply gets an error. m is its header.
func (k *conn) skipped(m *dbus.Message) {
	switch m.Type {
	case dbus.MethodReturn, dbus.Error:
		k.mu.Lock()
		ch := k.replies[m.ReplySerial]
		delete(k.replies, m.ReplySerial)
		k.mu.Unlock()
		if ch != nil {
			ch <- &dbus.Message{Type: dbus.Error, ErrorName: dbus.ErrNameLimitsExceeded}
		}
	case dbus.MethodCall:
		// Sender is empty when the header fields were too large too.
		if m.Flags&dbus.FlagNoReply == 0 && m.Sender != "" {
			k.c.ReplyErrorMessage(m, dbus.ErrNameLimitsExceeded, "message too large")
		}
	}
}

func (k *conn) call(dest, path, iface, member, sig string, args ...any) ([]any, error) {
	return k.callCtx(context.Background(), dest, path, iface, member, sig, args...)
}

// callCtx is call that also gives up, with ctx.Err(), when ctx is done.
func (k *conn) callCtx(ctx context.Context, dest, path, iface, member, sig string, args ...any) ([]any, error) {
	ch := make(chan *dbus.Message, 1)
	k.mu.Lock()
	serial, err := k.c.CallValues(dest, path, iface, member, sig, false, args...)
	if err != nil {
		k.mu.Unlock()
		return nil, err
	}
	k.replies[serial] = ch
	k.mu.Unlock()
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, errors.New("a11y: connection closed")
		}
		if m.Type == dbus.Error {
			return nil, fmt.Errorf("a11y: %s.%s: %s", iface, member, m.ErrorName)
		}
		return m.Values()
	case <-ctx.Done():
		k.mu.Lock()
		delete(k.replies, serial)
		k.mu.Unlock()
		return nil, ctx.Err()
	case <-time.After(callTimeout):
		k.mu.Lock()
		delete(k.replies, serial)
		k.mu.Unlock()
		return nil, fmt.Errorf("a11y: %s.%s timed out", iface, member)
	}
}

// callTimeout bounds the wait for each method call's reply. It is a
// variable so tests can raise it.
var callTimeout = 5 * time.Second

// dialTimeout bounds each bus dial (connect and handshake together),
// as radlib's dbus.DialAddr does when the context has no deadline.
const dialTimeout = 2 * time.Second

// dial connects to the bus at network, addr and says Hello, giving up
// when ctx is done or after dialTimeout. The connection and its reader
// are closed before it returns on failure; radlib's context watch may
// still be finishing for a moment after.
func dial(ctx context.Context, network, addr string) (*dbus.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	return dbus.DialContext(ctx, network, addr)
}

// errForeignBus is wrapped in Open's error when the accessibility bus is
// not run by this process's user.
var errForeignBus = errors.New("a11y: the accessibility bus is not run by this user")

// peerUID reads the user id of the process behind a bus connection.
// Tests replace it.
var peerUID = (*dbus.Conn).PeerUID

// checkBusPeer refuses an accessibility bus whose daemon runs as another
// user, or whose user can't be read (fail closed; issue #107). Its
// address comes from AT_SPI_BUS_ADDRESS or the session bus's answer, and
// whoever runs that bus would get every node's text (passwords excepted)
// and could press buttons and set values through the app's actions. The
// check is made on the dialed connection itself, before anything other
// than the handshake and Hello has been sent and before its reader
// starts. This file builds only on Linux, where SO_PEERCRED always
// works on a Unix socket, so every error refuses, including
// dbus.ErrNotUnixSocket (defence in depth: radlib's ParseAddress accepts
// only unix: addresses today, so a tcp: address already fails before the
// dial). The session bus is not checked: its address
// comes from the environment, which the process already trusts.
func checkBusPeer(c *dbus.Conn, addr string) error {
	uid, err := peerUID(c)
	if err != nil {
		return fmt.Errorf("%w at %s: %w", errForeignBus, addr, err)
	}
	if self := os.Getuid(); uid != self {
		return fmt.Errorf("%w at %s: it runs as uid %d, this process as uid %d", errForeignBus, addr, uid, self)
	}
	return nil
}

func (k *conn) close() {
	k.c.Close()
	<-k.done
}

// Open connects to the accessibility bus and registers the application.
//
// It fails with an error wrapping ErrUnsupported (test with errors.Is)
// when there is no D-Bus session bus, no AT-SPI bus address, an AT-SPI
// bus run by another user (or whose user can't be read), or the
// registry refuses the application; the text after it says which. Carry
// on without accessibility then. Open may take a while as the desktop
// starts the accessibility service, and may run on any goroutine.
//
// ctx bounds the opening only (see "Opening and the context" in the
// package doc). When ctx is done before Open finishes, Open stops
// waiting on the bus, unregisters the application if the registry had
// already taken it, closes the connections it opened (their reader
// goroutines end before Open returns, and a bus dial under way is
// interrupted) and returns an error wrapping ctx.Err() and not
// ErrUnsupported; nothing Open started outlives it, except that
// radlib's watch on ctx during a dial may finish a moment later.
// Cancelling ctx
// after Open returned has no effect.
//
// The adapter runs its own goroutines until Close, one reading each
// bus (see Done for what happens when the accessibility bus goes
// away). Callbacks in opt run on them: OnRequest on the accessibility
// bus's reader, OnActive on that one or on the session bus's reader,
// so OnActive may run at the same time as OnRequest. A nil opt means
// the zero Options; *opt is copied, and its zero fields mean the
// defaults listed in Options. The environment variable RADUI_A11Y
// forces Active on (see the package doc).
func Open(ctx context.Context, opt *Options) (*Adapter, error) {
	if ctx.Err() != nil {
		return nil, cancelled(ctx)
	}
	a := &Adapter{o: resolve(opt), windows: map[uint32]*window{}, done: make(chan struct{})}
	// fail undoes what was done so far (close is the teardown) and
	// returns err, or the context's error when ctx is done: a failure
	// caused by giving up is not "no service".
	fail := func(close func(), err error) (*Adapter, error) {
		if close != nil {
			close()
		}
		// A socket deadline taken from ctx's deadline can fire
		// before ctx's own timer marks it done; once the deadline has
		// passed, wait for ctx so the error is ctx's, not "no
		// service".
		if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
			<-ctx.Done()
		}
		if ctx.Err() != nil {
			return nil, cancelled(ctx)
		}
		return nil, err
	}
	network, address, err := dbus.SessionBusAddress()
	var sc *dbus.Conn
	if err == nil {
		sc, err = dial(ctx, network, address)
	}
	if err != nil {
		return fail(nil, fmt.Errorf("%w: %v", ErrUnsupported, err))
	}
	a.session = newConn(sc, a.sessionMessage, nil)
	addr := os.Getenv("AT_SPI_BUS_ADDRESS")
	if addr == "" {
		vs, err := a.session.callCtx(ctx, "org.a11y.Bus", "/org/a11y/bus", "org.a11y.Bus", "GetAddress", "")
		if err != nil || len(vs) != 1 {
			return fail(a.session.close, fmt.Errorf("%w: %v", ErrUnsupported, err))
		}
		addr, _ = vs[0].(string)
	}
	network, address, err = dbus.ParseAddress(addr)
	if err == nil {
		var bc *dbus.Conn
		if bc, err = dial(ctx, network, address); err == nil {
			if err := checkBusPeer(bc, addr); err != nil {
				bc.Close()
				return fail(a.session.close, fmt.Errorf("%w: %w", ErrUnsupported, err))
			}
			a.bus = newConn(bc, a.serve, a.busEnded)
		}
	}
	if err != nil {
		return fail(a.session.close, fmt.Errorf("%w: %v", ErrUnsupported, err))
	}
	vs, err := a.bus.callCtx(ctx, "org.a11y.atspi.Registry", rootPath, "org.a11y.atspi.Socket", "Embed", "(so)",
		[]any{a.bus.c.Name, rootPath})
	if err != nil || len(vs) != 1 {
		// Close also unembeds, in case the registry took the
		// application before ctx was done.
		return fail(a.Close, fmt.Errorf("%w: registering: %v", ErrUnsupported, err))
	}
	a.desktop, _ = vs[0].([]any)
	if len(a.desktop) != 2 {
		a.desktop = a.nullRef()
	}
	// Assistive technologies set org.a11y.Status; follow it.
	a.session.callCtx(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s",
		"type='signal',interface='org.freedesktop.DBus.Properties',member='PropertiesChanged',path='/org/a11y/bus'")
	on := forcedActive()
	for _, p := range []string{"IsEnabled", "ScreenReaderEnabled"} {
		if vs, err := a.session.callCtx(ctx, "org.a11y.Bus", "/org/a11y/bus", ifProps, "Get", "ss", "org.a11y.Status", p); err == nil && len(vs) == 1 && vs[0] == true {
			on = true
		}
	}
	if ctx.Err() != nil {
		return fail(a.Close, nil)
	}
	a.status.Store(on)
	return a, nil
}

// Active reports whether assistive technologies are listening, so that
// building trees is worth it. It is false once the accessibility bus
// has gone away (Done).
func (a *Adapter) Active() bool { return !a.lost.Load() && (a.status.Load() || a.queried.Load()) }

// Done returns a channel that is closed when the adapter no longer
// serves: the accessibility bus went away (its daemon crashed or was
// restarted, or the connection to it broke), or Close was called. Each
// call returns the same channel. Any goroutine may call it.
//
// When the bus goes away the adapter stays safe to use: Active is
// false from then on, Update, Remove and Announce do nothing, and
// OnActive is called with false if Active was true. The adapter does
// not reconnect. Call Close, and Open a new one when the service is
// back.
//
// Only the accessibility bus counts. Losing the session bus leaves the
// adapter serving, but it no longer hears when the desktop turns
// assistive technologies on or off (org.a11y.Status). A registry
// (at-spi2-registryd) that restarts on a bus that stays up is not
// noticed.
func (a *Adapter) Done() <-chan struct{} { return a.done }

func (a *Adapter) end() { a.endOnce.Do(func() { close(a.done) }) }

// busEnded runs on the accessibility bus's reader when it ends. It may
// run before Open has returned.
func (a *Adapter) busEnded() {
	if a.closing.Load() {
		return // Close ends Done once it has closed everything
	}
	a.activeMu.Lock()
	defer a.activeMu.Unlock()
	was := a.Active()
	a.lost.Store(true)
	a.end()
	if was && a.o.OnActive != nil {
		a.o.OnActive(false)
	}
}

func (a *Adapter) setActive() {
	if !a.queried.Swap(true) && !a.status.Load() && a.o.OnActive != nil {
		a.o.OnActive(true)
	}
}

func (a *Adapter) sessionMessage(m *dbus.Message) {
	if m.Type != dbus.Signal || m.Member != "PropertiesChanged" || m.Path != "/org/a11y/bus" {
		return
	}
	vs, err := m.Values()
	if err != nil || len(vs) < 2 || vs[0] != "org.a11y.Status" {
		return
	}
	changed, _ := vs[1].(map[string]any)
	a.activeMu.Lock()
	defer a.activeMu.Unlock()
	if a.lost.Load() {
		return // nothing to listen to any more
	}
	on := a.status.Load()
	for _, p := range []string{"IsEnabled", "ScreenReaderEnabled"} {
		if v, ok := changed[p].(bool); ok {
			on = v
		}
	}
	if a.status.Swap(on) != on && a.o.OnActive != nil {
		a.o.OnActive(a.Active())
	}
}

// Close unregisters the application and closes its bus connections.
// Only the first call does anything; later and concurrent calls return
// once it is done. Do not call it from OnRequest or OnActive, which run
// on the bus goroutine that Close waits for, and do not block those
// callbacks waiting for the goroutine that calls Close (see
// Options.OnRequest). Do not use the adapter afterwards.
func (a *Adapter) Close() {
	a.closeOnce.Do(func() {
		a.closing.Store(true)
		defer a.end()
		if a.bus != nil {
			a.bus.c.CallValues("org.a11y.atspi.Registry", rootPath, "org.a11y.atspi.Socket", "Unembed", "(so)", true,
				[]any{a.bus.c.Name, rootPath})
			a.bus.close()
		}
		a.session.close()
		// Last, as events that wait for a stuck bus end with bus.close.
		a.events.Lock()
		a.dropHeld(func(heldText) bool { return true })
		a.events.Unlock()
	})
}

// Update replaces window win's tree. The adapter keeps t, so the caller
// must not change it afterwards. Events for the differences from the
// previous tree are sent when assistive technologies listen; for the
// first tree, that the window is there and, if it is active, that it and
// its focused node have the keyboard. Once the accessibility bus has
// gone away (Done) it does nothing.
func (a *Adapter) Update(win uint32, t *Tree) {
	if a.lost.Load() {
		return
	}
	a.events.Lock()
	defer a.events.Unlock()
	a.mu.RLock()
	old := a.windows[win]
	a.mu.RUnlock()
	if old != nil && a.heldIsDue(win, old.tree, t) {
		a.sendHeld()
	}
	a.mu.Lock()
	// A tree made from the one this window has carries its changes:
	// patch the parent links and compare only the changed nodes.
	incremental := old != nil && t.Prev != nil && t.Prev == old.tree
	w := &window{tree: t}
	if incremental {
		w.parent = maps.Clone(old.parent)
		for _, id := range t.Removed {
			delete(w.parent, id)
		}
		for _, id := range t.Changed {
			if n := t.Nodes[id]; n != nil {
				for _, c := range n.Children {
					w.parent[c] = id
				}
			}
		}
	} else {
		w.parent = make(map[uint64]uint64, len(t.Nodes))
		for id, n := range t.Nodes {
			for _, c := range n.Children {
				w.parent[c] = id
			}
		}
	}
	a.windows[win] = w
	index := slices.Index(a.order, win)
	if index < 0 {
		index = len(a.order)
		a.order = append(a.order, win)
	}
	a.mu.Unlock()
	if !a.Active() {
		return
	}
	if old == nil {
		a.emit(rootPath, evObject, "ChildrenChanged", "add", int32(index), 0, dbus.Variant{Sig: "(so)", Value: a.ref(win, t.Root)})
		// The window may have got the keyboard before its first tree:
		// the adapter is often opened after the window (radgo #264).
		if activeWindow(t) {
			a.emit(nodePath(win, t.Root), evWindow, "Activate", "", 0, 0, dbus.Variant{Sig: "s", Value: t.Nodes[t.Root].Name})
			if f := t.Nodes[t.Focus]; f != nil {
				a.emit(nodePath(win, f.ID), evObject, "StateChanged", "focused", 1, 0, dbus.Variant{Sig: "i", Value: int32(0)})
			}
		}
		return
	}
	var ids []uint64
	if incremental {
		ids = slices.Clone(t.Changed)
	} else {
		ids = make([]uint64, 0, len(t.Nodes))
		for id := range t.Nodes {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	a.diff(win, old, w, ids)
}

// holdText keeps the events for a terminal's change from o for
// terminalHold. The caller holds a.events.
func (a *Adapter) holdText(h heldText, o *Text) {
	if a.held[h] != nil {
		return // told of together
	}
	if a.held == nil {
		a.held = map[heldText]*Text{}
	}
	a.held[h] = o
	if a.timer == nil {
		var t *time.Timer
		t = time.AfterFunc(terminalHold, func() {
			a.events.Lock()
			defer a.events.Unlock()
			if a.timer == t { // not sent or dropped meanwhile
				a.sendHeld()
			}
		})
		a.timer = t
	}
}

// heldIsDue reports whether the held events must go out before the
// window's tree old becomes t: the keyboard goes elsewhere, a terminal
// goes, or output that was not told of yet does. The caller holds
// a.events.
func (a *Adapter) heldIsDue(win uint32, old, t *Tree) bool {
	if len(a.held) == 0 {
		return false
	}
	if t.Focus != old.Focus || activeWindow(t) != activeWindow(old) {
		return true
	}
	for h, told := range a.held {
		o, n := old.Nodes[h.id], t.Nodes[h.id]
		if h.win != win || n == o {
			continue
		}
		if o == nil || n == nil || n.Role != o.Role || o.Text == nil || n.Text == nil ||
			losesOutput(told.Value, o.Text.Value, n.Text.Value) {
			return true
		}
	}
	return false
}

// sendHeld sends the held events of all terminals. The caller holds
// a.events.
func (a *Adapter) sendHeld() {
	held := a.held
	a.dropHeld(func(heldText) bool { return true })
	for h, o := range held {
		a.mu.RLock()
		var n *Node
		if w := a.windows[h.win]; w != nil {
			n = w.tree.Nodes[h.id]
		}
		a.mu.RUnlock()
		if n != nil && n.Text != nil {
			a.textEvents(nodePath(h.win, h.id), o, n.Text, true)
		}
	}
}

// dropHeld forgets the held events that drop picks. The caller holds
// a.events.
func (a *Adapter) dropHeld(drop func(heldText) bool) {
	held := maps.Clone(a.held)
	maps.DeleteFunc(held, func(h heldText, _ *Text) bool { return drop(h) })
	a.held = held
	if len(held) == 0 && a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
}

// Remove forgets window win and, while assistive technologies listen,
// tells them the window is gone. A win that is not known is ignored.
// Do not call it from OnRequest or OnActive: this adapter tolerates
// that, but others wait in Remove for a running callback, so portable
// apps must not (see Options.OnRequest).
func (a *Adapter) Remove(win uint32) {
	if a.lost.Load() {
		return
	}
	a.events.Lock()
	defer a.events.Unlock()
	a.dropHeld(func(h heldText) bool { return h.win == win })
	a.mu.Lock()
	w := a.windows[win]
	index := slices.Index(a.order, win)
	delete(a.windows, win)
	if index >= 0 {
		a.order = slices.Delete(a.order, index, index+1)
	}
	a.mu.Unlock()
	if w != nil && a.Active() {
		a.emit(rootPath, evObject, "ChildrenChanged", "remove", int32(index), 0, dbus.Variant{Sig: "(so)", Value: a.ref(win, w.tree.Root)})
	}
}

// AT-SPI live region politeness (AtspiLive).
const (
	atspiLivePolite    = 1
	atspiLiveAssertive = 2
)

// Announce asks screen readers to say text, without moving the focus:
// a status change such as "3 files copied". p says whether it waits for
// what is being read (Polite) or interrupts it (Assertive). Text is
// trimmed of space and cut to 1024 bytes; empty text is ignored, as is
// everything while no assistive technology listens (Active).
//
// It sends AT-SPI's object:announcement event from window win's root
// node (from the application when win is not known), which Orca 46 and
// later read; older screen readers ignore it. Any goroutine may call
// it.
func (a *Adapter) Announce(win uint32, text string, p Politeness) {
	text = announceText(text)
	if text == "" || !a.Active() {
		return
	}
	a.events.Lock()
	defer a.events.Unlock()
	a.sendHeld() // the output came first
	path := rootPath
	a.mu.Lock()
	if w := a.windows[win]; w != nil {
		path = nodePath(win, w.tree.Root)
	}
	a.mu.Unlock()
	live := int32(atspiLivePolite)
	if p == Assertive {
		live = atspiLiveAssertive
	}
	a.emit(path, evObject, "Announcement", "", live, 0, dbus.Variant{Sig: "s", Value: text})
}

func (a *Adapter) emit(path, iface, member, detail string, d1, d2 int32, data any) {
	a.bus.c.EmitValues(path, iface, member, "siiva{sv}", validUTF8(detail), d1, d2, clean(data), map[string]any{})
}

func clean(v any) any {
	c, _ := cleanValue(v)
	return c
}

// validUTF8 returns s with each NUL and each byte that is not part of
// valid UTF-8 replaced by U+FFFD. D-Bus allows neither in a string, and
// dbus-daemon disconnects a sender of invalid UTF-8, which would take
// the app off the accessibility bus. One replacement per byte keeps the
// character count, since character offsets here count each such byte as
// one character (as ranging over a Go string does).
func validUTF8(s string) string {
	if utf8.ValidString(s) && strings.IndexByte(s, 0) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		if r == 0 {
			r = utf8.RuneError
		}
		b.WriteRune(r)
	}
	return b.String()
}

// cleanValue returns v with validUTF8 applied to every string in it,
// and whether that changed anything. It copies what it changes and
// never changes v, which may be tree data.
func cleanValue(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		c := validUTF8(x)
		return c, c != x
	case dbus.Variant:
		c, changed := cleanValue(x.Value)
		x.Value = c
		return x, changed
	case []string:
		return cleanList(x, func(e string) (string, bool) { c := validUTF8(e); return c, c != e })
	case []any:
		return cleanList(x, cleanValue)
	case [][]any:
		return cleanList(x, func(e []any) ([]any, bool) { return cleanList(e, cleanValue) })
	case map[string]any:
		var out map[string]any
		for k, e := range x {
			ck := validUTF8(k)
			ce, changed := cleanValue(e)
			if ck != k || changed {
				if out == nil {
					out = maps.Clone(x)
				}
				delete(out, k)
				out[ck] = ce
			}
		}
		if out != nil {
			return out, true
		}
	}
	return v, false
}

// cleanList applies f to each element of vs, copying vs on the
// first change.
func cleanList[T any](vs []T, f func(T) (T, bool)) ([]T, bool) {
	var out []T
	for i, e := range vs {
		if c, changed := f(e); changed {
			if out == nil {
				out = slices.Clone(vs)
			}
			out[i] = c
		}
	}
	if out != nil {
		return out, true
	}
	return vs, false
}

// nullRef is the reference to no object. It names this program, as ATK's
// bridge does: libatspi aborts its caller (Orca) on an empty name in a
// Hyperlink's reference.
func (a *Adapter) nullRef() []any { return []any{a.bus.c.Name, nullPath} }

func (a *Adapter) ref(win uint32, id uint64) []any {
	return []any{a.bus.c.Name, nodePath(win, id)}
}

func nodePath(win uint32, id uint64) string {
	return pathPrefix + strconv.FormatUint(uint64(win), 10) + "_" + strconv.FormatUint(id, 10)
}

func parsePath(p string) (win uint32, id uint64, ok bool) {
	rest, found := strings.CutPrefix(p, pathPrefix)
	if !found {
		return 0, 0, false
	}
	ws, is, found := strings.Cut(rest, "_")
	if !found {
		return 0, 0, false
	}
	w, err1 := strconv.ParseUint(ws, 10, 32)
	i, err2 := strconv.ParseUint(is, 10, 64)
	return uint32(w), i, err1 == nil && err2 == nil
}

// --- events ---

var stateEvents = []struct {
	s    State
	name string
}{
	{Focused, "focused"}, {Checked, "checked"}, {Mixed, "indeterminate"}, {Selected, "selected"},
	{Expanded, "expanded"}, {Pressed, "pressed"}, {Busy, "busy"}, {Active, "active"},
	{Editable, "editable"}, {ReadOnly, "read-only"}, {Invalid, "invalid-entry"},
}

// diff reports the changes between old and w to listeners, looking at
// the nodes ids (sorted), which hold every node that may differ.
func (a *Adapter) diff(win uint32, old, w *window, ids []uint64) {
	// Losing focus is reported before gaining it.
	if old.tree.Focus != w.tree.Focus {
		if n := old.tree.Nodes[old.tree.Focus]; n != nil && w.tree.Nodes[n.ID] != nil {
			a.emit(nodePath(win, n.ID), evObject, "StateChanged", "focused", 0, 0, dbus.Variant{Sig: "i", Value: int32(0)})
		}
	}
	// The node that gets the focus in this update, if any. It is said
	// again when the window becomes active, as Orca takes the window
	// itself as focused then (radgo #264).
	var gained uint64
	if f := w.tree.Focus; (f != old.tree.Focus || !activeWindow(old.tree) && activeWindow(w.tree)) && w.tree.Nodes[f] != nil {
		gained = f
	}
	var shown []uint64
	for _, id := range ids {
		n, o := w.tree.Nodes[id], old.tree.Nodes[id]
		if o == nil && n != nil && n.Role == RoleAlert && n.States&Offscreen == 0 {
			shown = append(shown, id)
		}
		if o == nil || n == nil || n == o {
			continue
		}
		path := nodePath(win, id)
		if n.Name != o.Name {
			a.emit(path, evObject, "PropertyChange", "accessible-name", 0, 0, dbus.Variant{Sig: "s", Value: n.Name})
		}
		if n.Description != o.Description {
			a.emit(path, evObject, "PropertyChange", "accessible-description", 0, 0, dbus.Variant{Sig: "s", Value: n.Description})
		}
		if n.Role == RoleWindow && n.States&Active != o.States&Active {
			member := "Deactivate"
			if n.States&Active != 0 {
				member = "Activate"
			}
			a.emit(path, evWindow, member, "", 0, 0, dbus.Variant{Sig: "s", Value: n.Name})
		}
		if dialogWindow(n) != dialogWindow(o) {
			// The Modal state turns a window root into a dialog and back.
			on := int32(0)
			if n.States&Modal != 0 {
				on = 1
			}
			a.emit(path, evObject, "StateChanged", "modal", on, 0, dbus.Variant{Sig: "i", Value: int32(0)})
			a.emit(path, evObject, "PropertyChange", "accessible-role", 0, 0, dbus.Variant{Sig: "u", Value: atspiRole(target{win: win, n: n})})
		}
		if n.Role == RoleList && o.Role == RoleList {
			// Whether a list is a list or a list box goes by its items.
			if r := atspiRole(target{win: win, w: w, n: n}); r != atspiRole(target{win: win, w: old, n: o}) {
				a.emit(path, evObject, "PropertyChange", "accessible-role", 0, 0, dbus.Variant{Sig: "u", Value: r})
			}
		}
		for _, se := range stateEvents {
			if n.States&se.s == o.States&se.s {
				continue
			}
			if se.s == Focused {
				continue // follows Tree.Focus, below
			}
			on := int32(0)
			if n.States&se.s != 0 {
				on = 1
			}
			// Clients change the states they hold by these events, so
			// collapsed is told too, and before expanded, which Orca
			// speaks: with both it says collapsed.
			if se.s == Expanded && n.States&Expandable != 0 {
				a.emit(path, evObject, "StateChanged", "collapsed", 1-on, 0, dbus.Variant{Sig: "i", Value: int32(0)})
			}
			a.emit(path, evObject, "StateChanged", se.name, on, 0, dbus.Variant{Sig: "i", Value: int32(0)})
		}
		if n.States&Disabled != o.States&Disabled {
			on := int32(1)
			if n.States&Disabled != 0 {
				on = 0
			}
			a.emit(path, evObject, "StateChanged", "enabled", on, 0, dbus.Variant{Sig: "i", Value: int32(0)})
			a.emit(path, evObject, "StateChanged", "sensitive", on, 0, dbus.Variant{Sig: "i", Value: int32(0)})
		}
		a.gridEvents(path, o.Grid, n.Grid)
		// Not for cells: a sideways scroll would tell of every cell in
		// view, and Orca asks for a cell's state when it gets to it.
		if n.States&Offscreen != o.States&Offscreen && n.Role != RoleTableCell {
			on := int32(1)
			if n.States&Offscreen != 0 {
				on = 0
			}
			a.emit(path, evObject, "StateChanged", "showing", on, 0, dbus.Variant{Sig: "i", Value: int32(0)})
		}
		if !slices.Equal(n.Children, o.Children) {
			for i := len(o.Children) - 1; i >= 0; i-- { // last first, so each index holds
				if c := o.Children[i]; !slices.Contains(n.Children, c) {
					a.emit(path, evObject, "ChildrenChanged", "remove", int32(i), 0, dbus.Variant{Sig: "(so)", Value: a.ref(win, c)})
				}
			}
			for i, c := range n.Children {
				if !slices.Contains(o.Children, c) {
					a.emit(path, evObject, "ChildrenChanged", "add", int32(i), 0, dbus.Variant{Sig: "(so)", Value: a.ref(win, c)})
				}
			}
		}
		if n.Value != nil && o.Value != nil && !n.Value.Quiet && n.Value.Now != o.Value.Now {
			a.emit(path, evObject, "PropertyChange", "accessible-value", 0, 0, dbus.Variant{Sig: "d", Value: n.Value.Now})
		}
		// The text of a node that just got the focus is read with the
		// focus. Its caret events would come first, and Orca takes one
		// as the focus having moved, says nothing for it, and then
		// drops the focus event (radgo #651).
		if n.Text != nil && o.Text != nil && id != gained {
			h := heldText{win, id}
			if n.Role == RoleTerminal && (a.held[h] != nil || isOutput(o.Text, n.Text)) {
				a.holdText(h, o.Text)
			} else {
				a.textEvents(path, o.Text, n.Text, n.Role == RoleTerminal)
			}
		}
	}
	// A new notification (a toast) says it is showing, which is what
	// screen readers announce notifications on; its parent's
	// ChildrenChanged came above.
	for _, id := range shown {
		a.emit(nodePath(win, id), evObject, "StateChanged", "showing", 1, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	}
	// Gaining focus comes last, after the changes that led to it.
	if gained != 0 {
		a.emit(nodePath(win, gained), evObject, "StateChanged", "focused", 1, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	}
}

// textEvents reports the changed middle of the text, in characters. In
// a terminal, the lines that scrolled off the top are reported first.
func (a *Adapter) textEvents(path string, o, n *Text, terminal bool) {
	if o.Value == n.Value && !slices.Equal(o.Runs, n.Runs) {
		a.emit(path, evObject, "TextAttributesChanged", "", 0, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	}
	if o.Value != n.Value {
		var at int
		var del, ins string
		if !terminal {
			at, del, ins = textChange(o.Value, n.Value)
		} else {
			var gone string
			gone, at, del, ins = terminalEdit(o, n)
			if gone != "" {
				a.emit(path, evObject, "TextChanged", "delete", 0, int32(utf8.RuneCountInString(gone)), dbus.Variant{Sig: "s", Value: eventText(gone)})
			}
		}
		if del != "" {
			a.emit(path, evObject, "TextChanged", "delete", int32(at), int32(utf8.RuneCountInString(del)), dbus.Variant{Sig: "s", Value: eventText(del)})
		}
		if ins != "" {
			a.emit(path, evObject, "TextChanged", "insert", int32(at), int32(utf8.RuneCountInString(ins)), dbus.Variant{Sig: "s", Value: eventText(ins)})
		}
	}
	if o.Caret != n.Caret || o.Value != n.Value {
		a.emit(path, evObject, "TextCaretMoved", "", int32(runes(n.Value, n.Caret)), 0, dbus.Variant{Sig: "i", Value: int32(0)})
	}
	if o.SelStart != n.SelStart || o.SelEnd != n.SelEnd {
		a.emit(path, evObject, "TextSelectionChanged", "", 0, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	}
}

// --- serving ---

type target struct {
	root bool
	win  uint32
	w    *window
	n    *Node
}

// parent returns the ID and node of t's parent. ok is false for the
// root, a node with no parent link, and a link to a node the tree does
// not have (a stale link left by an incremental update).
func (t target) parent() (uint64, *Node, bool) {
	if t.root || t.w == nil || t.n == nil {
		return 0, nil, false
	}
	id, ok := t.w.parent[t.n.ID]
	if !ok {
		return 0, nil, false
	}
	pn, ok := t.w.tree.Nodes[id]
	return id, pn, ok && pn != nil
}

func (a *Adapter) lookup(path string) (target, bool) {
	if path == rootPath {
		return target{root: true}, true
	}
	win, id, ok := parsePath(path)
	if !ok {
		return target{}, false
	}
	w := a.windows[win]
	if w == nil {
		return target{}, false
	}
	n := w.tree.Nodes[id]
	if n == nil {
		return target{}, false
	}
	return target{win: win, w: w, n: n}, true
}

func (a *Adapter) serve(m *dbus.Message) {
	if m.Type != dbus.MethodCall {
		return
	}
	if m.Iface == "org.freedesktop.DBus.Peer" {
		a.bus.c.ReplyValues(m, "")
		return
	}
	a.setActive()
	if m.Path == "/org/a11y/atspi/cache" && m.Iface == "org.a11y.atspi.Cache" && m.Member == "GetItems" {
		// Clients fill their cache by asking each object instead.
		a.bus.c.ReplyValues(m, "a((so)(so)(so)iiassusau)", []any{})
		return
	}
	vs, err := m.Values()
	if err != nil {
		a.bus.c.ReplyError(m, "org.freedesktop.DBus.Error.InvalidArgs")
		return
	}
	a.mu.RLock()
	t, ok := a.lookup(m.Path)
	var sig string
	var out []any
	var req *Request
	if ok {
		sig, out, req, ok = a.answer(t, m.Iface, m.Member, vs)
	}
	a.mu.RUnlock()
	if !ok {
		a.bus.c.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
		return
	}
	if req != nil && (a.o.OnRequest == nil || !accepts(t.n, req.Kind)) {
		if sig != "b" { // setting a property has no answer but an error
			a.bus.c.ReplyError(m, "org.freedesktop.DBus.Error.NotSupported")
			return
		}
		req, out = nil, []any{false}
	}
	out, _ = cleanList(out, cleanValue)
	if err := a.bus.c.ReplyValues(m, sig, out...); err != nil {
		a.bus.c.ReplyError(m, "org.freedesktop.DBus.Error.Failed")
	}
	if req != nil {
		a.o.OnRequest(*req)
	}
}

func arg[T any](vs []any, i int) T {
	var zero T
	if i >= len(vs) {
		return zero
	}
	v, _ := vs[i].(T)
	return v
}

// interfaces lists what a node implements.
func (a *Adapter) interfaces(t target) []string {
	if t.root {
		return []string{ifAcc, ifApp}
	}
	out := []string{ifAcc, ifComp}
	if len(a.actionNames(t)) > 0 {
		out = append(out, ifAction)
	}
	if t.n.Value != nil {
		out = append(out, ifValue)
	}
	if t.n.Text != nil {
		out = append(out, ifText)
		if edits := KindsOf(SetText, InsertText, DeleteText); t.n.States&Editable != 0 && t.n.Refuses&edits != edits {
			out = append(out, ifEdit)
		}
		// Offered before the first link: clients keep the list.
		if t.n.Text.Runs != nil {
			out = append(out, ifHyper)
		}
	}
	if _, _, ok := a.linkOf(t); ok {
		out = append(out, ifLink)
	}
	if t.n.Grid != nil {
		out = append(out, ifTable)
	}
	if c := t.n.Cell; c != nil && t.n.Role == RoleTableCell && c.Row >= 0 && t.tableOf() != nil {
		out = append(out, ifTableCell)
	}
	return out
}

func (a *Adapter) implements(t target, iface string) bool {
	return slices.Contains(a.interfaces(t), iface)
}

// answer returns the reply for a call; ok is false for an unknown method.
func (a *Adapter) answer(t target, iface, member string, vs []any) (sig string, out []any, req *Request, ok bool) {
	if iface == ifProps {
		switch member {
		case "Get":
			v, ok := a.property(t, arg[string](vs, 0), arg[string](vs, 1))
			return "v", []any{v}, nil, ok
		case "GetAll":
			all := map[string]any{}
			for _, p := range propertyNames[arg[string](vs, 0)] {
				if v, ok := a.property(t, arg[string](vs, 0), p); ok {
					all[p] = v
				}
			}
			return "a{sv}", []any{all}, nil, true
		case "Set":
			// Set is "ssv": a malformed call (too few arguments, or a
			// value of the wrong type) is refused, not read as zero.
			if len(vs) < 3 {
				return "", nil, nil, false
			}
			iface, _ := vs[0].(string)
			name, _ := vs[1].(string)
			switch iface + "." + name {
			case ifApp + ".Id":
				id, ok := vs[2].(int32)
				if !ok {
					return "", nil, nil, false
				}
				a.appID.Store(id)
				return "", nil, nil, true
			case ifValue + ".CurrentValue":
				if t.n == nil || t.n.Value == nil {
					return "", nil, nil, false
				}
				f, ok := vs[2].(float64)
				if !ok {
					return "", nil, nil, false
				}
				return "", nil, &Request{Window: t.win, Node: t.n.ID, Kind: SetValue, Number: f}, true
			}
			return "", nil, nil, false
		}
		return "", nil, nil, false
	}
	if !a.implements(t, iface) {
		return "", nil, nil, false
	}
	switch iface {
	case ifAcc:
		return a.accessible(t, member, vs)
	case ifApp:
		if member == "GetLocale" {
			return "s", []any{locale()}, nil, true
		}
	case ifComp:
		return a.component(t, member, vs)
	case ifAction:
		return a.action(t, member, vs)
	case ifText:
		return a.text(t, member, vs)
	case ifEdit:
		return a.editable(t, member, vs)
	case ifHyper:
		sig, out, ok := a.hypertext(t, member, vs)
		return sig, out, nil, ok
	case ifLink:
		sig, out, ok := a.hyperlink(t, member, vs)
		return sig, out, nil, ok
	case ifTable:
		sig, out, ok := a.table(t, member, vs)
		return sig, out, nil, ok
	case ifTableCell:
		sig, out, ok := a.tableCell(t, member)
		return sig, out, nil, ok
	}
	return "", nil, nil, false
}

var propertyNames = map[string][]string{
	ifAcc:    {"Name", "Description", "Parent", "ChildCount", "Locale", "AccessibleId", "HelpText"},
	ifApp:    {"ToolkitName", "Version", "AtspiVersion", "Id"},
	ifAction: {"NActions"},
	ifLink:   {"NAnchors", "StartIndex", "EndIndex"},
	ifValue:  {"MinimumValue", "MaximumValue", "MinimumIncrement", "CurrentValue", "Text"},
	ifText:   {"CharacterCount", "CaretOffset"},
	ifTable: {"NRows", "NColumns", "Caption", "Summary", "NSelectedRows",
		"NSelectedColumns"},
	ifTableCell: {"ColumnSpan", "RowSpan", "Position", "Table"},
}

func (a *Adapter) property(t target, iface, name string) (any, bool) {
	if !a.implements(t, iface) {
		return nil, false
	}
	switch iface {
	case ifTable:
		return a.tableProperty(t, name)
	case ifTableCell:
		return a.tableCellProperty(t, name)
	}
	switch iface + "." + name {
	case ifAcc + ".Name":
		if t.root {
			return a.o.AppName, true
		}
		return t.n.Name, true
	case ifAcc + ".Description":
		if t.root {
			return "", true
		}
		return t.n.Description, true
	case ifAcc + ".HelpText":
		return "", true
	case ifAcc + ".Parent":
		return dbus.Variant{Sig: "(so)", Value: a.parentRef(t)}, true
	case ifAcc + ".ChildCount":
		return int32(len(a.children(t))), true
	case ifAcc + ".Locale":
		return locale(), true
	case ifAcc + ".AccessibleId":
		if t.root {
			return "", true
		}
		return strconv.FormatUint(t.n.ID, 10), true
	case ifLink + ".NAnchors":
		if _, _, ok := a.linkOf(t); !ok {
			return nil, false
		}
		return int32(1), true // libatspi reads "i", whatever the XML says
	case ifLink + ".StartIndex", ifLink + ".EndIndex":
		tx, l, ok := a.linkOf(t)
		if !ok {
			return nil, false
		}
		if name == "StartIndex" {
			return int32(runes(tx.Value, l.start)), true
		}
		return int32(runes(tx.Value, l.end)), true
	case ifApp + ".ToolkitName":
		return a.o.Toolkit, true
	case ifApp + ".Version":
		return a.o.Version, true
	case ifApp + ".AtspiVersion":
		return "2.1", true
	case ifApp + ".Id":
		return a.appID.Load(), true
	case ifAction + ".NActions":
		return int32(len(a.actionNames(t))), true
	case ifValue + ".MinimumValue":
		return t.n.Value.Min, true
	case ifValue + ".MaximumValue":
		return t.n.Value.Max, true
	case ifValue + ".MinimumIncrement":
		return t.n.Value.Step, true
	case ifValue + ".CurrentValue":
		return t.n.Value.Now, true
	case ifValue + ".Text":
		return valueText(t.n), true
	case ifText + ".CharacterCount":
		return int32(utf8.RuneCountInString(t.n.Text.Value)), true
	case ifText + ".CaretOffset":
		return int32(runes(t.n.Text.Value, t.n.Text.Caret)), true
	}
	return nil, false
}

// valueText is a value in words: the node's own, or, for a slider that
// steps by parts of one, the number with the step's decimals. Orca says a
// value of 1 or more without text as a whole number, so 3.1 and 3.2 both
// as 3.
func valueText(n *Node) string {
	v := n.Value
	if v.Text != "" || n.Role != RoleSlider || !(v.Step > 0 && v.Step < 1) {
		return v.Text
	}
	p := 10.0
	for p < 1e4 && math.Abs(v.Step*p-math.Round(v.Step*p)) > 1e-6 {
		p *= 10
	}
	x := math.Round(v.Now*p) / p
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return ""
	}
	return strconv.FormatFloat(x, 'f', -1, 64)
}

func locale() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return "C"
}

// listSize is the number of items of the list t, as its items say.
func listSize(t target) (int, bool) {
	if t.n.Role != RoleList || t.w == nil {
		return 0, false
	}
	for _, c := range t.n.Children {
		if n := t.w.tree.Nodes[c]; n != nil {
			if _, size, ok := placeInList(n); ok {
				return size, true
			}
		}
	}
	return 0, false
}

// children returns the refs of t's children.
func (a *Adapter) children(t target) [][]any {
	var out [][]any
	if t.root {
		for _, win := range a.order {
			if w := a.windows[win]; w != nil {
				out = append(out, a.ref(win, w.tree.Root))
			}
		}
		return out
	}
	for _, c := range t.n.Children {
		if t.w.tree.Nodes[c] != nil {
			out = append(out, a.ref(t.win, c))
		}
	}
	return out
}

func (a *Adapter) parentRef(t target) []any {
	if t.root {
		return a.desktop
	}
	if t.n.ID == t.w.tree.Root {
		return []any{a.bus.c.Name, rootPath}
	}
	if id, _, ok := t.parent(); ok {
		return a.ref(t.win, id)
	}
	return a.nullRef()
}

func (a *Adapter) indexInParent(t target) int32 {
	if t.root {
		return -1
	}
	if t.n.ID == t.w.tree.Root {
		return int32(slices.Index(a.order, t.win))
	}
	if _, p, ok := t.parent(); ok {
		return int32(slices.Index(p.Children, t.n.ID))
	}
	return -1
}

func anyRefs(refs [][]any) []any {
	out := make([]any, len(refs))
	for i, r := range refs {
		out[i] = r
	}
	return out
}

func (a *Adapter) accessible(t target, member string, vs []any) (string, []any, *Request, bool) {
	switch member {
	case "GetChildAtIndex":
		cs := a.children(t)
		i := arg[int32](vs, 0)
		if i < 0 || int(i) >= len(cs) {
			return "(so)", []any{a.nullRef()}, nil, true
		}
		return "(so)", []any{cs[i]}, nil, true
	case "GetChildren":
		return "a(so)", []any{anyRefs(a.children(t))}, nil, true
	case "GetIndexInParent":
		return "i", []any{a.indexInParent(t)}, nil, true
	case "GetRelationSet":
		return "a(ua(so))", []any{a.relations(t)}, nil, true
	case "GetRole":
		return "u", []any{atspiRole(t)}, nil, true
	case "GetRoleName", "GetLocalizedRoleName":
		return "s", []any{roleNames[atspiRole(t)]}, nil, true
	case "GetState":
		lo, hi := atspiStates(t)
		return "au", []any{[]uint32{lo, hi}}, nil, true
	case "GetAttributes":
		attrs := map[string]any{"toolkit": a.o.Toolkit}
		if !t.root && t.n.Level > 0 {
			attrs["level"] = strconv.Itoa(t.n.Level)
		}
		if !t.root {
			if pos, size, ok := placeInList(t.n); ok {
				attrs["posinset"], attrs["setsize"] = strconv.Itoa(pos), strconv.Itoa(size)
			}
			// A list says how long it is itself: Orca takes a list
			// without the attribute to be as long as its parent says,
			// which under a list item is the outer list (#300).
			if size, ok := listSize(t); ok {
				attrs["setsize"] = strconv.Itoa(size)
			}
		}
		return "a{ss}", []any{attrs}, nil, true
	case "GetApplication":
		return "(so)", []any{[]any{a.bus.c.Name, rootPath}}, nil, true
	case "GetInterfaces":
		return "as", []any{a.interfaces(t)}, nil, true
	}
	return "", nil, nil, false
}

// atspiRole maps a node's role to AT-SPI's.
func atspiRole(t target) uint32 {
	if t.root {
		return 75 // application
	}
	if dialogWindow(t.n) {
		return roleMap[RoleDialog]
	}
	r := t.n.Role
	if staticList(t) || partialList(t) {
		return 31 // list
	}
	if int(r) < len(roleMap) {
		return roleMap[r]
	}
	return 67 // unknown
}

// partialList reports whether t is a list with nodes for only some of its
// items. Orca says of such a list box how many of its items are "available",
// meaning the ones with nodes, and of a list how many there are (radgo #652).
// A multi-select one stays a list box, which is what Orca calls multi-select.
func partialList(t target) bool {
	size, ok := listSize(t)
	return ok && size > len(t.n.Children) && t.n.States&MultiSelect == 0
}

// staticList reports whether t is a list that is only read, such as a
// document's bulleted list: it takes no focus and nothing in it can be
// picked. AT-SPI calls that a list, and one to choose from a list box.
func staticList(t target) bool {
	n := t.n
	if n.Role != RoleList || n.States&(Focusable|MultiSelect) != 0 || len(n.Children) == 0 || t.w == nil {
		return false
	}
	for _, id := range n.Children {
		c := t.w.tree.Nodes[id]
		if c == nil || c.Role != RoleListItem || c.States&Selectable != 0 || len(c.Actions) > 0 {
			return false
		}
	}
	return true
}

var roleMap = [...]uint32{
	RoleNone: 39, RoleWindow: 23, RoleGroup: 39, RoleLabel: 29, RoleHeading: 83, RoleButton: 43,
	RoleToggleButton: 62, RoleCheckBox: 7, RoleRadioButton: 44, RoleTextField: 79, RoleTextArea: 61,
	RolePassword: 40, RoleSlider: 51, RoleProgressBar: 42, RoleList: 98, RoleListItem: 32, RoleTree: 65,
	RoleTreeItem: 91, RoleTabList: 38, RoleTab: 37, RoleTabPanel: 39, RoleMenuBar: 34, RoleMenu: 33,
	RoleMenuItem: 35, RoleCheckMenuItem: 8, RoleSeparator: 50, RoleDialog: 16, RoleAlert: 101,
	RoleComboBox: 11, RoleScrollView: 49, RoleImage: 27, RoleTooltip: 64, RoleStatusBar: 54, RoleLink: 88,
	RoleTable: 55, RoleTableRow: 90, RoleTableCell: 56, RoleColumnHeader: 57, RoleSpinButton: 52,
	RoleSplitPane: 53, RoleToolBar: 63, RoleTerminal: 60,
}

var roleNames = map[uint32]string{
	31: "list", 75: "application", 23: "frame", 39: "panel", 29: "label", 83: "heading", 43: "push button",
	62: "toggle button", 7: "check box", 44: "radio button", 79: "entry", 61: "text", 40: "password text",
	51: "slider", 42: "progress bar", 98: "list box", 32: "list item", 65: "tree", 91: "tree item",
	38: "page tab list", 37: "page tab", 34: "menu bar", 33: "menu", 35: "menu item", 8: "check menu item",
	50: "separator", 16: "dialog", 101: "notification", 11: "combo box", 49: "scroll pane", 27: "image",
	64: "tool tip", 54: "status bar", 88: "link", 67: "unknown", 55: "table", 90: "table row",
	56: "table cell", 57: "table column header", 52: "spin button", 53: "split pane", 63: "tool bar",
	60: "terminal",
}

// AT-SPI state numbers.
const (
	sActive          = 1
	sBusy            = 3
	sChecked         = 4
	sCollapsed       = 5
	sEditable        = 7
	sEnabled         = 8
	sExpandable      = 9
	sExpanded        = 10
	sFocusable       = 11
	sFocused         = 12
	sHorizontal      = 14
	sModal           = 16
	sMultiLine       = 17
	sMultiselectable = 18
	sPressed         = 20
	sResizable       = 21
	sSelectable      = 22
	sSelected        = 23
	sSensitive       = 24
	sShowing         = 25
	sSingleLine      = 26
	sVertical        = 29
	sVisible         = 30
	sIndeterminate   = 32
	sInvalidEntry    = 36
	sSelectableText  = 38
	sIsDefault       = 39
	sCheckable       = 41
	sHasPopup        = 42
	sReadOnly        = 43
)

func atspiStates(t target) (lo, hi uint32) {
	set := func(b int) {
		if b < 32 {
			lo |= 1 << b
		} else {
			hi |= 1 << (b - 32)
		}
	}
	if t.root {
		return
	}
	s := t.n.States
	set(sVisible)
	if s&Offscreen == 0 {
		set(sShowing)
	}
	if s&Disabled == 0 {
		set(sEnabled)
		set(sSensitive)
	}
	flags := []struct {
		f State
		b int
	}{
		{Focusable, sFocusable}, {Focused, sFocused}, {Checkable, sCheckable}, {Checked, sChecked},
		{Mixed, sIndeterminate}, {Selectable, sSelectable}, {Selected, sSelected}, {Expandable, sExpandable},
		{Pressed, sPressed}, {Editable, sEditable}, {ReadOnly, sReadOnly}, {Multiline, sMultiLine},
		{Modal, sModal}, {Default, sIsDefault}, {HasPopup, sHasPopup}, {Busy, sBusy}, {Active, sActive},
		{Horizontal, sHorizontal}, {Vertical, sVertical}, {MultiSelect, sMultiselectable},
		{Invalid, sInvalidEntry},
	}
	for _, f := range flags {
		if s&f.f != 0 {
			set(f.b)
		}
	}
	if s&Busy != 0 && t.n.Role == RoleProgressBar {
		// Only a progress bar's busy is indeterminate: on a checkbox
		// indeterminate means mixed.
		set(sIndeterminate)
	}
	// Expanded holds without Expandable too (a popup that is open), as
	// the "expanded" StateChanged events report it.
	if s&Expanded != 0 {
		set(sExpanded)
	} else if s&Expandable != 0 {
		set(sCollapsed)
	}
	if t.n.Text != nil {
		if accepts(t.n, SetSelection) {
			set(sSelectableText)
		}
		if s&Editable != 0 && s&Multiline == 0 {
			set(sSingleLine)
		}
	}
	if t.n.Role == RoleWindow {
		set(sResizable)
	}
	return
}

// --- Component ---

// bounds is the node's rectangle for a coordinate type: 0 screen, 1
// window, 2 parent. Wayland never tells a client where its window is,
// so screen coordinates are window coordinates.
func (a *Adapter) bounds(t target, coordType uint32) (x, y, w, h int32) {
	return a.rel(t, t.n.Bounds, coordType)
}

// rel converts b, in window coordinates, to coordType: window for screen
// (0) and window (1), the parent node's origin for parent (2).
func (a *Adapter) rel(t target, b gfx.Rect, coordType uint32) (x, y, w, h int32) {
	if coordType == 2 {
		if _, p, ok := t.parent(); ok {
			pb := p.Bounds
			b.X -= pb.X
			b.Y -= pb.Y
		}
	}
	r := func(v float64) int32 { return int32(math.Round(max(-1e9, min(1e9, v)))) }
	return r(b.X), r(b.Y), r(b.W), r(b.H)
}

func (a *Adapter) component(t target, member string, vs []any) (string, []any, *Request, bool) {
	switch member {
	case "GetExtents":
		x, y, w, h := a.bounds(t, arg[uint32](vs, 0))
		return "(iiii)", []any{[]any{x, y, w, h}}, nil, true
	case "GetPosition":
		x, y, _, _ := a.bounds(t, arg[uint32](vs, 0))
		return "ii", []any{x, y}, nil, true
	case "GetSize":
		_, _, w, h := a.bounds(t, 1)
		return "ii", []any{w, h}, nil, true
	case "Contains":
		px, py := arg[int32](vs, 0), arg[int32](vs, 1)
		x, y, w, h := a.bounds(t, arg[uint32](vs, 2))
		return "b", []any{px >= x && py >= y && px < x+w && py < y+h}, nil, true
	case "GetAccessibleAtPoint":
		px, py := float64(arg[int32](vs, 0)), float64(arg[int32](vs, 1))
		if arg[uint32](vs, 2) == 2 {
			px += t.n.Bounds.X
			py += t.n.Bounds.Y
		}
		hit := a.hit(t, px, py)
		if hit == 0 {
			return "(so)", []any{a.nullRef()}, nil, true
		}
		return "(so)", []any{a.ref(t.win, hit)}, nil, true
	case "GetLayer":
		if t.n.Role == RoleWindow {
			return "u", []any{uint32(7)}, nil, true
		}
		return "u", []any{uint32(3)}, nil, true
	case "GetMDIZOrder":
		return "n", []any{int16(0)}, nil, true
	case "GetAlpha":
		return "d", []any{1.0}, nil, true
	case "GrabFocus":
		if t.n.States&Focusable == 0 {
			return "b", []any{false}, nil, true
		}
		return "b", []any{true}, &Request{Window: t.win, Node: t.n.ID, Kind: DoAction, Action: Focus}, true
	case "SetExtents", "SetPosition", "SetSize", "ScrollTo", "ScrollToPoint":
		return "b", []any{false}, nil, true
	}
	return "", nil, nil, false
}

// hit finds the deepest descendant of t (or t) containing the point.
func (a *Adapter) hit(t target, x, y float64) uint64 {
	n := t.n
	in := func(n *Node) bool {
		b := n.Bounds
		return x >= b.X && y >= b.Y && x < b.X+b.W && y < b.Y+b.H
	}
	if !in(n) {
		return 0
	}
	for depth := 0; depth < 1000; depth++ {
		var next *Node
		for i := len(n.Children) - 1; i >= 0; i-- { // the last child is on top
			if c := t.w.tree.Nodes[n.Children[i]]; c != nil && in(c) {
				next = c
				break
			}
		}
		if next == nil {
			break
		}
		n = next
	}
	return n.ID
}

// --- Action ---

func (a *Adapter) action(t target, member string, vs []any) (string, []any, *Request, bool) {
	acts, names := t.n.Actions, a.actionNames(t)
	i := int(arg[int32](vs, 0))
	valid := i >= 0 && i < len(names)
	switch member {
	case "GetName", "GetLocalizedName":
		if !valid {
			return "s", []any{""}, nil, true
		}
		return "s", []any{names[i]}, nil, true
	case "GetDescription", "GetKeyBinding":
		return "s", []any{""}, nil, true
	case "GetActions":
		out := make([]any, len(names))
		for j, name := range names {
			out[j] = []any{name, "", ""}
		}
		return "a(sss)", []any{out}, nil, true
	case "DoAction":
		if !valid || i >= len(acts) { // a link that can't be followed
			return "b", []any{false}, nil, true
		}
		return "b", []any{true}, &Request{Window: t.win, Node: t.n.ID, Kind: DoAction, Action: acts[i]}, true
	}
	return "", nil, nil, false
}

// --- Text ---

// boundary maps GetTextAtOffset's boundary types onto granularities.
func boundary(t uint32) uint32 {
	switch t {
	case 0:
		return 0
	case 1, 2:
		return 1
	case 3, 4:
		return 2
	}
	return 3
}

func sub(s string, start, end int) string {
	return s[bytesAt(s, start):bytesAt(s, end)]
}

func (a *Adapter) text(t target, member string, vs []any) (string, []any, *Request, bool) {
	tx := t.n.Text
	s := tx.Value
	n := utf8.RuneCountInString(s)
	clamp := func(v int32) int {
		if v < 0 {
			return n
		}
		return min(int(v), n)
	}
	switch member {
	case "GetText":
		start, end := clamp(arg[int32](vs, 0)), clamp(arg[int32](vs, 1))
		if start > end {
			start = end
		}
		return "s", []any{sub(s, start, end)}, nil, true
	case "GetCharacterAtOffset":
		o := int(arg[int32](vs, 0))
		if o < 0 || o >= n {
			return "i", []any{int32(0)}, nil, true
		}
		r, _ := utf8.DecodeRuneInString(s[bytesAt(s, o):])
		return "i", []any{int32(r)}, nil, true
	case "GetStringAtOffset":
		st, en := span(s, tx.Lines, int(arg[int32](vs, 0)), arg[uint32](vs, 1))
		return "sii", []any{sub(s, st, en), int32(st), int32(en)}, nil, true
	case "GetTextAtOffset", "GetTextBeforeOffset", "GetTextAfterOffset":
		g := boundary(arg[uint32](vs, 1))
		off := int(arg[int32](vs, 0))
		st, en := span(s, tx.Lines, off, g)
		switch member {
		case "GetTextBeforeOffset":
			if st == 0 {
				st, en = 0, 0
			} else {
				st, en = span(s, tx.Lines, st-1, g)
			}
		case "GetTextAfterOffset":
			if en >= n {
				st, en = n, n
			} else {
				st, en = span(s, tx.Lines, en, g)
			}
		}
		return "sii", []any{sub(s, st, en), int32(st), int32(en)}, nil, true
	case "SetCaretOffset":
		o := bytesAt(s, clamp(arg[int32](vs, 0)))
		return "b", []any{true}, &Request{Window: t.win, Node: t.n.ID, Kind: SetSelection, Start: o, End: o}, true
	case "GetNSelections":
		if tx.SelStart != tx.SelEnd {
			return "i", []any{int32(1)}, nil, true
		}
		return "i", []any{int32(0)}, nil, true
	case "GetSelection":
		if tx.SelStart == tx.SelEnd || arg[int32](vs, 0) != 0 {
			return "ii", []any{int32(0), int32(0)}, nil, true
		}
		return "ii", []any{int32(runes(s, tx.SelStart)), int32(runes(s, tx.SelEnd))}, nil, true
	case "AddSelection", "SetSelection":
		i := 0
		if member == "SetSelection" {
			if arg[int32](vs, 0) != 0 {
				return "b", []any{false}, nil, true
			}
			i = 1
		}
		st, en := bytesAt(s, clamp(arg[int32](vs, i))), bytesAt(s, clamp(arg[int32](vs, i+1)))
		return "b", []any{true}, &Request{Window: t.win, Node: t.n.ID, Kind: SetSelection, Start: st, End: en}, true
	case "RemoveSelection":
		c := tx.Caret
		return "b", []any{true}, &Request{Window: t.win, Node: t.n.ID, Kind: SetSelection, Start: c, End: c}, true
	case "GetAttributes", "GetAttributeRun":
		m, start, end := attributeRun(tx, clamp(arg[int32](vs, 0)))
		return "a{ss}ii", []any{m, start, end}, nil, true
	case "GetDefaultAttributes", "GetDefaultAttributeSet":
		return "a{ss}", []any{map[string]any{}}, nil, true
	case "GetAttributeValue":
		m, _, _ := attributeRun(tx, clamp(arg[int32](vs, 0)))
		v, _ := m[arg[string](vs, 1)].(string)
		return "s", []any{v}, nil, true
	case "GetCharacterExtents", "GetRangeExtents":
		ct := arg[uint32](vs, 1)
		st := clamp(arg[int32](vs, 0))
		en := st + 1
		if member == "GetRangeExtents" {
			ct = arg[uint32](vs, 2)
			en = clamp(arg[int32](vs, 1))
			if en < st {
				st, en = en, st
			}
		}
		if len(tx.Lines) == 0 {
			// No layout in the tree: give the field's bounds.
			x, y, w, h := a.bounds(t, ct)
			return "iiii", []any{x, y, w, h}, nil, true
		}
		// One pass over the range's byte offsets, not a scan from the
		// start of the text for each character.
		b := bytesAt(s, st)
		r := charBox(tx, b)
		o := st
		for i := range s[b:] {
			if i == 0 {
				continue
			}
			if o++; o >= en {
				break
			}
			c := charBox(tx, b+i)
			x0, y0 := min(r.X, c.X), min(r.Y, c.Y)
			x1, y1 := max(r.X+r.W, c.X+c.W), max(r.Y+r.H, c.Y+c.H)
			r = gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		}
		x, y, w, h := a.rel(t, r, ct)
		return "iiii", []any{x, y, w, h}, nil, true
	case "GetOffsetAtPoint":
		x, y := float64(arg[int32](vs, 0)), float64(arg[int32](vs, 1))
		if arg[uint32](vs, 2) == 2 {
			ox, oy, _, _ := a.rel(t, gfx.Rect{}, 2)
			x, y = x-float64(ox), y-float64(oy)
		}
		if b := offsetAt(tx, x, y); b >= 0 {
			return "i", []any{int32(runes(s, b))}, nil, true
		}
		return "i", []any{int32(-1)}, nil, true
	}
	return "", nil, nil, false
}

func (a *Adapter) editable(t target, member string, vs []any) (string, []any, *Request, bool) {
	s := t.n.Text.Value
	n := utf8.RuneCountInString(s)
	at := func(v int32) int { return bytesAt(s, max(0, min(int(v), n))) }
	r := &Request{Window: t.win, Node: t.n.ID}
	switch member {
	case "SetTextContents":
		r.Kind, r.Str = SetText, arg[string](vs, 0)
	case "InsertText":
		text := arg[string](vs, 1)
		if l := int(arg[int32](vs, 2)); l >= 0 && l < utf8.RuneCountInString(text) {
			text = text[:bytesAt(text, l)]
		}
		r.Kind, r.Start, r.Str = InsertText, at(arg[int32](vs, 0)), text
	case "DeleteText":
		r.Kind, r.Start, r.End = DeleteText, at(arg[int32](vs, 0)), at(arg[int32](vs, 1))
	case "CopyText":
		return "", nil, nil, true
	case "CutText", "PasteText":
		return "b", []any{false}, nil, true
	default:
		return "", nil, nil, false
	}
	return "b", []any{true}, r, true
}
