//go:build linux

package a11y

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// twoBuses starts a session bus and an accessibility bus, each a daemon
// of its own, and a registry on the second. The functions returned kill
// them.
func twoBuses(t *testing.T) (stopSession, stopA11y func(), a11yPath string) {
	t.Helper()
	_, stopSession = testutil.StartStoppableBus(t, testutil.SessionBusEnv)
	a11yPath, stopA11y = testutil.StartStoppableBus(t, testutil.SystemBusEnv)
	t.Setenv("AT_SPI_BUS_ADDRESS", "unix:path="+a11yPath)
	reg := dialBus(t, a11yPath, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	return stopSession, stopA11y, a11yPath
}

// dialBus is newClient for the bus at the socket path.
func dialBus(t *testing.T, path string, serve func(c *dbus.Conn, m *dbus.Message)) *client {
	t.Helper()
	c, err := dbus.DialAddr("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	cl := &client{t: t}
	cl.k = newConn(c, func(m *dbus.Message) {
		if serve != nil && m.Type == dbus.MethodCall {
			serve(c, m)
		}
	}, nil)
	t.Cleanup(cl.k.close)
	return cl
}

// activity records what OnActive was told.
type activity struct {
	mu   sync.Mutex
	told []bool
}

func (a *activity) add(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.told = append(a.told, on)
}

func (a *activity) get() []bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]bool(nil), a.told...)
}

func isDone(a *Adapter) bool {
	select {
	case <-a.Done():
		return true
	default:
		return false
	}
}

func waitDone(t *testing.T, a *Adapter) {
	t.Helper()
	select {
	case <-a.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done not closed")
	}
}

// within fails the test when f does not return in time.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal(what + " did not return")
	}
}

func terminalTree(text string) *Tree {
	return &Tree{Root: 1, Focus: 2, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Name: "Terminal", States: Active, Children: []uint64{2}},
		2: {ID: 2, Role: RoleTerminal, States: Focusable | Focused, Text: &Text{Value: text, Caret: len(text)}},
	}}
}

// TestDoneBusLost kills the accessibility bus under an adapter (radgo
// #262).
func TestDoneBusLost(t *testing.T) {
	_, stop, _ := twoBuses(t)
	t.Setenv("RADUI_A11Y", "1")
	var told activity
	a, err := Open(context.Background(), &Options{OnActive: told.add})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	done := a.Done()
	a.Update(1, terminalTree("$ "))
	a.Update(1, terminalTree("$ ls\nfile\n")) // held for a moment
	if isDone(a) || !a.Active() || len(told.get()) != 0 {
		t.Fatalf("before the loss: done %v, active %v, told %v", isDone(a), a.Active(), told.get())
	}
	stop()
	waitDone(t, a)
	if a.Active() {
		t.Error("still active without a bus")
	}
	within(t, "using the lost adapter", func() {
		for range 100 {
			a.Update(1, terminalTree("$ ls\nfile\nmore\n"))
			a.Update(2, sampleTree("OK", "x", 2))
			a.Announce(1, "3 files copied", Assertive)
			a.Remove(2)
		}
	})
	time.Sleep(2 * terminalHold) // the held events go nowhere
	within(t, "Close", func() {
		a.Close()
		a.Close()
	})
	if a.Done() != done || !isDone(a) {
		t.Error("Done changed after Close")
	}
	if got := told.get(); len(got) != 1 || got[0] {
		t.Errorf("OnActive told %v, want one false", got)
	}
}

// TestDoneBusLostIdle checks that an adapter nothing listened to says
// nothing through OnActive when its bus goes.
func TestDoneBusLostIdle(t *testing.T) {
	_, stop, _ := twoBuses(t)
	t.Setenv("RADUI_A11Y", "")
	var told activity
	a, err := Open(context.Background(), &Options{OnActive: told.add})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	stop()
	waitDone(t, a)
	a.Close() // waits for the reader, so for OnActive too
	if got := told.get(); len(got) != 0 || a.Active() {
		t.Errorf("OnActive told %v, active %v", got, a.Active())
	}
}

