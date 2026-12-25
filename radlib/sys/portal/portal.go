//go:build unix

package portal

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	busName   = "org.freedesktop.portal.Desktop"
	objPath   = "/org/freedesktop/portal/desktop"
	ifRequest = "org.freedesktop.portal.Request"
)

// Errors.
var (
	// ErrCancelled is returned when the user dismisses a dialog.
	ErrCancelled = errors.New("portal: cancelled by the user")
	// ErrUnavailable is returned when no portal (or not the needed
	// interface) runs on the session bus.
	ErrUnavailable = errors.New("portal: not available")
	// ErrClosed is returned by calls on a closed Portal, and by calls in
	// progress when Close runs.
	ErrClosed = errors.New("portal: closed")
	// ErrFailed is returned when the portal ends a request with response
	// code 2 ("ended in some other way"), or with a code the portal
	// documentation does not define. Desktops answer that way when they
	// refuse a request, for example a screenshot the user did not
	// allow, as well as when the request fails.
	ErrFailed = errors.New("portal: request refused or failed")
)

// Error is a D-Bus error the portal answered with.
type Error struct{ Name, Message string }

// Error returns the error message.
func (e *Error) Error() string { return "portal: " + e.Name + ": " + e.Message }

// Is reports whether the error matches target, for errors.Is.
func (e *Error) Is(target error) bool {
	if target != ErrUnavailable {
		return false
	}
	switch e.Name {
	case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.UnknownMethod",
		"org.freedesktop.DBus.Error.UnknownInterface", "org.freedesktop.DBus.Error.UnknownObject",
		"org.freedesktop.DBus.Error.NameHasNoOwner":
		return true
	}
	return false
}

// Portal is a session bus connection to the desktop portal.
type Portal struct {
	bus    *dbus.Client
	prefix string // request object path prefix for this connection
	token  atomic.Uint64
	stops  []func()

	mu       sync.Mutex
	requests map[string]*pendingRequest // by request object path
	lost     map[string]bool            // unique names the portal had and gave up
	losses   int                        // how many times the portal left
	watchers map[int]func(namespace, key string, value any)
	calls    callbacks // runs watchers and the Watch functions
	nextW    int
}

// pendingRequest is a request waiting for its Response. ch gets the
// signal, or nil when the portal that was to send it is gone.
type pendingRequest struct {
	ch     chan *dbus.Message
	owner  string // the portal's unique name, once it has answered the call
	losses int    // Portal.losses when the request was made
	orphan bool   // the portal had no owner by then; fail on the next loss
}

// Open connects to the session bus and subscribes to the portal's
// signals. ctx bounds only this setup, not the Portal's later use;
// without a deadline, connecting is bounded by dbus's 2 second default.
// If the bus cannot be reached the error wraps both ErrUnavailable and
// the D-Bus error (and ctx.Err() when ctx ended), so errors.Is and
// errors.As work on either.
func Open(ctx context.Context) (*Portal, error) {
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return newPortal(ctx, bus)
}

func newPortal(ctx context.Context, bus *dbus.Client) (*Portal, error) {
	sender := strings.ReplaceAll(strings.TrimPrefix(bus.Name(), ":"), ".", "_")
	p := &Portal{
		bus:      bus,
		prefix:   objPath + "/request/" + sender + "/",
		requests: map[string]*pendingRequest{},
		lost:     map[string]bool{},
		watchers: map[int]func(string, string, any){},
	}
	// Responses to requests come as signals; ask for them before any
	// request is made, so none can be missed.
	stop, err := bus.Subscribe(ctx, dbus.Match{Sender: busName, Iface: ifRequest, Member: "Response"}, p.response)
	if err != nil {
		bus.Close()
		return nil, err
	}
	p.stops = append(p.stops, stop)
	stop, err = bus.Subscribe(ctx, dbus.Match{Sender: busName, Iface: "org.freedesktop.portal.Settings", Member: "SettingChanged"}, p.settingChanged)
	if err != nil {
		bus.Close()
		return nil, err
	}
	p.stops = append(p.stops, stop)
	// A portal that restarts or crashes never answers the requests it had.
	stop, err = bus.Subscribe(ctx, dbus.Match{Sender: "org.freedesktop.DBus", Iface: "org.freedesktop.DBus",
		Member: "NameOwnerChanged", Arg0: busName}, p.ownerChanged)
	if err != nil {
		bus.Close()
		return nil, err
	}
	p.stops = append(p.stops, stop)
	return p, nil
}

