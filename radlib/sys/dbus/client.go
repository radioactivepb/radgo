package dbus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/internal/dbusreply"
)

// SystemBusAddress returns where the system bus listens.
func SystemBusAddress() (network, addr string, err error) {
	a := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS")
	if a == "" {
		return "unix", "/var/run/dbus/system_bus_socket", nil
	}
	return ParseAddress(a)
}

// DialSystem connects to the system bus and says Hello.
func DialSystem() (*Conn, error) {
	network, addr, err := SystemBusAddress()
	if err != nil {
		return nil, err
	}
	return DialAddr(network, addr)
}

// ReplyErrorMessage answers the method call m with the error name and a
// human-readable message.
func (c *Conn) ReplyErrorMessage(m *Message, name, msg string) error {
	_, err := c.send(Error, 1, func(field func(byte, string, any)) {
		field(4, "s", name)
		field(5, "u", m.Serial)
		if m.Sender != "" {
			field(6, "s", m.Sender)
		}
	}, "s", func(b *Msg) { b.Str(msg) })
	return err
}

// Errors returned by Client.
var (
	// ErrClosed is returned by calls on a closed or failed Client.
	ErrClosed = errors.New("dbus: connection closed")
)

// Standard error names. They are strings, not Go errors: compare them
// with CallError.Name, or pass one to Conn.ReplyErrorMessage.
const (
	ErrNameUnknownMethod    = "org.freedesktop.DBus.Error.UnknownMethod"
	ErrNameUnknownObject    = "org.freedesktop.DBus.Error.UnknownObject"
	ErrNameUnknownInterface = "org.freedesktop.DBus.Error.UnknownInterface"
	ErrNameUnknownProperty  = "org.freedesktop.DBus.Error.UnknownProperty"
	ErrNameInvalidArgs      = "org.freedesktop.DBus.Error.InvalidArgs"
	ErrNamePropertyReadOnly = "org.freedesktop.DBus.Error.PropertyReadOnly"
	ErrNameFailed           = "org.freedesktop.DBus.Error.Failed"
	ErrNameServiceUnknown   = "org.freedesktop.DBus.Error.ServiceUnknown"
	ErrNameNameHasNoOwner   = "org.freedesktop.DBus.Error.NameHasNoOwner"
	ErrNameLimitsExceeded   = "org.freedesktop.DBus.Error.LimitsExceeded"
)

// CallError is an error reply to a method call, or an error a method
// handler returns to send a named error.
type CallError struct{ Name, Message string }

// Error returns the error message.
func (e *CallError) Error() string {
	if e.Message == "" {
		return "dbus: " + e.Name
	}
	return "dbus: " + e.Name + ": " + e.Message
}

// NoService reports whether err says the destination doesn't exist or
// doesn't implement what was called: no owner for the name, no such
// object, interface or method.
func NoService(err error) bool {
	var ce *CallError
	if !errors.As(err, &ce) {
		return false
	}
	switch ce.Name {
	case ErrNameServiceUnknown, ErrNameNameHasNoOwner, ErrNameUnknownMethod,
		ErrNameUnknownObject, ErrNameUnknownInterface:
		return true
	}
	return false
}

// Match selects signals for Client.Subscribe. Empty fields match
// anything. Sender may be a unique or well-known name; the Client
// follows the well-known name's owner.
type Match struct {
	Sender, Path, PathNamespace, Iface, Member string
	// Arg0 matches the first argument when it is a string.
	Arg0 string
}

func (m Match) rule() string {
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"='"+strings.ReplaceAll(v, "'", `'\''`)+"'")
		}
	}
	parts = append(parts, "type='signal'")
	add("sender", m.Sender)
	add("path", m.Path)
	add("path_namespace", m.PathNamespace)
	add("interface", m.Iface)
	add("member", m.Member)
	add("arg0", m.Arg0)
	return strings.Join(parts, ",")
}

// Method handles a call of an exported method. It gets the call's
// arguments (decoded with the call's own signature) and returns its
// results, which must match the method's Out signature. An error that is
// a *CallError is sent with its name; any other error becomes
// org.freedesktop.DBus.Error.Failed. Files among the results (type h)
// are closed once the reply is sent; files among the arguments belong
// to the handler (descriptors that came with the call but that no
// argument refers to are closed before it runs, as are those of a reply
// Call returns). The Client closes the files of any message it hands to
// no one: a call no handler takes, a reply nobody waits for, a signal no
// subscription matches.
type Method struct {
	In, Out string // signatures, for introspection and argument checks
	Call    func(m *Message, args []any) ([]any, error)
}

