// Package ibustest is a fake IBus daemon on a private dbus-daemon, for
// testing package ibus and, later, the X11 backend's input method glue.
//
// The fake owns org.freedesktop.IBus (and, if asked,
// org.freedesktop.portal.IBus) on a dbus-daemon started for the test,
// creates input contexts, records every call and emits the context's
// signals when the test says so. It behaves like Fcitx5's IBus frontend
// on the session bus (unique sender names, signals by match rule), not
// like ibus-daemon's own bus, where signals carry the fixed sender
// org.freedesktop.IBus; see docs/x11/IME_DESIGN.md section 8.
//
// The fake broadcasts its signals (no destination), so every connection
// with a matching rule sees them. StartBus points DBUS_SESSION_BUS_ADDRESS
// at the test bus, so a client connected through it takes the
// session-bus branch (senders checked, NameOwnerChanged watched). To run
// the branch for ibus-daemon's own bus, set DBUS_SESSION_BUS_ADDRESS to
// something else before connecting, as ibus's TestNonSessionBus does.
package ibustest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/sys/dbus"
)

const (
	ibusName     = "org.freedesktop.IBus"
	ibusPath     = "/org/freedesktop/IBus"
	portalName   = "org.freedesktop.portal.IBus"
	portalIface  = "org.freedesktop.IBus.Portal"
	contextIface = "org.freedesktop.IBus.InputContext"
)