// Close closes the connection; calls in progress return ErrClosed.
func (p *Portal) Close() error {
	p.calls.close()
	p.bus.Close()
	p.mu.Lock()
	for h, r := range p.requests {
		close(r.ch)
		delete(p.requests, h)
	}
	p.mu.Unlock()
	return nil
}

// Bus returns the portal's D-Bus connection, for interfaces this
// package doesn't wrap.
func (p *Portal) Bus() *dbus.Client { return p.bus }

func (p *Portal) response(m *dbus.Message) {
	p.mu.Lock()
	r := p.requests[m.Path]
	delete(p.requests, m.Path)
	p.mu.Unlock()
	if r != nil {
		r.ch <- m
	}
}

// ownerChanged fails the requests of a portal that left the bus. It runs
// after the Response signals that portal had sent, in order.
func (p *Portal) ownerChanged(m *dbus.Message) {
	vs, err := m.Values()
	if err != nil || len(vs) != 3 {
		return
	}
	old, _ := vs[1].(string)
	if old == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lost[old] = true
	p.losses++
	for h, r := range p.requests {
		if r.owner == old || r.orphan {
			delete(p.requests, h)
			r.ch <- nil
		}
	}
}

// errGone is what a request returns when the portal left the bus before
// answering it.
func errGone() error {
	return fmt.Errorf("%w: the portal left the bus before answering", ErrUnavailable)
}

// watchOwner records which connection took the request at handle, so
// that ownerChanged can fail it when that one goes. It reports an error
// when it has gone already. Errors asking the bus are left alone: the
// request then waits as if it had not asked.
func (p *Portal) watchOwner(ctx context.Context, handle string) error {
	v, err := p.call1(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetNameOwner", "s", busName)
	var e *Error
	noOwner := errors.As(err, &e) && e.Name == "org.freedesktop.DBus.Error.NameHasNoOwner"
	if err != nil && !noOwner {
		return nil
	}
	owner, _ := v.(string)
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.requests[handle]
	switch {
	case r == nil: // answered already
	case noOwner && p.losses != r.losses, p.lost[owner]:
		return errGone()
	case noOwner:
		r.orphan = true // ownerChanged is still to come
	default:
		r.owner = owner
	}
	return nil
}

func (p *Portal) settingChanged(m *dbus.Message) {
	if m.Sig != "ssv" {
		return
	}
	vs, err := m.Values()
	if err != nil {
		return
	}
	ns, _ := vs[0].(string)
	key, _ := vs[1].(string)
	p.calls.add(func() {
		p.mu.Lock()
		ws := make([]func(string, string, any), 0, len(p.watchers))
		for _, w := range p.watchers {
			ws = append(ws, w)
		}
		p.mu.Unlock()
		for _, w := range ws {
			w(ns, key, vs[2])
		}
	})
}

// subscribe calls f for the portal's signals iface.member.
func (p *Portal) subscribe(iface, member string, f func(*dbus.Message)) (stop func(), err error) {
	return p.bus.Subscribe(context.Background(), dbus.Match{Sender: busName, Iface: iface, Member: member}, f)
}

// call makes a method call and waits for its reply's values.
func (p *Portal) call(ctx context.Context, dest, path, iface, member, sig string, args ...any) ([]any, error) {
	vs, err := p.bus.Call(ctx, dest, path, iface, member, sig, args...)
	var ce *dbus.CallError
	switch {
	case errors.As(err, &ce):
		return nil, &Error{Name: ce.Name, Message: ce.Message}
	case errors.Is(err, dbus.ErrClosed):
		return nil, ErrClosed
	}
	return vs, err
}

// call1 makes a method call whose reply has one value and returns it. A
// reply without values is an error rather than an index out of range:
// whatever owns the portal's name on the bus decides what it sends.
func (p *Portal) call1(ctx context.Context, dest, path, iface, member, sig string, args ...any) (any, error) {
	vs, err := p.call(ctx, dest, path, iface, member, sig, args...)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, fmt.Errorf("portal: %s.%s: empty reply", iface, member)
	}
	return vs[0], nil
}