// Prop is an exported property. Get is required; Set nil makes the
// property read-only.
type Prop struct {
	Sig string
	Get func() any
	Set func(v any) error
}

// Interface is an exported D-Bus interface.
type Interface struct {
	Methods map[string]Method
	Props   map[string]Prop
	// Signals maps signal names to their signatures, for introspection.
	Signals map[string]string
}

// Client is a D-Bus connection with a reader goroutine that matches
// replies to calls, delivers signals to subscribers and serves calls on
// exported objects. It serves calls from any number of goroutines.
// Signal and method handlers run one at a time, in order, on a goroutine
// of their own, and may make calls. While 64 MiB of messages wait for
// slow handlers, further calls get a LimitsExceeded error and further
// signals are dropped. A message over the Conn's MaxMessage (1 MiB by
// default) is skipped: a call it answers fails with an error wrapping
// ErrTooLarge, and a method call is answered with a LimitsExceeded
// error.
type Client struct {
	conn *Conn

	mu      sync.Mutex
	replies map[uint32]*pending
	subs    map[int]*subscription
	nextSub int
	objects map[string]map[string]*Interface // path -> interface name -> interface
	owners  map[string]string                // well-known name -> unique owner, for followed names
	follow  map[string]int                   // well-known name -> subscriptions using it
	err     error

	qmu    sync.Mutex
	qcond  *sync.Cond
	queue  []queued
	qbytes int // cost of what is queued, against maxQueued
	qdone  bool
	done   chan struct{}
	closed chan struct{}
	once   sync.Once
	// closeErr is Conn.Close's result, set inside once.
	closeErr error
}

// pending is a call waiting for its reply.
type pending struct {
	ch   chan *Message
	dest string
	// owner is the unique owner of dest when the call was sent, if dest
	// is a followed well-known name whose owner was known.
	owner string
	// sender, if not nil, gets the reply's sender (dbusreply).
	sender *string
}

// from reports whether a reply from sender may answer p; c.mu is held.
// The bus lets any connection send a method return with any reply
// serial, so a reply to a call to a unique name must come from that
// name, and one to the bus from the bus. The bus itself may answer any
// call with an error, such as NoReply or ServiceUnknown. A well-known
// name that a subscription follows has a known owner: the reply must
// come from the owner when the call was sent or the owner now (the name
// may be handed over meanwhile, and NameOwnerChanged arrives before the
// new owner can answer). For other well-known names the owner is not
// known when the reply arrives (the name may be activated by the call),
// so any sender is taken.
func (c *Client) from(p *pending, sender string) bool {
	const bus = "org.freedesktop.DBus"
	switch {
	case p.dest == bus:
		return sender == bus
	case strings.HasPrefix(p.dest, ":"):
		return sender == p.dest || sender == bus
	case sender == bus:
		return true
	}
	if owner, followed := c.owners[p.dest]; followed {
		return sender == owner || (p.owner != "" && sender == p.owner)
	}
	return p.owner == "" || sender == p.owner
}

type subscription struct {
	m    Match
	f    func(*Message)
	rule string
}

// SessionClient connects to the session bus. Connecting is bounded by 2
// seconds; use SessionClientContext to choose the bound or to cancel.
func SessionClient() (*Client, error) {
	return SessionClientContext(context.Background())
}

// SessionClientContext connects to the session bus. ctx bounds only the
// connect and handshake, as for DialContext.
func SessionClientContext(ctx context.Context) (*Client, error) {
	network, addr, err := SessionBusAddress()
	if err != nil {
		return nil, err
	}
	c, err := DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return NewClient(c), nil
}

// SystemClient connects to the system bus. Connecting is bounded by 2
// seconds; use SystemClientContext to choose the bound or to cancel.
func SystemClient() (*Client, error) {
	return SystemClientContext(context.Background())
}

// SystemClientContext connects to the system bus. ctx bounds only the
// connect and handshake, as for DialContext.
func SystemClientContext(ctx context.Context) (*Client, error) {
	network, addr, err := SystemBusAddress()
	if err != nil {
		return nil, err
	}
	c, err := DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return NewClient(c), nil
}

