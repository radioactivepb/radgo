package ibus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
	"git.radon.win/radon/radui-go/v2/internal/peercred"
)

// Capability bits for SetCapabilities (ibus src/ibustypes.h).
const (
	CapPreeditText     = 1 << 0
	CapAuxiliaryText   = 1 << 1
	CapLookupTable     = 1 << 2
	CapFocus           = 1 << 3
	CapProperty        = 1 << 4
	CapSurroundingText = 1 << 5
)

// ReleaseMask is set in the state of a key release (IBUS_RELEASE_MASK).
// The other state bits are the X modifier bits.
const ReleaseMask = 1 << 30

// Limits. Reaching queueLen, maxPending or maxInbox ends the connection. A message
// over 64 KiB or a text over MaxText is dropped and the connection stays.
const (
	queueLen   = 64       // calls waiting for the writer
	maxPending = 256      // calls sent and not answered
	maxInbox   = 1024     // events not yet taken with Events
	maxMessage = 64 << 10 // Conn.MaxMessage: larger messages are skipped
	maxSkipped = 256      // unrelated messages read while waiting in Connect
)

// Errors a connection ends with, given in the Closed event and by Err.
var (
	ErrClosed   = errors.New("ibus: closed")
	ErrTimeout  = errors.New("ibus: call not answered in time")
	ErrOverflow = errors.New("ibus: too many calls or events waiting")
	ErrGone     = errors.New("ibus: the daemon left the bus")
)

// DefaultCallTimeout is Options.CallTimeout's default.
const DefaultCallTimeout = 500 * time.Millisecond

// DefaultConnectTimeout is the limit Start puts on Connect.
const DefaultConnectTimeout = time.Second

// Options configure a Client. The zero value is usable.
type Options struct {
	// ClientName is the argument of CreateInputContext. Default "radui".
	ClientName string
	// Capabilities are sent with SetCapabilities once the context
	// exists. Zero means CapPreeditText|CapFocus: the preedit is drawn
	// in the field, and keys are offered only while focused.
	Capabilities uint32
	// CallTimeout bounds every call's answer, counted from the moment
	// the call is made. Zero means DefaultCallTimeout.
	CallTimeout time.Duration
	// Wake, if set, is called when the inbox gets an event while it was
	// empty, from the reader or another of the Client's goroutines. It
	// must not block or call the Client. The X11 backend passes
	// x11.Conn.Wake.
	Wake func()
	// Trace, if set, sees every message read, before it is decoded, on
	// the goroutine that reads it. For check 101 and debugging.
	Trace func(m *dbus.Message)
}

// Token names one call; its answer is the Reply event with the same
// Token. Tokens count up from 1 per Client.
type Token uint64

// Kind is the kind of an Event.
type Kind uint8

// Event kinds.
const (
	// Reply answers the call named by Token and Method. Err is the
	// error answer, if any; Handled is ProcessKeyEvent's answer.
	Reply Kind = iota + 1
	// Commit: insert Text.
	Commit
	// Preedit: the composition is Text, with the cursor at byte Cursor
	// (converted from IBus's characters and clamped). Visible false
	// means the daemon hides it.
	Preedit
	// HidePreedit: hide the composition, keeping its text.
	HidePreedit
	// ShowPreedit: show the last composition again.
	ShowPreedit
	// Forward: a key the daemon sends back or made up, with its own
	// Keyval, Keycode (evdev, often 0) and State (ReleaseMask for a
	// release).
	Forward
	// Closed is the last event of a connection that ended for any reason
	// but Close. Err says why.
	Closed
)

// Event is a reply or signal from the daemon, in the order the bus
// delivered it.
type Event struct {
	Kind    Kind
	Token   Token
	Method  string
	Handled bool
	Err     error
	Text    string
	Cursor  int
	Visible bool

	Keyval, Keycode, State uint32
}

// Client is one input context on a daemon. Its methods may be called
// from any goroutine and never block on the connection.
type Client struct {
	conn    *dbus.Conn
	dest    string // org.freedesktop.IBus or org.freedesktop.portal.IBus
	path    string // the input context
	owner   string // sender of CreateInputContext's reply
	session bool   // on a dbus-daemon: the sender of signals is checked
	timeout time.Duration
	wake    func()
	trace   func(*dbus.Message)
	out     chan outCall
	wg      sync.WaitGroup

	mu      sync.Mutex
	cond    *sync.Cond // writing, writes or err changed
	err     error
	done    chan struct{}
	next    Token
	pending map[Token]pendingCall
	serials map[uint32]Token // filled by the writer once a call is sent
	writing bool             // the writer is inside a send
	writes  uint64           // sends finished
	inbox   []Event
	timer   *time.Timer
	armed   bool
	// cursor is the newest SetCursorLocation not yet sent: while one
	// waits for the writer, a later one replaces its rectangle instead
	// of queueing another call (#47 comment 6532 S4).
	cursor struct {
		queued     bool
		tok        Token
		x, y, w, h int32
	}
}

