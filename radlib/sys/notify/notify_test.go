//go:build unix && !darwin

package notify

import (
	"context"
	"errors"
	"image"
	"image/color"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// startBus runs a private session bus for the test, one that starts no
// services (#187), and points DBUS_SESSION_BUS_ADDRESS at it.
func startBus(t *testing.T) {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
}

type notifyCall struct {
	app, icon, summary, body string
	replaces                 uint32
	actions                  []string
	hints                    map[string]any
	timeout                  int32
}

// fakeServer is a freedesktop notification server.
type fakeServer struct {
	bus   *dbus.Client
	mu    sync.Mutex
	calls []notifyCall
	next  uint32
	caps  []string // the defaults if nil
	// quiet closes each notification before Notify answers, as a server
	// that shows nothing now does.
	quiet bool
}

func newFakeServer(t *testing.T) *fakeServer {
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	f := &fakeServer{bus: bus}
	bus.Export(fdPath, fdIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetCapabilities": {Out: "as", Call: func(*dbus.Message, []any) ([]any, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.caps != nil {
				return []any{f.caps}, nil
			}
			return []any{[]string{"actions", "body", "sound"}}, nil
		}},
		"Notify": {In: "susssasa{sv}i", Out: "u", Call: func(_ *dbus.Message, a []any) ([]any, error) {
			c := notifyCall{app: a[0].(string), replaces: a[1].(uint32), icon: a[2].(string), summary: a[3].(string),
				body: a[4].(string), actions: a[5].([]string), hints: a[6].(map[string]any), timeout: a[7].(int32)}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.calls = append(f.calls, c)
			id := c.replaces
			if id == 0 {
				f.next++
				id = f.next
			}
			if f.quiet {
				bus.Emit(fdPath, fdIface, "NotificationClosed", "uu", id, uint32(1))
				time.Sleep(10 * time.Millisecond) // it is handled before the answer
			}
			return []any{id}, nil
		}},
		"CloseNotification": {In: "u", Call: func(_ *dbus.Message, a []any) ([]any, error) {
			bus.Emit(fdPath, fdIface, "NotificationClosed", "uu", a[0].(uint32), uint32(3))
			return nil, nil
		}},
	}})
	if r, err := bus.RequestName(context.Background(), fdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}
	return f
}

func (f *fakeServer) last() notifyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func next(t *testing.T, n *Notifier) Event {
	t.Helper()
	select {
	case e := <-n.Events():
		return e
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("no event")
	}
	return Event{}
}