// NewClient takes over conn: from now on only the Client reads it.
func NewClient(conn *Conn) *Client {
	c := &Client{
		conn:    conn,
		replies: map[uint32]*pending{},
		subs:    map[int]*subscription{},
		objects: map[string]map[string]*Interface{},
		owners:  map[string]string{},
		follow:  map[string]int{},
		done:    make(chan struct{}),
		closed:  make(chan struct{}),
	}
	c.qcond = sync.NewCond(&c.qmu)
	go c.read()
	go c.dispatch()
	return c
}

// Name returns the connection's unique bus name.
func (c *Client) Name() string { return c.conn.Name }

// Conn returns the underlying connection, for sending with Msg-built
// bodies. Do not read from it.
func (c *Client) Conn() *Conn { return c.conn }

// Done is closed when the connection ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close closes the connection; calls in progress return ErrClosed. It
// waits for the reader to stop, then returns the error from closing the
// connection (Conn.Close), nil if it closed cleanly. The connection is
// closed only once: later calls wait the same way and return the same
// result.
func (c *Client) Close() error {
	c.once.Do(func() {
		close(c.closed)
		c.closeErr = c.conn.Close()
	})
	<-c.done
	return c.closeErr
}

func (c *Client) read() {
	defer close(c.done)
	for {
		m, err := c.conn.Read()
		var tooLarge *TooLargeError
		if errors.As(err, &tooLarge) {
			c.skipped(tooLarge)
			continue
		}
		if err != nil {
			c.mu.Lock()
			c.err = ErrClosed
			for s, p := range c.replies {
				close(p.ch)
				delete(c.replies, s)
			}
			c.mu.Unlock()
			return
		}
		switch m.Type {
		case MethodReturn, Error:
			if p := c.takeReply(m); p != nil {
				p.ch <- m
			} else {
				m.closeFiles() // a late or unasked-for reply
			}
		case Signal:
			c.signal(m)
		case MethodCall:
			if !c.enqueue(m, func() { c.serve(m) }) {
				m.closeFiles()
				if m.Flags&FlagNoReply == 0 {
					c.conn.ReplyErrorMessage(m, ErrNameLimitsExceeded, "too many calls waiting")
				}
			}
		default:
			m.closeFiles()
		}
	}
}

// takeReply returns, and forgets, the call that m answers, or nil if m
// answers none.
func (c *Client) takeReply(m *Message) *pending {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.replies[m.ReplySerial]
	if p == nil || !c.from(p, m.Sender) {
		return nil
	}
	delete(c.replies, m.ReplySerial)
	if p.sender != nil {
		*p.sender = m.Sender // before the send on p.ch, which publishes it
	}
	return p
}

// skipped handles a message Read dropped for its size: the call it
// answers fails with e, and a method call that wants a reply gets a
// LimitsExceeded error. A signal is dropped.
func (c *Client) skipped(e *TooLargeError) {
	if !e.fields {
		return // nothing says whom it is from or what it answers
	}
	m := e.Header
	switch m.Type {
	case MethodReturn, Error:
		if p := c.takeReply(m); p != nil {
			p.ch <- &Message{Type: Error, err: e}
		}
	case MethodCall:
		if m.Flags&FlagNoReply == 0 {
			c.conn.ReplyErrorMessage(m, ErrNameLimitsExceeded, "message too large")
		}
	}
}

// queued is work for the dispatch goroutine, with what it holds.
type queued struct {
	f    func()
	cost int
}

// maxQueued bounds the bytes of messages waiting for the dispatch
// goroutine. Past it, calls are answered with LimitsExceeded and signals
// dropped, as a bus drops a connection that does not keep up.
var maxQueued = 64 << 20

// enqueue hands f, which handles m, to the dispatch goroutine, or
// reports false if too much is waiting. The reader never waits for a
// handler (which may itself be waiting for a reply the reader must
// deliver).
func (c *Client) enqueue(m *Message, f func()) bool {
	cost := len(m.Body) + 512
	c.qmu.Lock()
	if c.qbytes+cost > maxQueued {
		c.qmu.Unlock()
		return false
	}
	c.qbytes += cost
	c.queue = append(c.queue, queued{f, cost})
	c.qmu.Unlock()
	c.qcond.Signal()
	return true
}

func (c *Client) dispatch() {
	go func() {
		<-c.done
		c.qmu.Lock()
		c.qdone = true
		c.qmu.Unlock()
		c.qcond.Signal()
	}()
	for {
		c.qmu.Lock()
		for len(c.queue) == 0 && !c.qdone {
			c.qcond.Wait()
		}
		if len(c.queue) == 0 {
			c.qmu.Unlock()
			return
		}
		q := c.queue[0]
		c.queue[0] = queued{}
		c.queue = c.queue[1:]
		c.qmu.Unlock()
		q.f()
		c.qmu.Lock()
		c.qbytes -= q.cost
		c.qmu.Unlock()
	}
}