// StartBus starts a dbus-daemon on a socket in a t.TempDir and returns
// its address. It skips the test when dbus-daemon is not installed. The
// daemon is killed when the test ends; nothing is left behind.
// DBUS_SESSION_BUS_ADDRESS is pointed at it, so the portal path finds it.
func StartBus(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "bus")
	d := exec.Command("dbus-daemon", "--session", "--nofork", "--nopidfile", "--address=unix:path="+sock)
	// Anything the daemon writes stays in dir.
	d.Env = append(os.Environ(), "HOME="+dir, "XDG_CACHE_HOME="+filepath.Join(dir, "cache"),
		"XDG_CONFIG_HOME="+filepath.Join(dir, "config"), "XDG_DATA_HOME="+filepath.Join(dir, "data"))
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Process.Kill(); d.Wait() })
	addr := "unix:path=" + sock
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	for i := 0; ; i++ {
		if c, err := dbus.DialAddr("unix", sock); err == nil {
			c.Close()
			return addr
		}
		if i == 250 {
			t.Fatal("dbus-daemon didn't come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Call is one method call the fake received.
type Call struct {
	Path, Member string
	Args         []any
	Sender       string
}

// Daemon is the fake. Its exported fields are hooks; set them before
// the client connects, or under no concurrent call (they are read under
// the Daemon's lock).
type Daemon struct {
	c *dbus.Client

	mu       sync.Mutex
	cond     *sync.Cond
	calls    []Call
	contexts []*Context
	onKey    func(ctx *Context, keyval, keycode, state uint32) bool
	onCreate func()
	onCall   func(ctx *Context, member string)
}

// Context is an input context the fake created.
type Context struct {
	d    *Daemon
	Path string
}

// Options choose the names the fake owns.
type Options struct {
	// Portal also owns org.freedesktop.portal.IBus with the Portal
	// interface's CreateInputContext.
	Portal bool
	// NoIBus leaves org.freedesktop.IBus unowned.
	NoIBus bool
}

// New connects a fake daemon to the bus at addr.
func New(addr string, opts Options) (*Daemon, error) {
	network, a, err := dbus.ParseAddress(addr)
	if err != nil {
		return nil, err
	}
	conn, err := dbus.DialAddr(network, a)
	if err != nil {
		return nil, err
	}
	d := &Daemon{c: dbus.NewClient(conn)}
	d.cond = sync.NewCond(&d.mu)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	create := dbus.Method{In: "s", Out: "o", Call: func(m *dbus.Message, args []any) ([]any, error) {
		d.record(Call{Path: m.Path, Member: m.Member, Args: args, Sender: m.Sender})
		d.mu.Lock()
		f := d.onCreate
		d.mu.Unlock()
		if f != nil {
			f()
		}
		return []any{d.newContext()}, nil
	}}
	if !opts.NoIBus {
		d.c.Export(ibusPath, ibusName, &dbus.Interface{Methods: map[string]dbus.Method{"CreateInputContext": create}})
		if r, err := d.c.RequestName(ctx, ibusName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
			d.c.Close()
			return nil, fmt.Errorf("ibustest: RequestName %s: %d %v", ibusName, r, err)
		}
	}
	if opts.Portal {
		d.c.Export(ibusPath, portalIface, &dbus.Interface{Methods: map[string]dbus.Method{"CreateInputContext": create}})
		if r, err := d.c.RequestName(ctx, portalName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
			d.c.Close()
			return nil, fmt.Errorf("ibustest: RequestName %s: %d %v", portalName, r, err)
		}
	}
	return d, nil
}

// Close takes the fake off the bus; a client on the session bus sees the
// name go.
func (d *Daemon) Close() error { return d.c.Close() }

// Name returns the fake's unique bus name.
func (d *Daemon) Name() string { return d.c.Name() }

// OnKey sets what ProcessKeyEvent does; it runs on the fake's handler
// goroutine (so blocking in it stalls the fake, as a hung daemon) and
// its result is the answer. Signals emitted from it go out before the
// answer. Nil answers false.
func (d *Daemon) OnKey(f func(ctx *Context, keyval, keycode, state uint32) bool) {
	d.mu.Lock()
	d.onKey = f
	d.mu.Unlock()
}

// OnCreate sets a hook run inside CreateInputContext before it answers.
func (d *Daemon) OnCreate(f func()) {
	d.mu.Lock()
	d.onCreate = f
	d.mu.Unlock()
}

// OnCall sets a hook run inside every input context method but
// ProcessKeyEvent, before it answers.
func (d *Daemon) OnCall(f func(ctx *Context, member string)) {
	d.mu.Lock()
	d.onCall = f
	d.mu.Unlock()
}

// Calls returns the calls received so far.
func (d *Daemon) Calls() []Call {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Call(nil), d.calls...)
}

// WaitCalls waits until n calls have been received, or timeout, and
// returns the calls so far.
func (d *Daemon) WaitCalls(n int, timeout time.Duration) []Call {
	end := time.Now().Add(timeout)
	t := time.AfterFunc(timeout, func() { d.mu.Lock(); d.cond.Broadcast(); d.mu.Unlock() })
	defer t.Stop()
	d.mu.Lock()
	defer d.mu.Unlock()
	for len(d.calls) < n && time.Now().Before(end) {
		d.cond.Wait()
	}
	return append([]Call(nil), d.calls...)
}

// Contexts returns the contexts created so far.
func (d *Daemon) Contexts() []*Context {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*Context(nil), d.contexts...)
}

func (d *Daemon) record(c Call) {
	d.mu.Lock()
	d.calls = append(d.calls, c)
	d.cond.Broadcast()
	d.mu.Unlock()
}

func (d *Daemon) newContext() string {
	d.mu.Lock()
	ctx := &Context{d: d, Path: fmt.Sprintf("%s/InputContext_%d", ibusPath, len(d.contexts)+1)}
	d.contexts = append(d.contexts, ctx)
	d.mu.Unlock()
	plain := func(in string) dbus.Method {
		return dbus.Method{In: in, Call: func(m *dbus.Message, args []any) ([]any, error) {
			d.record(Call{Path: m.Path, Member: m.Member, Args: args, Sender: m.Sender})
			d.mu.Lock()
			f := d.onCall
			d.mu.Unlock()
			if f != nil {
				f(ctx, m.Member)
			}
			return nil, nil
		}}
	}
	d.c.Export(ctx.Path, contextIface, &dbus.Interface{
		Methods: map[string]dbus.Method{
			"ProcessKeyEvent": {In: "uuu", Out: "b", Call: func(m *dbus.Message, args []any) ([]any, error) {
				d.record(Call{Path: m.Path, Member: m.Member, Args: args, Sender: m.Sender})
				d.mu.Lock()
				f := d.onKey
				d.mu.Unlock()
				handled := false
				if f != nil {
					handled = f(ctx, args[0].(uint32), args[1].(uint32), args[2].(uint32))
				}
				return []any{handled}, nil
			}},
			"SetCursorLocation":  plain("iiii"),
			"FocusIn":            plain(""),
			"FocusOut":           plain(""),
			"Reset":              plain(""),
			"SetCapabilities":    plain("u"),
			"SetSurroundingText": plain("vuu"),
			"SetContentType":     plain("uu"),
			"Destroy":            plain(""),
		},
		Signals: map[string]string{
			"CommitText": "v", "UpdatePreeditText": "vub", "HidePreeditText": "",
			"ShowPreeditText": "", "ForwardKeyEvent": "uuu",
		},
	})
	return ctx.Path
}

// Text returns s as a serialized IBusText, as the daemon sends it.
func Text(s string) dbus.Variant {
	return dbus.Variant{Sig: "(sa{sv}sv)", Value: []any{
		"IBusText", map[string]any{}, s,
		dbus.Variant{Sig: "(sa{sv}av)", Value: []any{"IBusAttrList", map[string]any{}, []any{}}},
	}}
}

// Commit emits CommitText.
func (c *Context) Commit(s string) error {
	return c.d.c.Emit(c.Path, contextIface, "CommitText", "v", Text(s))
}

// Preedit emits UpdatePreeditText; cursor counts characters.
func (c *Context) Preedit(s string, cursor uint32, visible bool) error {
	return c.d.c.Emit(c.Path, contextIface, "UpdatePreeditText", "vub", Text(s), cursor, visible)
}

// HidePreedit emits HidePreeditText.
func (c *Context) HidePreedit() error {
	return c.d.c.Emit(c.Path, contextIface, "HidePreeditText", "")
}

// ShowPreedit emits ShowPreeditText.
func (c *Context) ShowPreedit() error {
	return c.d.c.Emit(c.Path, contextIface, "ShowPreeditText", "")
}

// Forward emits ForwardKeyEvent.
func (c *Context) Forward(keyval, keycode, state uint32) error {
	return c.d.c.Emit(c.Path, contextIface, "ForwardKeyEvent", "uuu", keyval, keycode, state)
}

// Emit emits any signal on the context, for malformed-signal tests.
func (c *Context) Emit(member, sig string, args ...any) error {
	return c.d.c.Emit(c.Path, contextIface, member, sig, args...)
}
