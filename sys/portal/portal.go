//go:build unix

// Package portal is a client for the XDG desktop portal
// (org.freedesktop.portal.Desktop on the session bus), the desktop's own
// services for sandboxed and ordinary programs alike: native file open
// and save dialogs, the appearance settings (dark mode, accent colour,
// contrast), and opening URIs in the user's preferred application.
//
// A Portal serves calls from any number of goroutines. Calls that show
// UI block until the user answers, or until their context ends, which
// closes the dialog.
package portal

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radlib-go/sys/dbus"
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
	ErrClosed      = errors.New("portal: closed")
)

// Error is a D-Bus error the portal answered with.
type Error struct{ Name, Message string }

func (e *Error) Error() string { return "portal: " + e.Name + ": " + e.Message }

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
	bus    *dbus.Conn
	prefix string // request object path prefix for this connection
	token  atomic.Uint64

	mu       sync.Mutex
	replies  map[uint32]chan *dbus.Message
	requests map[string]chan *dbus.Message
	watchers map[int]func(namespace, key string, value any)
	nextW    int
	err      error // set when the connection fails
	done     chan struct{}
}

// Open connects to the session bus.
func Open() (*Portal, error) {
	bus, err := dbus.Dial()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return newPortal(bus)
}

func newPortal(bus *dbus.Conn) (*Portal, error) {
	sender := strings.ReplaceAll(strings.TrimPrefix(bus.Name, ":"), ".", "_")
	p := &Portal{
		bus:      bus,
		prefix:   objPath + "/request/" + sender + "/",
		replies:  map[uint32]chan *dbus.Message{},
		requests: map[string]chan *dbus.Message{},
		watchers: map[int]func(string, string, any){},
		done:     make(chan struct{}),
	}
	go p.read()
	// Responses to requests come as signals; ask for them before any
	// request is made, so none can be missed.
	err := p.addMatch("type='signal',sender='" + busName + "',interface='" + ifRequest + "',member='Response'")
	if err == nil {
		err = p.addMatch("type='signal',sender='" + busName + "',interface='org.freedesktop.portal.Settings',member='SettingChanged'")
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (p *Portal) addMatch(rule string) error {
	_, err := p.call(context.Background(), "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", rule)
	return err
}

// Close closes the connection; calls in progress return ErrClosed.
func (p *Portal) Close() error {
	p.bus.Close()
	<-p.done
	return nil
}

// read dispatches everything the bus sends.
func (p *Portal) read() {
	defer close(p.done)
	for {
		m, err := p.bus.Read()
		if err != nil {
			p.mu.Lock()
			p.err = ErrClosed
			for s, ch := range p.replies {
				close(ch)
				delete(p.replies, s)
			}
			for h, ch := range p.requests {
				close(ch)
				delete(p.requests, h)
			}
			p.mu.Unlock()
			return
		}
		switch m.Type {
		case dbus.MethodReturn, dbus.Error:
			p.mu.Lock()
			ch := p.replies[m.ReplySerial]
			delete(p.replies, m.ReplySerial)
			p.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case dbus.Signal:
			p.signal(m)
		}
	}
}

func (p *Portal) signal(m *dbus.Message) {
	switch {
	case m.Iface == ifRequest && m.Member == "Response":
		p.mu.Lock()
		ch := p.requests[m.Path]
		delete(p.requests, m.Path)
		p.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	case m.Iface == "org.freedesktop.portal.Settings" && m.Member == "SettingChanged" && m.Sig == "ssv":
		vs, err := m.Values()
		if err != nil {
			return
		}
		ns, _ := vs[0].(string)
		key, _ := vs[1].(string)
		p.mu.Lock()
		ws := make([]func(string, string, any), 0, len(p.watchers))
		for _, w := range p.watchers {
			ws = append(ws, w)
		}
		p.mu.Unlock()
		for _, w := range ws {
			w(ns, key, vs[2])
		}
	}
}

// call makes a method call and waits for its reply's values.
func (p *Portal) call(ctx context.Context, dest, path, iface, member, sig string, args ...any) ([]any, error) {
	ch := make(chan *dbus.Message, 1)
	p.mu.Lock()
	if p.err != nil {
		p.mu.Unlock()
		return nil, p.err
	}
	// Register before sending, under the lock, so the reply can't
	// arrive first; the serial is known only after sending, so hold
	// the lock across the send.
	serial, err := p.bus.CallValues(dest, path, iface, member, sig, false, args...)
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	p.replies[serial] = ch
	p.mu.Unlock()
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, ErrClosed
		}
		if m.Type == dbus.Error {
			e := &Error{Name: m.ErrorName}
			if m.Sig != "" && m.Sig[0] == 's' {
				e.Message = m.Decoder().Str()
			}
			return nil, e
		}
		return m.Values()
	case <-ctx.Done():
		p.mu.Lock()
		delete(p.replies, serial)
		p.mu.Unlock()
		return nil, ctx.Err()
	}
}

// request makes a call that answers with a Request object, and waits
// for that request's Response. opts gets the handle_token.
func (p *Portal) request(ctx context.Context, iface, member, sig string, opts map[string]any, args ...any) (map[string]any, error) {
	token := "radlib" + strconv.FormatUint(p.token.Add(1), 10)
	opts["handle_token"] = token
	handle := p.prefix + token
	ch := make(chan *dbus.Message, 1)
	p.mu.Lock()
	p.requests[handle] = ch
	p.mu.Unlock()
	forget := func() {
		p.mu.Lock()
		delete(p.requests, handle)
		p.mu.Unlock()
	}
	vs, err := p.call(ctx, busName, objPath, iface, member, sig, append(args, opts)...)
	if err != nil {
		forget()
		return nil, err
	}
	if got, _ := vs[0].(string); got != handle {
		// An old portal that ignores handle_token: follow the path it
		// gave. Its response may already have come and gone, which is
		// why every current portal honours the token.
		forget()
		handle = got
		p.mu.Lock()
		p.requests[handle] = ch
		p.mu.Unlock()
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, ErrClosed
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
		return nil, errors.New("portal: request failed")
	case <-ctx.Done():
		forget()
		p.bus.CallValues(busName, handle, ifRequest, "Close", "", true)
		return nil, ctx.Err()
	}
}