func (c *Client) signal(m *Message) {
	// Track owners of followed names first, so a NameOwnerChanged that
	// hands a name to a new owner applies before that owner's signals.
	if m.Iface == "org.freedesktop.DBus" && m.Member == "NameOwnerChanged" && m.Sender == "org.freedesktop.DBus" {
		if vs, err := m.Values(); err == nil && len(vs) == 3 {
			name, _ := vs[0].(string)
			owner, _ := vs[2].(string)
			c.mu.Lock()
			if _, ok := c.follow[name]; ok {
				c.owners[name] = owner
			}
			c.mu.Unlock()
		}
	}
	var arg0 string
	var haveArg0 bool
	c.mu.Lock()
	var fs []func(*Message)
	ids := make([]int, 0, len(c.subs))
	for id := range c.subs {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		s := c.subs[id]
		if !c.matches(s.m, m) {
			continue
		}
		if s.m.Arg0 != "" {
			if !haveArg0 {
				haveArg0 = true
				if strings.HasPrefix(m.Sig, "s") || strings.HasPrefix(m.Sig, "o") {
					arg0 = m.Decoder().Str()
				}
			}
			if arg0 != s.m.Arg0 {
				continue
			}
		}
		fs = append(fs, s.f)
	}
	c.mu.Unlock()
	if len(fs) == 0 {
		m.closeFiles()
		return
	}
	if !c.enqueue(m, func() {
		for _, f := range fs {
			f(m)
		}
	}) {
		m.closeFiles()
	}
}

// matches checks m against s; c.mu is held.
func (c *Client) matches(s Match, m *Message) bool {
	if s.Sender != "" && s.Sender != m.Sender {
		if strings.HasPrefix(s.Sender, ":") || c.owners[s.Sender] != m.Sender {
			return false
		}
	}
	if s.Path != "" && s.Path != m.Path {
		return false
	}
	if s.PathNamespace != "" && s.PathNamespace != "/" && m.Path != s.PathNamespace && !strings.HasPrefix(m.Path, s.PathNamespace+"/") {
		return false
	}
	if s.Iface != "" && s.Iface != m.Iface {
		return false
	}
	if s.Member != "" && s.Member != m.Member {
		return false
	}
	return true
}

// Subscribe asks the bus for signals matching m and calls f for each,
// on the handler goroutine. The returned function cancels the
// subscription.
func (c *Client) Subscribe(ctx context.Context, m Match, f func(*Message)) (cancel func(), err error) {
	s := &subscription{m: m, f: f, rule: m.rule()}
	wellKnown := m.Sender != "" && !strings.HasPrefix(m.Sender, ":") && m.Sender != "org.freedesktop.DBus"
	if wellKnown {
		c.mu.Lock()
		c.follow[m.Sender]++
		first := c.follow[m.Sender] == 1
		c.mu.Unlock()
		if first {
			if err := c.addMatch(ctx, Match{Sender: "org.freedesktop.DBus", Iface: "org.freedesktop.DBus", Member: "NameOwnerChanged", Arg0: m.Sender}.rule()); err != nil {
				c.unfollow(m.Sender)
				return nil, err
			}
			if vs, err := c.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetNameOwner", "s", m.Sender); err == nil && len(vs) == 1 {
				owner, _ := vs[0].(string)
				c.mu.Lock()
				if c.owners[m.Sender] == "" {
					c.owners[m.Sender] = owner
				}
				c.mu.Unlock()
			}
		}
	}
	if err := c.addMatch(ctx, s.rule); err != nil {
		if wellKnown {
			c.unfollow(m.Sender)
		}
		return nil, err
	}
	c.mu.Lock()
	id := c.nextSub
	c.nextSub++
	c.subs[id] = s
	c.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			delete(c.subs, id)
			c.mu.Unlock()
			c.conn.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RemoveMatch", "s", true, s.rule)
			if wellKnown {
				c.unfollow(m.Sender)
			}
		})
	}, nil
}