func TestFreedesktop(t *testing.T) {
	startBus(t)
	srv := newFakeServer(t)
	n, err := New(context.Background(), &Options{AppName: "Test", DesktopEntry: "org.example.Test"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if n.Backend() != Freedesktop {
		t.Fatal(n.Backend())
	}
	ctx := context.Background()
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(1, 0, color.RGBA{255, 0, 0, 255})
	id, err := n.Send(ctx, Notification{Title: "Hello", Body: "World", Icon: "/x/y.png", Urgency: Critical,
		Actions: []Action{{DefaultAction, ""}, {"reply", "Reply"}}, Timeout: -1, Sound: "bell", Image: img})
	if err != nil {
		t.Fatal(err)
	}
	c := srv.last()
	if c.app != "Test" || c.summary != "Hello" || c.body != "World" || c.icon != "file:///x/y.png" || c.timeout != 0 || c.replaces != 0 {
		t.Errorf("call %+v", c)
	}
	if len(c.actions) != 4 || c.actions[2] != "reply" || c.actions[3] != "Reply" {
		t.Errorf("actions %v", c.actions)
	}
	if c.hints["urgency"] != byte(2) || c.hints["desktop-entry"] != "org.example.Test" || c.hints["sound-name"] != "bell" {
		t.Errorf("hints %v", c.hints)
	}
	if d, ok := c.hints["image-data"].([]any); !ok || d[0] != int32(2) || d[2] != int32(8) || string(d[6].([]byte)) != "\x00\x00\x00\x00\xff\x00\x00\xff" {
		t.Errorf("image-data %v", c.hints["image-data"])
	}

	// Replacing reuses the server's ID.
	if _, err := n.Send(ctx, Notification{ID: id, Title: "Hello again"}); err != nil {
		t.Fatal(err)
	}
	if c := srv.last(); c.replaces != 1 || c.timeout != -1 {
		t.Errorf("replace %+v", c)
	}

	srv.bus.Emit(fdPath, fdIface, "ActivationToken", "us", uint32(1), "tok123")
	srv.bus.Emit(fdPath, fdIface, "ActionInvoked", "us", uint32(1), "reply")
	if e := next(t, n); e.ID != id || e.Action != "reply" || e.ActivationToken != "tok123" {
		t.Errorf("event %+v", e)
	}
	// Another program's notification is not ours.
	srv.bus.Emit(fdPath, fdIface, "ActionInvoked", "us", uint32(99), "x")
	if err := n.Withdraw(ctx, id); err != nil {
		t.Fatal(err)
	}
	if e := next(t, n); e.ID != id || !e.Closed || e.Reason != ClosedWithdrawn {
		t.Errorf("close event %+v", e)
	}
	if err := n.Withdraw(ctx, id); err != ErrUnknownID {
		t.Errorf("second withdraw: %v", err)
	}
	caps, err := n.Capabilities(ctx)
	if err != nil || len(caps) != 3 {
		t.Errorf("caps %v %v", caps, err)
	}
}

// Body is plain text: a server that reads markup gets it escaped, one that
// does not gets it as it is, also when it took the other's place (#359).
// After the server restarted (the desktop's panel crashed), the numbers of
// the old one name other programs' notifications: nothing is replaced or
// withdrawn by them, and the old notifications are told of as closed.
func TestServerRestart(t *testing.T) {
	startBus(t)
	old := newFakeServer(t)
	ctx := context.Background()
	n, err := New(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for _, id := range []string{"a", "b"} {
		if _, err := n.Send(ctx, Notification{ID: id, Title: id}); err != nil {
			t.Fatal(err)
		}
	}
	old.bus.Close()
	for _, id := range []string{"a", "b"} {
		if e := next(t, n); e != (Event{ID: id, Closed: true}) {
			t.Errorf("event %+v, want %s closed", e, id)
		}
	}
	srv := newFakeServer(t)
	srv.mu.Lock()
	srv.next = 1 // 1 is another program's now
	srv.mu.Unlock()
	if err := n.Withdraw(ctx, "a"); !errors.Is(err, ErrUnknownID) {
		t.Errorf("withdraw: %v, want ErrUnknownID", err)
	}
	if _, err := n.Send(ctx, Notification{ID: "a", Title: "a"}); err != nil {
		t.Fatal(err)
	}
	if c := srv.last(); c.replaces != 0 {
		t.Errorf("replaces number %d of the old server", c.replaces)
	}
	// The new server's events arrive.
	srv.bus.Emit(fdPath, fdIface, "ActionInvoked", "us", uint32(2), DefaultAction)
	if e := next(t, n); e != (Event{ID: "a", Action: DefaultAction}) {
		t.Errorf("event %+v, want a click on a", e)
	}
}

// A notification that the server closes before it answers is told of as
// closed and not kept.
func TestClosedAtOnce(t *testing.T) {
	startBus(t)
	srv := newFakeServer(t)
	srv.mu.Lock()
	srv.quiet = true
	srv.mu.Unlock()
	n, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for range 5 {
		id, err := n.Send(context.Background(), Notification{Title: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if e := next(t, n); e != (Event{ID: id, Closed: true, Reason: ClosedExpired}) {
			t.Fatalf("event %+v, want %s expired", e, id)
		}
	}
	f := n.b.(*freedesktop)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.ours)+len(f.server)+len(f.early) != 0 {
		t.Errorf("kept %v %v %v", f.ours, f.server, f.early)
	}
}

func TestBodyMarkup(t *testing.T) {
	startBus(t)
	srv := newFakeServer(t)
	n, err := New(context.Background(), &Options{AppName: "Test", Backend: Freedesktop})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	const (
		body    = `<a href="https://example.org">a &lt; b</a> & "c"`
		escaped = `&lt;a href="https://example.org"&gt;a &amp;lt; b&lt;/a&gt; &amp; "c"`
	)
	for _, tc := range []struct {
		caps       []string
		body, want string
	}{
		{[]string{"body"}, body, body},
		{[]string{"body", "body-markup"}, body, escaped},
		{[]string{"body", "body-markup"}, "plain 'text'\n", "plain 'text'\n"},
		{[]string{"body", "body-hyperlinks"}, body, body},
	} {
		srv.mu.Lock()
		srv.caps = tc.caps
		srv.mu.Unlock()
		if _, err := n.Send(context.Background(), Notification{Title: "a < b", Body: tc.body}); err != nil {
			t.Fatal(err)
		}
		if c := srv.last(); c.body != tc.want || c.summary != "a < b" {
			t.Errorf("%v: title %q, body %q, want %q", tc.caps, c.summary, c.body, tc.want)
		}
	}
}

// A list of capabilities of the wrong type is an error, not a server that
// reads no markup.
func TestBadCapabilities(t *testing.T) {
	startBus(t)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	bus.Export(fdPath, fdIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetCapabilities": {Out: "s", Call: func(*dbus.Message, []any) ([]any, error) {
			return []any{"body-markup"}, nil
		}},
	}})
	if r, err := bus.RequestName(context.Background(), fdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}
	f := &freedesktop{bus: bus}
	if body, err := f.plainBody(context.Background(), "<b>"); err != errBadReply {
		t.Errorf("got %q, %v", body, err)
	}
}