// TestDoneSessionLost checks that only the accessibility bus counts.
func TestDoneSessionLost(t *testing.T) {
	stopSession, _, path := twoBuses(t)
	t.Setenv("RADUI_A11Y", "1")
	a, err := Open(context.Background(), &Options{AppName: "still here"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	stopSession()
	select {
	case <-a.session.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the session connection did not end")
	}
	if isDone(a) || !a.Active() {
		t.Errorf("done %v, active %v after losing the session bus", isDone(a), a.Active())
	}
	cl := dialBus(t, path, nil)
	if v := cl.prop(a.bus.c.Name, rootPath, ifAcc, "Name"); v != "still here" {
		t.Errorf("app name %v", v)
	}
}

func TestDoneClose(t *testing.T) {
	twoBuses(t)
	t.Setenv("RADUI_A11Y", "1")
	var told activity
	a, err := Open(context.Background(), &Options{OnActive: told.add})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if isDone(a) {
		t.Fatal("done before Close")
	}
	a.Close()
	if !isDone(a) {
		t.Error("not done after Close")
	}
	if got := told.get(); len(got) != 0 {
		t.Errorf("Close called OnActive with %v", got)
	}
}

// TestDoneCloseWhileLost closes adapters while their bus goes away and
// trees still come in; run it with -race.
func TestDoneCloseWhileLost(t *testing.T) {
	for i := range 8 {
		_, stop, _ := twoBuses(t)
		t.Setenv("RADUI_A11Y", "1")
		a, err := Open(context.Background(), &Options{OnActive: func(bool) {}})
		if err != nil {
			t.Fatal(err)
		}
		quit := make(chan struct{})
		var wg sync.WaitGroup
		run := func(f func()) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				f()
			}()
		}
		run(func() {
			for n := 0; ; n++ {
				select {
				case <-quit:
					return
				default:
				}
				a.Update(1, terminalTree(strings.Repeat("line\n", n%5+1)))
				a.Announce(1, "x", Polite)
				a.Active()
			}
		})
		if i%2 == 0 {
			run(stop)
		} else {
			stop()
		}
		within(t, "Close", a.Close)
		if !isDone(a) {
			t.Fatal("not done after Close")
		}
		close(quit)
		wg.Wait()
	}
}

// TestLargeMessageKeepsServing sends the adapter a call too large to
// read, which must cost that call and not the connection.
func TestLargeMessageKeepsServing(t *testing.T) {
	_, _, path := twoBuses(t)
	a, err := Open(context.Background(), &Options{AppName: "big", OnRequest: func(Request) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	cl := dialBus(t, path, nil)
	big := strings.Repeat("x", dbus.DefaultMaxMessage+1)
	_, err = cl.k.call(a.bus.c.Name, rootPath, ifEdit, "SetTextContents", "s", big)
	if err == nil || !strings.Contains(err.Error(), dbus.ErrNameLimitsExceeded) {
		t.Errorf("large call: %v", err)
	}
	if v := cl.prop(a.bus.c.Name, rootPath, ifAcc, "Name"); v != "big" {
		t.Errorf("app name %v", v)
	}
	if isDone(a) {
		t.Error("done after a large message")
	}
}

// TestDoneBrokenStream puts something that is no message into the
// adapter's connection: the socket still works, but nothing can be read
// from it any more, so the adapter must leave the bus.
func TestDoneBrokenStream(t *testing.T) {
	_, _, path := twoBuses(t)
	l, err := net.Listen("unix", filepath.Join(filepath.Dir(path), "proxy"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		up, err := net.Dial("unix", path)
		if err != nil {
			c.Close()
			return
		}
		accepted <- c
		go func() {
			io.Copy(up, c)
			up.Close()
		}()
		io.Copy(c, up)
		c.Close()
	}()
	t.Setenv("AT_SPI_BUS_ADDRESS", "unix:path="+l.Addr().String())
	a, err := Open(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	name := a.bus.c.Name
	c := <-accepted
	if _, err := c.Write([]byte("not a D-Bus message")); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a)
	cl := dialBus(t, path, nil)
	for start := time.Now(); cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "NameHasOwner", "s", name)[0] == true; {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the adapter is still on the bus")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