func (c *Client) unfollow(name string) {
	c.mu.Lock()
	c.follow[name]--
	last := c.follow[name] <= 0
	if last {
		delete(c.follow, name)
		delete(c.owners, name)
	}
	// Sent without c.mu: Call takes c.mu while it holds the write lock.
	c.mu.Unlock()
	if last {
		c.conn.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RemoveMatch", "s", true,
			Match{Sender: "org.freedesktop.DBus", Iface: "org.freedesktop.DBus", Member: "NameOwnerChanged", Arg0: name}.rule())
	}
}

func (c *Client) addMatch(ctx context.Context, rule string) error {
	_, err := c.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", rule)
	return err
}

// Call calls a method and waits for its reply's values. An error reply
// is returned as a *CallError.
//
// A reply is taken only from the connection called (or an error from the
// bus) when dest is a unique name (":1.42") or the bus itself, or a
// well-known name a subscription's Match.Sender follows (from its owner).
// The bus does not say who owns other well-known names, so a reply to a
// call to one is taken from any connection; when it matters that the
// answer comes from the name's owner, subscribe with the name as Sender,
// or call the unique name GetNameOwner returns.
func (c *Client) Call(ctx context.Context, dest, path, iface, member, sig string, args ...any) ([]any, error) {
	body, err := encodeBody(sig, args)
	if err != nil {
		return nil, err
	}
	ch := make(chan *Message, 1)
	// Register once the serial is known and before the message is
	// written, so the reply can't arrive before its channel exists. c.mu
	// is not held across the write: a bus that stops reading would stall
	// the reader, which takes it for every reply and signal.
	serial, err := c.conn.call(dest, path, iface, member, sig, body, false, func(serial uint32) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.err != nil {
			return c.err
		}
		c.replies[serial] = &pending{ch: ch, dest: dest, owner: c.owners[dest], sender: dbusreply.Sender(ctx)}
		return nil
	})
	if err != nil {
		if serial != 0 {
			c.mu.Lock()
			delete(c.replies, serial)
			c.mu.Unlock()
		}
		return nil, err
	}
	return c.await(ctx, serial, ch)
}

// await waits for the reply to the call serial on ch.
func (c *Client) await(ctx context.Context, serial uint32, ch chan *Message) ([]any, error) {
	select {
	case m, ok := <-ch:
		return replyValues(m, ok)
	case <-ctx.Done():
		c.mu.Lock()
		_, waiting := c.replies[serial]
		delete(c.replies, serial)
		c.mu.Unlock()
		if waiting {
			return nil, ctx.Err()
		}
		// The reader took the reply (or the connection ended) before the
		// call was given up: the reply is in ch, or ch is closed. Taking
		// it keeps a completed call from reporting ctx.Err and dropping
		// the reply's files.
		m, ok := <-ch
		return replyValues(m, ok)
	}
}

// replyValues turns a reply into Call's results.
func replyValues(m *Message, ok bool) ([]any, error) {
	if !ok {
		return nil, ErrClosed
	}
	if m.err != nil {
		return nil, m.err
	}
	if m.Type == Error {
		m.closeFiles()
		e := &CallError{Name: m.ErrorName}
		if strings.HasPrefix(m.Sig, "s") {
			e.Message = m.Decoder().Str()
		}
		return nil, e
	}
	vs, err := m.Values()
	if err != nil {
		m.closeFiles()
		return nil, err
	}
	m.closeUnreferenced(vs)
	return vs, nil
}

// CallNoReply sends a method call that wants no reply.
func (c *Client) CallNoReply(dest, path, iface, member, sig string, args ...any) error {
	_, err := c.conn.CallValues(dest, path, iface, member, sig, true, args...)
	return err
}

// Emit sends a signal.
func (c *Client) Emit(path, iface, member, sig string, args ...any) error {
	return c.conn.EmitValues(path, iface, member, sig, args...)
}

// GetProperty reads a property through org.freedesktop.DBus.Properties.
func (c *Client) GetProperty(ctx context.Context, dest, path, iface, prop string) (any, error) {
	vs, err := c.Call(ctx, dest, path, "org.freedesktop.DBus.Properties", "Get", "ss", iface, prop)
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, errors.New("dbus: bad Get reply")
	}
	return vs[0], nil
}

// GetAllProperties reads all of an interface's properties.
func (c *Client) GetAllProperties(ctx context.Context, dest, path, iface string) (map[string]any, error) {
	vs, err := c.Call(ctx, dest, path, "org.freedesktop.DBus.Properties", "GetAll", "s", iface)
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, errors.New("dbus: bad GetAll reply")
	}
	m, _ := vs[0].(map[string]any)
	return m, nil
}