func TestPortal(t *testing.T) {
	startBus(t)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	got := make(chan map[string]any, 4)
	removed := make(chan string, 1)
	bus.Export(portalPath, portalIface, &dbus.Interface{
		Methods: map[string]dbus.Method{
			"AddNotification": {In: "sa{sv}", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				m := a[1].(map[string]any)
				m["id"] = a[0]
				got <- m
				return nil, nil
			}},
			"RemoveNotification": {In: "s", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				removed <- a[0].(string)
				return nil, nil
			}},
		},
		Props: map[string]dbus.Prop{"version": {Sig: "u", Get: func() any { return uint32(2) }}},
	})
	bus.RequestName(context.Background(), portalName, dbus.NameFlagDoNotQueue)

	n, err := New(context.Background(), &Options{AppName: "Test", Backend: Portal})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	ctx := context.Background()
	id, err := n.Send(ctx, Notification{Title: "T", Body: "B", Icon: "mail-unread", Urgency: Low, Actions: []Action{{"ok", "OK"}}})
	if err != nil {
		t.Fatal(err)
	}
	m := <-got
	if m["id"] != id || m["title"] != "T" || m["body"] != "B" || m["priority"] != "low" || m["default-action"] != "default" {
		t.Errorf("add %v", m)
	}
	icon := m["icon"].([]any)
	if icon[0] != "themed" || icon[1].([]string)[0] != "mail-unread" {
		t.Errorf("icon %v", icon)
	}
	if b := m["buttons"].([]any); len(b) != 1 || b[0].(map[string]any)["action"] != "ok" {
		t.Errorf("buttons %v", b)
	}
	bus.Emit(portalPath, portalIface, "ActionInvoked", "ssav", id, "ok", []any{map[string]any{"activation-token": "t1"}})
	if e := next(t, n); e.ID != id || e.Action != "ok" || e.ActivationToken != "t1" {
		t.Errorf("event %+v", e)
	}
	n.Withdraw(ctx, id)
	if r := <-removed; r != id {
		t.Errorf("removed %q", r)
	}
}

func TestNoServer(t *testing.T) {
	startBus(t)
	if _, err := New(context.Background(), &Options{AppName: "x"}); err != ErrUnavailable {
		t.Errorf("got %v", err)
	}
}