type pendingCall struct {
	method string
	made   time.Time
}

type outCall struct {
	token       Token
	member, sig string
	args        []any
	cursor      bool          // SetCursorLocation: the arguments are c.cursor's when sent
	answer      *dbus.Message // not a call: answer this method call with UnknownMethod
}

// Start runs Connect on a goroutine of its own, bounded by limit
// (DefaultConnectTimeout when 0), and gives the result to done on that
// goroutine. It returns at once.
func Start(limit time.Duration, opts Options, done func(*Client, error)) {
	if limit <= 0 {
		limit = DefaultConnectTimeout
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		c, err := Connect(ctx, opts)
		cancel()
		done(c, err)
	}()
}

// Connect tries each of Targets in turn and returns a Client on the
// first daemon that creates an input context. ctx bounds the whole
// attempt: when it ends, the connection in progress is closed and
// Connect returns.
func Connect(ctx context.Context, opts Options) (*Client, error) {
	var errs []error
	for _, t := range Targets() {
		c, err := connectTarget(ctx, t, opts, realEnv)
		if err == nil {
			return c, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", t.From, err))
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("ibus: no daemon: %w", errors.Join(errs...))
}

// ErrNotUser is returned (wrapped) by Connect and ConnectTarget when the
// process behind an IBus address runs as another user.
var ErrNotUser = peercred.ErrNotUser

// peerUID reads the user id of the process behind a D-Bus connection.
// Tests replace it.
var peerUID = (*dbus.Conn).PeerUID

// goos is runtime.GOOS; tests change it to check the non-Linux policy.
var goos = runtime.GOOS

// checkDaemonUser refuses an IBus address (from IBUS_ADDRESS or the
// address file, not the session bus) whose socket is held by a process
// of another user (security audit finding I1, issue #80). An old IBus
// listens on an abstract socket, whose name any local user can bind once
// the daemon has died and before a new one rewrites the address file;
// that process would get every key typed into a non-password field and
// could type text into the app. uid and err are c.PeerUID()'s answer
// for the connection to addr. On Linux the peer's user comes from
// SO_PEERCRED; when it can't be read the address is refused (fail
// closed), errors.ErrUnsupported included. Where peer credentials are
// not supported (errors.ErrUnsupported, off Linux only) a file-system
// socket is allowed and an abstract one is refused; only Linux has abstract names. A current IBus puts its socket
// file in a per-user directory (~/.cache/ibus) that other users can't
// write to; an older one (unix:tmpdir=/tmp) on a BSD leaves it in /tmp,
// mode 1777, where another user could create the name while no daemon
// runs. That case is allowed, since the peer's user can't be read there.
// A connection that is not a Unix socket (dbus.ErrNotUnixSocket) is
// always refused; that is defence in depth, since radlib's ParseAddress
// accepts only unix: addresses today.
//
// The check is made on the D-Bus connection itself, right after the
// handshake and Hello and before any other message, so the daemon that
// is checked is the one that gets the keys (radlib-go #199 closed the
// window of the earlier check on a separate connection).
func checkDaemonUser(addr string, uid int, err error) error {
	if err == nil {
		if self := os.Getuid(); uid != self {
			err = fmt.Errorf("%w: uid %d, this process runs as uid %d", ErrNotUser, uid, self)
		} else {
			return nil
		}
	} else if goos != "linux" && errors.Is(err, errors.ErrUnsupported) && !strings.HasPrefix(addr, "@") {
		// On Linux SO_PEERCRED always works on a Unix socket; an errno
		// that matches ErrUnsupported (ENOTSUP, ENOSYS) is a failure.
		return nil
	}
	return fmt.Errorf("ibus: refusing the daemon at %s: %w", addr, err)
}

// ConnectTarget is Connect for one target.
func ConnectTarget(ctx context.Context, t Target, opts Options) (*Client, error) {
	return connectTarget(ctx, t, opts, realEnv)
}

func connectTarget(ctx context.Context, t Target, opts Options, e env) (*Client, error) {
	var network, addr string
	var err error
	if t.Portal && t.Addr == "" {
		network, addr, err = dbus.SessionBusAddress()
	} else {
		network, addr, err = dbus.ParseAddress(t.Addr)
	}
	if err != nil {
		return nil, err
	}
	session := t.Portal
	if !session {
		if sn, sa, err := dbus.SessionBusAddress(); err == nil && sn == network && sa == addr {
			session = true // Fcitx5 writes the session bus into the address file
		}
	}
	conn, err := dbus.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	if !session {
		uid, err := peerUID(conn)
		if err := checkDaemonUser(addr, uid, err); err != nil {
			conn.Close()
			return nil, err
		}
	}
	conn.MaxMessage = maxMessage
	// Every step below reads or writes conn; closing it is what ends a
	// step that ctx has run out on.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	fail := func(err error) (*Client, error) {
		stop()
		conn.Close()
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("%w (%v)", cerr, err)
		}
		return nil, err
	}

	dest, iface := ibusName, ibusName
	if t.Portal {
		dest, iface = portalName, portalIface
		if !inSandbox(e) {
			m, err := callSync(conn, opts.Trace, busName, busPath, busName, "NameHasOwner", "s", portalName)
			if err != nil {
				return fail(err)
			}
			if vs, err := m.Values(); err != nil || len(vs) != 1 || vs[0] != true {
				return fail(errNoPortal)
			}
		}
	}
	name := opts.ClientName
	if name == "" {
		name = "radui"
	}
	m, err := callSync(conn, opts.Trace, dest, ibusPath, iface, "CreateInputContext", "s", name)
	if err != nil {
		return fail(err)
	}
	if m.Sig != "o" {
		return fail(fmt.Errorf("ibus: CreateInputContext answered %q", m.Sig))
	}
	path := m.Decoder().Str()
	if !validPath(path) {
		return fail(fmt.Errorf("ibus: bad input context path %q", path))
	}
	owner := m.Sender
	if !session {
		owner = "" // ibus-daemon's own bus: senders are not checked (design note section 5)
	}
	// On ibus-daemon's bus signals come straight to the context's
	// connection; on a dbus-daemon they need a match. No sender in the
	// rule: on ibus-daemon's bus the sender is the fixed name
	// org.freedesktop.IBus.
	if err := conn.AddMatch("type='signal',interface='" + contextIface + "',path='" + path + "'"); err != nil {
		return fail(err)
	}
	if session {
		if err := conn.AddMatch("type='signal',sender='" + busName + "',interface='" + busName +
			"',member='NameOwnerChanged',arg0='" + dest + "'"); err != nil {
			return fail(err)
		}
	}
	caps := opts.Capabilities
	if caps == 0 {
		caps = CapPreeditText | CapFocus
	}
	if _, err := callSync(conn, opts.Trace, dest, path, contextIface, "SetCapabilities", "u", caps); err != nil {
		return fail(err)
	}
	if !stop() {
		// ctx ended as the last step finished: conn is closed or about to be.
		conn.Close()
		return nil, ctx.Err()
	}
	timeout := opts.CallTimeout
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}
	c := &Client{
		conn: conn, dest: dest, path: path, owner: owner, session: session,
		timeout: timeout, wake: opts.Wake, trace: opts.Trace,
		out:     make(chan outCall, queueLen),
		done:    make(chan struct{}),
		pending: map[Token]pendingCall{},
		serials: map[uint32]Token{},
	}
	c.cond = sync.NewCond(&c.mu)
	c.timer = time.AfterFunc(time.Hour, c.checkTimeouts)
	c.timer.Stop()
	c.wg.Add(2)
	go c.read()
	go c.write()
	return c, nil
}