// SetProperty writes a property. v is sent as a variant: wrap it in a
// Variant when its Go type doesn't imply the property's D-Bus type.
func (c *Client) SetProperty(ctx context.Context, dest, path, iface, prop string, v any) error {
	_, err := c.Call(ctx, dest, path, "org.freedesktop.DBus.Properties", "Set", "ssv", iface, prop, v)
	return err
}

// RequestName flags and replies.
const (
	NameFlagAllowReplacement = 1
	NameFlagReplaceExisting  = 2
	NameFlagDoNotQueue       = 4

	NameReplyPrimaryOwner = 1
	NameReplyInQueue      = 2
	NameReplyExists       = 3
	NameReplyAlreadyOwner = 4
)

// RequestName asks the bus for a well-known name and returns the bus's
// answer (NameReply...).
func (c *Client) RequestName(ctx context.Context, name string, flags uint32) (uint32, error) {
	vs, err := c.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", name, flags)
	if err != nil {
		return 0, err
	}
	if len(vs) != 1 {
		return 0, errors.New("dbus: bad RequestName reply")
	}
	r, ok := vs[0].(uint32)
	if !ok {
		return 0, errors.New("dbus: bad RequestName reply")
	}
	return r, nil
}

// ReleaseName gives up a well-known name.
func (c *Client) ReleaseName(ctx context.Context, name string) error {
	_, err := c.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "ReleaseName", "s", name)
	return err
}

// NameHasOwner reports whether a name has an owner on the bus.
func (c *Client) NameHasOwner(ctx context.Context, name string) (bool, error) {
	vs, err := c.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "NameHasOwner", "s", name)
	if err != nil {
		return false, err
	}
	if len(vs) != 1 {
		return false, errors.New("dbus: bad NameHasOwner reply")
	}
	b, ok := vs[0].(bool)
	if !ok {
		return false, errors.New("dbus: bad NameHasOwner reply")
	}
	return b, nil
}

// Export serves iface under the interface name at path. Exporting nil
// removes it. Every exported path also answers
// org.freedesktop.DBus.Properties, Introspectable and Peer, and
// introspecting a parent path lists its exported children.
func (c *Client) Export(path, name string, iface *Interface) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if iface == nil {
		delete(c.objects[path], name)
		if len(c.objects[path]) == 0 {
			delete(c.objects, path)
		}
		return
	}
	if c.objects[path] == nil {
		c.objects[path] = map[string]*Interface{}
	}
	c.objects[path][name] = iface
}

// EmitPropertiesChanged sends org.freedesktop.DBus.Properties
// PropertiesChanged for the exported interface at path.
func (c *Client) EmitPropertiesChanged(path, iface string, changed map[string]any, invalidated []string) error {
	c.mu.Lock()
	in := c.objects[path][iface]
	c.mu.Unlock()
	vals := map[string]any{}
	for k, v := range changed {
		if in != nil {
			if p, ok := in.Props[k]; ok {
				v = Variant{p.Sig, v}
			}
		}
		vals[k] = v
	}
	if invalidated == nil {
		invalidated = []string{}
	}
	return c.Emit(path, "org.freedesktop.DBus.Properties", "PropertiesChanged", "sa{sv}as", iface, vals, invalidated)
}