// TestEmptyReplies checks that a server answering Notify or
// GetCapabilities with no value gives an error instead of an index out
// of range panic.
func TestEmptyReplies(t *testing.T) {
	startBus(t)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	var emptyCaps atomic.Bool
	bus.Export(fdPath, fdIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetCapabilities": {Call: func(*dbus.Message, []any) ([]any, error) {
			if emptyCaps.Load() {
				return nil, nil
			}
			return nil, &dbus.CallError{Name: "test.Fallback"}
		}},
		"Notify": {In: "susssasa{sv}i", Call: func(*dbus.Message, []any) ([]any, error) { return nil, nil }},
	}})
	if r, err := bus.RequestName(context.Background(), fdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	try := func(name string, f func() error) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s panicked: %v", name, r)
			}
		}()
		if err := f(); err == nil {
			t.Errorf("%s: no error for an empty reply", name)
		}
	}
	emptyCaps.Store(true)
	try("New", func() error {
		n, err := New(context.Background(), &Options{AppName: "x", Backend: Freedesktop})
		if err == nil {
			n.Close()
		}
		return err
	})
	// Send: open with GetCapabilities answered, then Notify answers empty.
	f := &freedesktop{bus: bus, server: map[string]uint32{}, ours: map[uint32]string{}, tokens: map[uint32]string{}}
	try("Send", func() error { return f.send(ctx, "n1", &Notification{Title: "t"}) })
	try("Capabilities", func() error { _, err := f.capabilities(ctx); return err })
}

// TestShortTimeout checks that a timeout under a millisecond is sent as
// 1 ms, not as 0, which the protocol reads as "never expire".
func TestShortTimeout(t *testing.T) {
	startBus(t)
	srv := newFakeServer(t)
	n, err := New(context.Background(), &Options{AppName: "Test", Backend: Freedesktop})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for _, c := range []struct {
		d    time.Duration
		want int32
	}{{500 * time.Microsecond, 1}, {time.Millisecond, 1}, {1500 * time.Microsecond, 2}, {2 * time.Second, 2000}, {time.Duration(1<<63 - 1), 1<<31 - 1}} {
		if _, err := n.Send(context.Background(), Notification{Title: "t", Timeout: c.d}); err != nil {
			t.Fatal(err)
		}
		if got := srv.last().timeout; got != c.want {
			t.Errorf("Timeout %v sent as %d ms, want %d", c.d, got, c.want)
		}
	}
}

// TestIconPathEscaped checks that an icon path becomes a well-formed
// file: URI: "%", "#" and spaces used to be pasted in raw, so servers
// decoding the URI opened another file (or none).
func TestIconPathEscaped(t *testing.T) {
	startBus(t)
	srv := newFakeServer(t)
	n, err := New(context.Background(), &Options{AppName: "Test", Backend: Freedesktop})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.Send(context.Background(), Notification{Title: "t", Icon: "/x/a%20b #1?.png"}); err != nil {
		t.Fatal(err)
	}
	icon := srv.last().icon
	u, err := url.Parse(icon)
	if err != nil || u.Scheme != "file" || u.Path != "/x/a%20b #1?.png" {
		t.Errorf("icon %q parses to %v %v", icon, u, err)
	}
}