// validPath reports whether p is a D-Bus object path, which also keeps
// it safe inside a quoted match rule.
func validPath(p string) bool {
	if len(p) == 0 || len(p) > 255 || p[0] != '/' || (len(p) > 1 && strings.HasSuffix(p, "/")) || strings.Contains(p, "//") {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if !(c == '/' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// callSync makes a call on a conn nobody else reads yet and waits for its
// answer, dropping what else arrives (at most maxSkipped messages).
func callSync(conn *dbus.Conn, trace func(*dbus.Message), dest, path, iface, member, sig string, args ...any) (*dbus.Message, error) {
	serial, err := conn.CallValues(dest, path, iface, member, sig, false, args...)
	if err != nil {
		return nil, err
	}
	for range maxSkipped {
		m, err := conn.Read()
		if err != nil {
			var tl *dbus.TooLargeError
			if errors.As(err, &tl) {
				if tl.Header != nil && tl.Header.ReplySerial == serial && tl.Header.Type != dbus.Signal {
					return nil, err
				}
				continue
			}
			return nil, err
		}
		closeFiles(m)
		if trace != nil {
			trace(m)
		}
		if m.ReplySerial != serial || (m.Type != dbus.MethodReturn && m.Type != dbus.Error) {
			continue
		}
		if m.Type == dbus.Error {
			return nil, callError(m)
		}
		return m, nil
	}
	return nil, fmt.Errorf("ibus: no answer to %s among %d messages", member, maxSkipped)
}

func callError(m *dbus.Message) error {
	e := &dbus.CallError{Name: m.ErrorName}
	if strings.HasPrefix(m.Sig, "s") {
		e.Message = m.Decoder().Str()
	}
	return e
}

func closeFiles(m *dbus.Message) {
	for _, f := range m.Files {
		if f != nil {
			f.Close()
		}
	}
}

// Path returns the input context's object path.
func (c *Client) Path() string { return c.path }

// Owner returns the sender of CreateInputContext's reply, which on the
// session bus is the daemon's unique name.
func (c *Client) Owner() string { return c.owner }

// ProcessKey offers a key: keyval is the X keysym, keycode the evdev
// code (X keycode minus 8), state the X modifier bits, with ReleaseMask
// for a release. The Reply's Handled says whether the daemon took it.
func (c *Client) ProcessKey(keyval, keycode, state uint32) (Token, error) {
	return c.call("ProcessKeyEvent", "uuu", keyval, keycode, state)
}

// FocusIn gives the context the focus.
func (c *Client) FocusIn() (Token, error) { return c.call("FocusIn", "") }

// FocusOut takes the focus away. The daemon may commit or clear the
// composition before it answers.
func (c *Client) FocusOut() (Token, error) { return c.call("FocusOut", "") }

// Reset ends the composition. The daemon may commit it first.
func (c *Client) Reset() (Token, error) { return c.call("Reset", "") }

// SetCursorLocation tells the daemon where the caret is, in root
// window pixels, for its candidate window. Calls are coalesced: while
// one is still waiting to be sent, a later one replaces its rectangle
// and returns its Token, so any number of calls in a row (a window
// dragged while the app was busy) cannot fill the queue.
func (c *Client) SetCursorLocation(x, y, w, h int32) (Token, error) {
	c.mu.Lock()
	if c.err == nil && c.cursor.queued {
		c.cursor.x, c.cursor.y, c.cursor.w, c.cursor.h = x, y, w, h
		tok := c.cursor.tok
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()
	return c.callOut(outCall{member: "SetCursorLocation", sig: "iiii", cursor: true}, func(tok Token) {
		c.cursor.queued, c.cursor.tok = true, tok
		c.cursor.x, c.cursor.y, c.cursor.w, c.cursor.h = x, y, w, h
	})
}

// SetCapabilities replaces the capability bits.
func (c *Client) SetCapabilities(caps uint32) (Token, error) {
	return c.call("SetCapabilities", "u", caps)
}

// Events appends the events waiting, oldest first, to dst and returns
// it; the inbox is then empty.
func (c *Client) Events(dst []Event) []Event {
	c.mu.Lock()
	dst = append(dst, c.inbox...)
	clear(c.inbox)
	c.inbox = c.inbox[:0]
	c.mu.Unlock()
	return dst
}

// Err returns why the connection ended, or nil while it is up.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Done is closed when the connection ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close ends the connection and waits for the Client's goroutines. The
// daemon drops the input context with the connection. No Closed event is
// added. Close returns nil; later calls do nothing more.
func (c *Client) Close() error {
	c.fail(ErrClosed)
	c.wg.Wait()
	return nil
}

func (c *Client) call(member, sig string, args ...any) (Token, error) {
	return c.callOut(outCall{member: member, sig: sig, args: args}, nil)
}

// callOut queues oc with a new Token. queued, if set, runs under c.mu
// once oc is in the queue.
func (c *Client) callOut(oc outCall, queued func(Token)) (Token, error) {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return 0, err
	}
	if len(c.pending) >= maxPending {
		c.mu.Unlock()
		c.fail(ErrOverflow)
		return 0, ErrOverflow
	}
	c.next++
	tok := c.next
	oc.token = tok
	select {
	case c.out <- oc:
	default:
		c.mu.Unlock()
		c.fail(ErrOverflow)
		return 0, ErrOverflow
	}
	if queued != nil {
		queued(tok)
	}
	c.pending[tok] = pendingCall{oc.member, time.Now()}
	if !c.armed {
		c.armed = true
		c.timer.Reset(c.timeout)
	}
	c.mu.Unlock()
	return tok, nil
}

// fail ends the connection with err, once.
func (c *Client) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	if err != ErrClosed {
		c.inbox = append(c.inbox, Event{Kind: Closed, Err: err})
	}
	close(c.done)
	c.timer.Stop()
	c.cond.Broadcast()
	c.mu.Unlock()
	c.conn.Close()
	if err != ErrClosed && c.wake != nil {
		c.wake()
	}
}

// checkTimeouts runs on the timer: it ends the connection if the oldest
// unanswered call is past the limit, else waits for that call.
func (c *Client) checkTimeouts() {
	c.mu.Lock()
	c.armed = false
	if c.err != nil || len(c.pending) == 0 {
		c.mu.Unlock()
		return
	}
	var oldest time.Time
	for _, p := range c.pending {
		if oldest.IsZero() || p.made.Before(oldest) {
			oldest = p.made
		}
	}
	left := c.timeout - time.Since(oldest)
	if left <= 0 {
		c.mu.Unlock()
		c.fail(ErrTimeout)
		return
	}
	c.armed = true
	c.timer.Reset(left)
	c.mu.Unlock()
}

// push adds ev to the inbox.
func (c *Client) push(ev Event) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	if len(c.inbox) >= maxInbox {
		c.mu.Unlock()
		c.fail(ErrOverflow)
		return
	}
	first := len(c.inbox) == 0
	c.inbox = append(c.inbox, ev)
	c.mu.Unlock()
	if first && c.wake != nil {
		c.wake()
	}
}

// testAfterSend, if set by a test, runs in the writer between a send and
// noting its serial: the window in which match must wait.
var testAfterSend func()

// write is the only goroutine that sends on conn once the Client runs,
// so a daemon that stops reading blocks it and nobody else.
func (c *Client) write() {
	defer c.wg.Done()
	for {
		select {
		case <-c.done:
			return
		case oc := <-c.out:
			c.mu.Lock()
			if c.err != nil {
				c.mu.Unlock()
				return
			}
			if oc.answer != nil {
				c.mu.Unlock()
				if err := c.conn.ReplyError(oc.answer, unknownMethod); err != nil {
					c.fail(fmt.Errorf("ibus: send: %w", err))
					return
				}
				continue
			}
			if oc.cursor {
				cur := &c.cursor
				oc.args = []any{cur.x, cur.y, cur.w, cur.h}
				cur.queued = false
			}
			c.writing = true
			c.mu.Unlock()
			serial, err := c.conn.CallValues(c.dest, c.path, contextIface, oc.member, oc.sig, false, oc.args...)
			if testAfterSend != nil {
				testAfterSend()
			}
			c.mu.Lock()
			c.writing = false
			c.writes++
			if err == nil {
				c.serials[serial] = oc.token
			}
			c.cond.Broadcast()
			c.mu.Unlock()
			if err != nil {
				c.fail(fmt.Errorf("ibus: send %s: %w", oc.member, err))
				return
			}
		}
	}
}

// read is the only goroutine that reads conn. Replies and signals go
// into the one inbox in the order they were read.
func (c *Client) read() {
	defer c.wg.Done()
	for {
		m, err := c.conn.Read()
		if err != nil {
			var tl *dbus.TooLargeError
			if errors.As(err, &tl) {
				if h := tl.Header; h != nil && (h.Type == dbus.MethodReturn || h.Type == dbus.Error) {
					c.reply(h, err)
				}
				continue
			}
			c.fail(fmt.Errorf("ibus: connection lost: %w", err))
			return
		}
		closeFiles(m)
		if c.trace != nil {
			c.trace(m)
		}
		switch m.Type {
		case dbus.MethodReturn, dbus.Error:
			c.reply(m, nil)
		case dbus.Signal:
			c.signal(m)
		case dbus.MethodCall:
			c.answerCall(m)
		}
	}
}

// match returns the call a reply answers, or 0. A reply can be read
// before the writer has noted its call's serial (the write returned, the
// writer not yet scheduled), so while a send is in progress match waits
// for it to end before giving up.
func (c *Client) match(serial uint32) (Token, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var until uint64
	for {
		if tok, ok := c.serials[serial]; ok {
			delete(c.serials, serial)
			p, ok := c.pending[tok]
			if !ok {
				return 0, ""
			}
			delete(c.pending, tok)
			return tok, p.method
		}
		if c.err != nil || !c.writing || (until != 0 && c.writes >= until) {
			return 0, ""
		}
		if until == 0 {
			until = c.writes + 1
		}
		c.cond.Wait()
	}
}

// unknownMethod is the error a method call to the client is answered
// with: it exports nothing.
const unknownMethod = "org.freedesktop.DBus.Error.UnknownMethod"

// answerCall answers a method call from another connection (a Ping to
// the client's unique name on the session bus) with UnknownMethod, so
// its caller does not wait out its whole timeout (#47 comment 6532 N1).
// The answer goes through the writer; with the queue full it is not
// sent, which costs the caller only its wait.
func (c *Client) answerCall(m *dbus.Message) {
	if m.Flags&dbus.FlagNoReply != 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	select {
	case c.out <- outCall{answer: m}:
	default:
	}
}

// goneErrors are the error answers that mean the daemon, or the input
// context, is no longer there. Any of them ends the connection with
// ErrGone, whatever the bus: on a dbus-daemon the client does not
// recognise as the session bus it would otherwise never learn that the
// daemon left (#47 comment 6532 S5).
var goneErrors = map[string]bool{
	"org.freedesktop.DBus.Error.ServiceUnknown": true,
	"org.freedesktop.DBus.Error.NameHasNoOwner": true,
	"org.freedesktop.DBus.Error.UnknownObject":  true,
}

func (c *Client) reply(m *dbus.Message, tooLarge error) {
	tok, method := c.match(m.ReplySerial)
	if tok == 0 {
		return
	}
	if tooLarge == nil && m.Type == dbus.Error && goneErrors[m.ErrorName] {
		c.fail(ErrGone)
		return
	}
	ev := Event{Kind: Reply, Token: tok, Method: method}
	switch {
	case tooLarge != nil:
		ev.Err = tooLarge
	case m.Type == dbus.Error:
		ev.Err = callError(m)
	case method == "ProcessKeyEvent":
		if m.Sig != "b" {
			ev.Err = fmt.Errorf("ibus: ProcessKeyEvent answered %q", m.Sig)
			break
		}
		vs, err := m.Values()
		if err != nil {
			ev.Err = err
			break
		}
		ev.Handled, _ = vs[0].(bool)
	}
	c.push(ev)
}

func (c *Client) signal(m *dbus.Message) {
	if m.Sender == busName && m.Iface == busName && m.Member == "NameOwnerChanged" {
		if !c.session || m.Sig != "sss" {
			return
		}
		vs, err := m.Values()
		if err == nil && vs[0] == c.dest && (c.owner == "" || vs[1] == c.owner) {
			c.fail(ErrGone)
		}
		return
	}
	if m.Path != c.path || m.Iface != contextIface {
		return
	}
	if c.owner != "" && m.Sender != c.owner {
		return
	}
	switch m.Member {
	case "CommitText":
		if m.Sig != "v" {
			return
		}
		vs, err := m.Values()
		if err != nil {
			return
		}
		if s, ok := decodeText(vs[0]); ok {
			c.push(Event{Kind: Commit, Text: s})
		}
	case "UpdatePreeditText":
		if m.Sig != "vub" {
			return
		}
		vs, err := m.Values()
		if err != nil {
			return
		}
		s, ok := decodeText(vs[0])
		if !ok {
			return
		}
		cur, _ := vs[1].(uint32)
		vis, _ := vs[2].(bool)
		c.push(Event{Kind: Preedit, Text: s, Cursor: charsToBytes(s, cur), Visible: vis})
	case "HidePreeditText":
		c.push(Event{Kind: HidePreedit})
	case "ShowPreeditText":
		c.push(Event{Kind: ShowPreedit})
	case "ForwardKeyEvent":
		if m.Sig != "uuu" {
			return
		}
		vs, err := m.Values()
		if err != nil {
			return
		}
		kv, _ := vs[0].(uint32)
		kc, _ := vs[1].(uint32)
		st, _ := vs[2].(uint32)
		c.push(Event{Kind: Forward, Keyval: kv, Keycode: kc, State: st})
	}
}