// serve answers a method call on an exported object.
func (c *Client) serve(m *Message) {
	c.mu.Lock()
	// Copy the path's interfaces: Export may change the map while the
	// call is served.
	var ifaces map[string]*Interface
	if objs := c.objects[m.Path]; objs != nil {
		ifaces = make(map[string]*Interface, len(objs))
		for k, v := range objs {
			ifaces[k] = v
		}
	}
	var in *Interface
	if ifaces != nil {
		in = ifaces[m.Iface]
	}
	children := c.childrenOf(m.Path)
	c.mu.Unlock()

	fail := func(name, msg string) {
		if m.Flags&FlagNoReply == 0 {
			c.conn.ReplyErrorMessage(m, name, msg)
		}
	}
	// Files that came with the call belong to the handler once it is
	// called; on every other path they are closed here.
	handed := false
	defer func() {
		if !handed {
			m.closeFiles()
		}
	}()
	args, err := m.Values()
	if err != nil {
		fail(ErrNameInvalidArgs, err.Error())
		return
	}
	m.closeUnreferenced(args) // the handler gets only the files in args
	switch m.Iface {
	case "org.freedesktop.DBus.Peer":
		switch m.Member {
		case "Ping":
			c.conn.ReplyValues(m, "")
		case "GetMachineId":
			id, _ := os.ReadFile("/etc/machine-id")
			c.conn.ReplyValues(m, "s", strings.TrimSpace(string(id)))
		default:
			fail(ErrNameUnknownMethod, m.Member)
		}
		return
	case "org.freedesktop.DBus.Introspectable":
		if m.Member != "Introspect" {
			fail(ErrNameUnknownMethod, m.Member)
			return
		}
		if ifaces == nil && len(children) == 0 {
			fail(ErrNameUnknownObject, m.Path)
			return
		}
		c.conn.ReplyValues(m, "s", introspect(ifaces, children))
		return
	case "org.freedesktop.DBus.Properties":
		if ifaces == nil {
			fail(ErrNameUnknownObject, m.Path)
			return
		}
		handed = c.serveProps(m, ifaces, args)
		return
	}
	if ifaces == nil {
		fail(ErrNameUnknownObject, m.Path)
		return
	}
	if in == nil && m.Iface == "" {
		// No interface given: any interface with the method will do.
		names := make([]string, 0, len(ifaces))
		for n := range ifaces {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if _, ok := ifaces[n].Methods[m.Member]; ok {
				in = ifaces[n]
				break
			}
		}
	}
	if in == nil {
		fail(ErrNameUnknownInterface, m.Iface)
		return
	}
	meth, ok := in.Methods[m.Member]
	if !ok {
		fail(ErrNameUnknownMethod, m.Member)
		return
	}
	if meth.In != m.Sig {
		fail(ErrNameInvalidArgs, fmt.Sprintf("%s takes %q, got %q", m.Member, meth.In, m.Sig))
		return
	}
	handed = true
	out, err := meth.Call(m, args)
	if err != nil {
		var ce *CallError
		if errors.As(err, &ce) {
			fail(ce.Name, ce.Message)
		} else {
			fail(ErrNameFailed, err.Error())
		}
		return
	}
	defer closeFiles(out)
	if m.Flags&FlagNoReply != 0 {
		return
	}
	if err := c.conn.ReplyValues(m, meth.Out, out...); err != nil {
		fail(ErrNameFailed, err.Error())
	}
}

// serveProps answers a Properties call and reports whether it handed
// the call's arguments to a Set function.
func (c *Client) serveProps(m *Message, ifaces map[string]*Interface, args []any) (handed bool) {
	fail := func(name, msg string) { c.conn.ReplyErrorMessage(m, name, msg) }
	name := ""
	if len(args) > 0 {
		name, _ = args[0].(string)
	}
	in := ifaces[name]
	if in == nil {
		fail(ErrNameUnknownInterface, name)
		return
	}
	switch m.Member {
	case "Get":
		if m.Sig != "ss" {
			fail(ErrNameInvalidArgs, m.Sig)
			return
		}
		pn, _ := args[1].(string)
		p, ok := in.Props[pn]
		if !ok {
			fail(ErrNameUnknownProperty, pn)
			return
		}
		if err := c.conn.ReplyValues(m, "v", Variant{p.Sig, p.Get()}); err != nil {
			fail(ErrNameFailed, err.Error())
		}
	case "GetAll":
		if m.Sig != "s" {
			fail(ErrNameInvalidArgs, m.Sig)
			return
		}
		all := map[string]any{}
		for pn, p := range in.Props {
			all[pn] = Variant{p.Sig, p.Get()}
		}
		if err := c.conn.ReplyValues(m, "a{sv}", all); err != nil {
			fail(ErrNameFailed, err.Error())
		}
	case "Set":
		if m.Sig != "ssv" {
			fail(ErrNameInvalidArgs, m.Sig)
			return
		}
		pn, _ := args[1].(string)
		p, ok := in.Props[pn]
		if !ok {
			fail(ErrNameUnknownProperty, pn)
			return
		}
		if p.Set == nil {
			fail(ErrNamePropertyReadOnly, pn)
			return
		}
		handed = true
		if err := p.Set(args[2]); err != nil {
			var ce *CallError
			if errors.As(err, &ce) {
				fail(ce.Name, ce.Message)
			} else {
				fail(ErrNameInvalidArgs, err.Error())
			}
			return
		}
		c.conn.ReplyValues(m, "")
	default:
		fail(ErrNameUnknownMethod, m.Member)
	}
	return handed
}