// TestCallTimeout checks Options.CallTimeout (#196): with no deadline on
// the context, Send is bounded by it, so a server that never answers
// gives DeadlineExceeded; a deadline the caller set replaces it.
func TestCallTimeout(t *testing.T) {
	startBus(t)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	release := make(chan struct{})
	var hang atomic.Bool
	bus.Export(fdPath, fdIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetCapabilities": {Out: "as", Call: func(*dbus.Message, []any) ([]any, error) {
			return []any{[]string{"body"}}, nil
		}},
		"Notify": {In: "susssasa{sv}i", Out: "u", Call: func(*dbus.Message, []any) ([]any, error) {
			if hang.Load() {
				<-release
			}
			return []any{uint32(1)}, nil
		}},
	}})
	t.Cleanup(func() { close(release) }) // runs before bus.Close
	if r, err := bus.RequestName(context.Background(), fdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}

	// A nanosecond CallTimeout would cut off any call it bounded; the
	// caller's deadline replaces it. (Whether the nanosecond bound itself
	// wins is a race with the reply, so the hung server below checks
	// the bound instead.)
	setup, cancelSetup := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancelSetup()
	n, err := New(setup, &Options{AppName: "Test", Backend: Freedesktop, CallTimeout: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()
	if _, err := n.Send(ctx, Notification{Title: "x"}); err != nil {
		t.Errorf("caller's deadline: %v", err)
	}
	if _, err := n.Capabilities(ctx); err != nil {
		t.Errorf("caller's deadline: %v", err)
	}

	// A server that never answers, with an ordinary CallTimeout.
	hang.Store(true)
	n2, err := New(context.Background(), &Options{AppName: "Test", Backend: Freedesktop, CallTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer n2.Close()
	if _, err := n2.Send(context.Background(), Notification{Title: "x"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("hung server: got %v", err)
	}
}

// TestBound checks which deadline bound gives a call, without waiting.
func TestBound(t *testing.T) {
	far := time.Now().Add(time.Hour)
	withDeadline, cancel := context.WithDeadline(context.Background(), far)
	defer cancel()
	for _, c := range []struct {
		name    string
		ctx     context.Context
		timeout time.Duration
		want    time.Duration // 0: no deadline; -1: the caller's
	}{
		{"zero is the default", context.Background(), 0, DefaultCallTimeout},
		{"negative is no bound", context.Background(), -1, 0},
		{"set", context.Background(), time.Minute, time.Minute},
		{"caller's kept", withDeadline, time.Minute, -1},
		{"caller's kept, zero", withDeadline, 0, -1},
	} {
		before := time.Now()
		ctx, cancel := (&Notifier{timeout: c.timeout}).bound(c.ctx)
		dl, ok := ctx.Deadline()
		cancel()
		switch {
		case c.want == 0:
			if ok {
				t.Errorf("%s: deadline %v", c.name, dl)
			}
		case c.want < 0:
			if !dl.Equal(far) {
				t.Errorf("%s: deadline %v, want %v", c.name, dl, far)
			}
		default:
			if !ok || dl.Before(before.Add(c.want)) || dl.After(time.Now().Add(c.want)) {
				t.Errorf("%s: deadline %v (%v), want %v from now", c.name, dl, ok, c.want)
			}
		}
	}
}

// TestNilOptions checks that New(ctx, nil) means all defaults.
func TestNilOptions(t *testing.T) {
	startBus(t)
	if _, err := New(context.Background(), nil); err != ErrUnavailable {
		t.Errorf("no server: got %v", err)
	}
	newFakeServer(t)
	n, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	// Nil options bound calls by DefaultCallTimeout (#222).
	before := time.Now()
	ctx, cancel := n.bound(context.Background())
	defer cancel()
	dl, ok := ctx.Deadline()
	if !ok || dl.Before(before.Add(DefaultCallTimeout)) || dl.After(time.Now().Add(DefaultCallTimeout)) {
		t.Errorf("nil options gave deadline %v (%v), want %v from now", dl, ok, DefaultCallTimeout)
	}
}

// TestNewCanceledContext checks that ctx bounds New's setup calls.
func TestNewCanceledContext(t *testing.T) {
	startBus(t)
	newFakeServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n, err := New(ctx, &Options{Backend: Freedesktop}); err == nil {
		n.Close()
		t.Error("New with a canceled context succeeded")
	}
}

// TestNewStuckServer checks that New with a context that has no
// deadline stops on a server that never answers, after CallTimeout, for
// both backends, and that a stuck portal does not stop the freedesktop
// fallback from being tried.
func TestNewStuckServer(t *testing.T) {
	startBus(t)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	release := make(chan struct{})
	var once sync.Once
	unstick := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unstick) // runs before bus.Close
	var hang atomic.Bool
	hang.Store(true)
	bus.Export(fdPath, fdIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetCapabilities": {Out: "as", Call: func(*dbus.Message, []any) ([]any, error) {
			if hang.Load() {
				<-release
			}
			return []any{[]string{"body"}}, nil
		}},
	}})
	if r, err := bus.RequestName(context.Background(), fdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}

	// The test's own limit only keeps a regression from hanging the run.
	limit := testutil.Scale(30 * time.Second)
	run := func(o *Options) (*Notifier, error) {
		type res struct {
			n   *Notifier
			err error
		}
		ch := make(chan res, 1)
		go func() {
			n, err := New(context.Background(), o)
			ch <- res{n, err}
		}()
		select {
		case r := <-ch:
			return r.n, r.err
		case <-time.After(limit):
			t.Fatalf("New(Background, %+v) still blocked after %v", *o, limit)
		}
		return nil, nil
	}
	for _, b := range []Backend{Freedesktop, ""} {
		n, err := run(&Options{AppName: "Test", Backend: b, CallTimeout: 50 * time.Millisecond})
		if err == nil {
			n.Close()
			t.Fatalf("backend %q: New on a stuck server succeeded", b)
		}
	}

	// A working server answers within the bound.
	hang.Store(false)
	unstick() // let the calls stuck above finish
	n, err := run(&Options{AppName: "Test", Backend: Freedesktop, CallTimeout: testutil.Scale(10 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	n.Close()
}

// stuckFreedesktop serves GetCapabilities but never replies until the
// test ends.
func stuckFreedesktop(t *testing.T) {
	t.Helper()
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); bus.Close() }) // release runs first
	bus.Export(fdPath, fdIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetCapabilities": {Out: "as", Call: func(*dbus.Message, []any) ([]any, error) {
			<-release
			return []any{[]string{"body"}}, nil
		}},
	}})
	if r, err := bus.RequestName(context.Background(), fdName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}
}