// property reads a property of a portal interface.
func (p *Portal) property(ctx context.Context, iface, name string) (any, error) {
	return p.call1(ctx, busName, objPath, "org.freedesktop.DBus.Properties", "Get", "ss", iface, name)
}

// Version returns the version of a portal interface, such as
// "org.freedesktop.portal.GlobalShortcuts", or an error matching
// ErrUnavailable when the portal lacks it.
func (p *Portal) Version(ctx context.Context, iface string) (uint32, error) {
	v, err := p.property(ctx, iface, "version")
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) && (pe.Name == "org.freedesktop.DBus.Error.InvalidArgs" || pe.Name == "org.freedesktop.DBus.Error.UnknownProperty") {
			return 0, fmt.Errorf("%w: %s", ErrUnavailable, iface)
		}
		return 0, err
	}
	u, _ := v.(uint32)
	return u, nil
}

// newToken returns a fresh handle token.
func (p *Portal) newToken() string {
	return "radlib" + strconv.FormatUint(p.token.Add(1), 10)
}

// request makes a call that answers with a Request object, and waits
// for that request's Response. opts gets the handle_token.
func (p *Portal) request(ctx context.Context, iface, member, sig string, opts map[string]any, args ...any) (map[string]any, error) {
	token := p.newToken()
	opts["handle_token"] = token
	handle := p.prefix + token
	ch := make(chan *dbus.Message, 1)
	pending := &pendingRequest{ch: ch}
	p.mu.Lock()
	pending.losses = p.losses
	p.requests[handle] = pending
	p.mu.Unlock()
	forget := func() {
		p.mu.Lock()
		delete(p.requests, handle)
		p.mu.Unlock()
	}
	v, err := p.call1(ctx, busName, objPath, iface, member, sig, append(args, opts)...)
	if err != nil {
		forget()
		if ctx.Err() != nil {
			// The context ended while the call was in flight. The portal
			// may already show the dialog; its handle follows from the
			// token, so close it as the ctx.Done case below does.
			p.bus.CallNoReply(busName, handle, ifRequest, "Close", "")
		}
		return nil, err
	}
	if got, _ := v.(string); got != handle {
		// An old portal that ignores handle_token: follow the path it
		// gave. Its response may already have come and gone, which is
		// why every current portal honours the token.
		forget()
		handle = got
		p.mu.Lock()
		p.requests[handle] = pending
		p.mu.Unlock()
	}
	// abandon closes the request, and with it the dialog.
	abandon := func() {
		forget()
		p.bus.CallNoReply(busName, handle, ifRequest, "Close", "")
	}
	if err := p.watchOwner(ctx, handle); err != nil {
		abandon()
		return nil, err
	}
	select {
	case m, ok := <-ch:
		return answer(m, ok)
	case <-ctx.Done():
		abandon()
		return nil, ctx.Err()
	case <-p.bus.Done():
		forget()
		select {
		case m, ok := <-ch: // the answer beat the end of the connection
			return answer(m, ok)
		default:
			return nil, ErrClosed
		}
	}
}

// answer reads what arrived on a request's channel: its Response signal,
// nil when the portal left first, or nothing when the Portal closed.
func answer(m *dbus.Message, ok bool) (map[string]any, error) {
	if !ok {
		return nil, ErrClosed
	}
	if m == nil {
		return nil, errGone()
	}
	// Only (ua{sv}) is a response; anything else would read as code
	// 0, success.
	if m.Sig != "ua{sv}" {
		return nil, fmt.Errorf("portal: bad response signature %q", m.Sig)
	}
	vs, err := m.Values()
	if err != nil || len(vs) != 2 {
		return nil, fmt.Errorf("portal: bad response: %v", err)
	}
	code, _ := vs[0].(uint32)
	results, _ := vs[1].(map[string]any)
	switch code {
	case 0:
		return results, nil
	case 1:
		return nil, ErrCancelled
	}
	return nil, ErrFailed
}