// childrenOf lists the next path element of exported paths below path;
// c.mu is held.
func (c *Client) childrenOf(path string) []string {
	prefix := path + "/"
	if path == "/" {
		prefix = "/"
	}
	seen := map[string]bool{}
	for p := range c.objects {
		if p != path && strings.HasPrefix(p, prefix) {
			rest := p[len(prefix):]
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				rest = rest[:i]
			}
			seen[rest] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func introspect(ifaces map[string]*Interface, children []string) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE node PUBLIC "-//freedesktop//DTD D-BUS Object Introspection 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/introspect.dtd">` + "\n<node>\n")
	if ifaces != nil {
		b.WriteString(`  <interface name="org.freedesktop.DBus.Introspectable"><method name="Introspect"><arg name="xml" type="s" direction="out"/></method></interface>` + "\n")
		b.WriteString(`  <interface name="org.freedesktop.DBus.Peer"><method name="Ping"/><method name="GetMachineId"><arg name="id" type="s" direction="out"/></method></interface>` + "\n")
		b.WriteString(`  <interface name="org.freedesktop.DBus.Properties">` +
			`<method name="Get"><arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="out"/></method>` +
			`<method name="GetAll"><arg type="s" direction="in"/><arg type="a{sv}" direction="out"/></method>` +
			`<method name="Set"><arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="in"/></method>` +
			`<signal name="PropertiesChanged"><arg type="s"/><arg type="a{sv}"/><arg type="as"/></signal></interface>` + "\n")
		names := make([]string, 0, len(ifaces))
		for n := range ifaces {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			in := ifaces[n]
			fmt.Fprintf(&b, "  <interface name=%q>\n", n)
			for _, mn := range sortedKeys(in.Methods) {
				meth := in.Methods[mn]
				fmt.Fprintf(&b, "    <method name=%q>", mn)
				writeArgs(&b, meth.In, "in")
				writeArgs(&b, meth.Out, "out")
				b.WriteString("</method>\n")
			}
			for _, sn := range sortedKeys(in.Signals) {
				fmt.Fprintf(&b, "    <signal name=%q>", sn)
				writeArgs(&b, in.Signals[sn], "")
				b.WriteString("</signal>\n")
			}
			for _, pn := range sortedKeys(in.Props) {
				p := in.Props[pn]
				access := "read"
				if p.Set != nil {
					access = "readwrite"
				}
				fmt.Fprintf(&b, "    <property name=%q type=%q access=%q/>\n", pn, p.Sig, access)
			}
			b.WriteString("  </interface>\n")
		}
	}
	for _, ch := range children {
		fmt.Fprintf(&b, "  <node name=%q/>\n", ch)
	}
	b.WriteString("</node>\n")
	return b.String()
}

func writeArgs(b *strings.Builder, sig, dir string) {
	types, _ := splitSig(sig)
	for _, t := range types {
		if dir != "" {
			fmt.Fprintf(b, "<arg type=%q direction=%q/>", t, dir)
		} else {
			fmt.Fprintf(b, "<arg type=%q/>", t)
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// closeFiles closes the files that came with m.
func (m *Message) closeFiles() {
	for _, f := range m.Files {
		if f != nil {
			f.Close()
		}
	}
}

// closeUnreferenced closes the files that came with m but that none of
// vs, its decoded values, refers to. Nothing else would ever close them
// before the garbage collector.
func (m *Message) closeUnreferenced(vs []any) {
	if len(m.Files) == 0 {
		return
	}
	used := map[*os.File]bool{}
	walkFiles(vs, func(f *os.File) { used[f] = true })
	for _, f := range m.Files {
		if f != nil && !used[f] {
			f.Close()
		}
	}
}

// closeFiles closes the *os.File values in vs, at any depth.
func closeFiles(vs []any) {
	walkFiles(vs, func(f *os.File) { f.Close() })
}

// walkFiles calls fn for each non-nil *os.File in vs, at any depth.
func walkFiles(vs []any, fn func(*os.File)) {
	for _, v := range vs {
		switch x := v.(type) {
		case *os.File:
			if x != nil {
				fn(x)
			}
		case []any:
			walkFiles(x, fn)
		case map[string]any:
			for _, e := range x {
				walkFiles([]any{e}, fn)
			}
		case map[any]any:
			for k, e := range x {
				walkFiles([]any{k, e}, fn)
			}
		case Variant:
			walkFiles([]any{x.Value}, fn)
		}
	}
}