func workingPortal(t *testing.T) {
	t.Helper()
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	bus.Export(portalPath, portalIface, &dbus.Interface{
		Methods: map[string]dbus.Method{
			"AddNotification": {In: "sa{sv}", Call: func(*dbus.Message, []any) ([]any, error) { return nil, nil }},
		},
		Props: map[string]dbus.Prop{"version": {Sig: "u", Get: func() any { return uint32(2) }}},
	})
	if r, err := bus.RequestName(context.Background(), portalName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}
}

// TestNewSetupBoundPerAttempt checks that with a zero CallTimeout and no
// deadline, a stuck freedesktop server costs one short setup bound (not
// DefaultCallTimeout) before the portal fallback gets its own (V1).
func TestNewSetupBoundPerAttempt(t *testing.T) {
	startBus(t)
	stuckFreedesktop(t)
	workingPortal(t)
	old := setupTimeout
	setupTimeout = 300 * time.Millisecond
	t.Cleanup(func() { setupTimeout = old })
	start := time.Now()
	n, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if n.Backend() != Portal {
		t.Errorf("backend %v, want portal", n.Backend())
	}
	if d := time.Since(start); d > DefaultCallTimeout {
		t.Errorf("New took %v, more than DefaultCallTimeout", d)
	}
}

// TestInheritedSnap checks that a $SNAP inherited from a Snap terminal
// does not prefer the portal, and that a program inside $SNAP does.
func TestInheritedSnap(t *testing.T) {
	startBus(t)
	newFakeServer(t)
	workingPortal(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for snap, want := range map[string]Backend{"/snap/term/3": Freedesktop, filepath.Dir(exe): Portal} {
		if want == Portal && runtime.GOOS != "linux" {
			continue
		}
		t.Setenv("SNAP", snap)
		n, err := New(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		n.Close()
		if n.Backend() != want {
			t.Errorf("SNAP=%s: backend %v, want %v", snap, n.Backend(), want)
		}
	}
}

// TestNewDeadlineCoversFallback checks that a ctx deadline covers all of
// New, so a stuck first backend leaves the fallback nothing.
func TestNewDeadlineCoversFallback(t *testing.T) {
	startBus(t)
	stuckFreedesktop(t)
	workingPortal(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	n, err := New(ctx, nil)
	if err == nil {
		n.Close()
		t.Fatal("New succeeded past its ctx deadline")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err %v, want it to wrap DeadlineExceeded", err)
	}
}

// TestNewCanceledContextErr checks that New returns ctx.Err() wrapped, as
// tray.New does (V3).
func TestNewCanceledContextErr(t *testing.T) {
	startBus(t)
	newFakeServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n, err := New(ctx, nil)
	if err == nil {
		n.Close()
		t.Fatal("New with a canceled context succeeded")
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
		t.Errorf("err %v, want context.Canceled and not ErrUnavailable", err)
	}
}
