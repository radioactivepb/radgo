package ibus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/ibus/ibustest"
)

// harness is a Client on a fake daemon on a private bus.
type harness struct {
	t    *testing.T
	addr string
	d    *ibustest.Daemon
	c    *Client
	wake chan struct{}
	evs  []Event
}

func newHarness(t *testing.T, opts Options, fopts ibustest.Options, target func(addr string) Target) *harness {
	t.Helper()
	h := &harness{t: t, addr: ibustest.StartBus(t), wake: make(chan struct{}, 1)}
	d, err := ibustest.New(h.addr, fopts)
	if err != nil {
		t.Fatal(err)
	}
	h.d = d
	t.Cleanup(func() { d.Close() })
	opts.Wake = func() {
		select {
		case h.wake <- struct{}{}:
		default:
		}
	}
	tg := Target{Addr: h.addr, From: "test"}
	if target != nil {
		tg = target(h.addr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := ConnectTarget(ctx, tg, opts)
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	t.Cleanup(func() { c.Close() })
	return h
}

// until drains events until done says so or 5 s pass, and returns all
// events seen so far.
func (h *harness) until(done func([]Event) bool) []Event {
	h.t.Helper()
	end := time.After(5 * time.Second)
	for {
		h.evs = h.c.Events(h.evs)
		if done(h.evs) {
			return h.evs
		}
		select {
		case <-h.wake:
		case <-end:
			h.t.Fatalf("timed out; events so far: %+v", h.evs)
		}
	}
}

func hasReply(tok Token) func([]Event) bool {
	return func(evs []Event) bool {
		for _, e := range evs {
			if e.Kind == Reply && e.Token == tok || e.Kind == Closed {
				return true
			}
		}
		return false
	}
}

func hasKind(k Kind) func([]Event) bool {
	return func(evs []Event) bool {
		for _, e := range evs {
			if e.Kind == k {
				return true
			}
		}
		return false
	}
}

// TestReplyAfterEarlierSignal is design note B1: the daemon sends a key's
// CommitText before the answer to its ProcessKeyEvent, and the Client
// must hand them over in that order. sys/dbus.Client got this wrong
// 1985 times in 2000 (Fable review, #47 comment 6519).
func TestReplyAfterEarlierSignal(t *testing.T) {
	h := newHarness(t, Options{CallTimeout: 5 * time.Second}, ibustest.Options{}, nil)
	h.d.OnKey(func(ctx *ibustest.Context, keyval, _, _ uint32) bool {
		ctx.Commit(fmt.Sprint(keyval))
		return true
	})
	const n = 400
	// One at a time, as the key FIFO sends them.
	for i := range n / 2 {
		tok, err := h.c.ProcessKey(uint32(i), 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		h.until(hasReply(tok))
	}
	// And pipelined, 40 at a time.
	for i := n / 2; i < n; i += 40 {
		var last Token
		for j := i; j < i+40; j++ {
			tok, err := h.c.ProcessKey(uint32(j), 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			last = tok
		}
		h.until(hasReply(last))
	}
	var want []string
	for i := range n {
		want = append(want, fmt.Sprintf("commit %d", i), fmt.Sprintf("reply %d true", i+1))
	}
	var got []string
	for _, e := range h.evs {
		switch e.Kind {
		case Commit:
			got = append(got, "commit "+e.Text)
		case Reply:
			got = append(got, fmt.Sprintf("reply %d %v", e.Token, e.Handled))
		default:
			t.Fatalf("unexpected event %+v", e)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				t.Fatalf("event %d is %q, want %q (of %d events)", i, got[i], want[i], len(got))
			}
		}
		t.Fatalf("got %d events, want %d", len(got), len(want))
	}
}

// TestReplyBeforeSerialNoted: the answer is read while the writer has not
// yet noted the call's serial; it must still be matched.
func TestReplyBeforeSerialNoted(t *testing.T) {
	h := newHarness(t, Options{CallTimeout: 5 * time.Second}, ibustest.Options{}, nil)
	testAfterSend = func() { time.Sleep(30 * time.Millisecond) }
	defer func() { testAfterSend = nil }()
	tok, err := h.c.FocusIn()
	if err != nil {
		t.Fatal(err)
	}
	evs := h.until(hasReply(tok))
	if len(evs) != 1 || evs[0].Kind != Reply || evs[0].Token != tok {
		t.Fatalf("events %+v", evs)
	}
}

func TestConnectAndCalls(t *testing.T) {
	h := newHarness(t, Options{ClientName: "radui-test"}, ibustest.Options{}, nil)
	ctxs := h.d.Contexts()
	if len(ctxs) != 1 || h.c.Path() != ctxs[0].Path {
		t.Fatalf("contexts %v, client path %q", ctxs, h.c.Path())
	}
	if h.c.Owner() != h.d.Name() {
		t.Errorf("owner %q, want the fake's unique name %q", h.c.Owner(), h.d.Name())
	}
	var last Token
	for _, f := range []func() (Token, error){
		h.c.FocusIn,
		func() (Token, error) { return h.c.SetCursorLocation(10, -20, 2, 18) },
		func() (Token, error) { return h.c.ProcessKey(0x6e, 49, ReleaseMask|4) },
		h.c.Reset,
		func() (Token, error) { return h.c.SetCapabilities(CapPreeditText) },
		h.c.FocusOut,
	} {
		tok, err := f()
		if err != nil {
			t.Fatal(err)
		}
		last = tok
	}
	evs := h.until(hasReply(last))
	var methods []string
	for _, e := range evs {
		if e.Kind != Reply || e.Err != nil {
			t.Fatalf("unexpected event %+v", e)
		}
		methods = append(methods, e.Method)
	}
	if got, want := strings.Join(methods, " "), "FocusIn SetCursorLocation ProcessKeyEvent Reset SetCapabilities FocusOut"; got != want {
		t.Errorf("replies %q, want %q", got, want)
	}
	var calls []string
	for _, c := range h.d.Calls() {
		calls = append(calls, fmt.Sprint(c.Member, c.Args))
	}
	want := []string{
		"CreateInputContext[radui-test]",
		"SetCapabilities[9]",
		"FocusIn[]",
		"SetCursorLocation[10 -20 2 18]",
		fmt.Sprintf("ProcessKeyEvent[110 49 %d]", ReleaseMask|4),
		"Reset[]",
		"SetCapabilities[1]",
		"FocusOut[]",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestSignals(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, nil)
	h.d.OnKey(func(ctx *ibustest.Context, _, _, _ uint32) bool {
		ctx.Preedit("かな", 1, true)
		ctx.Preedit("かな", 7, true) // cursor past the end: clamped
		ctx.HidePreedit()
		ctx.ShowPreedit()
		ctx.Preedit("", 0, false)
		// Malformed: all dropped.
		ctx.Emit("CommitText", "s", "plain string")
		ctx.Emit("CommitText", "v", dbus.Variant{Sig: "(sa{sv}sv)", Value: []any{"IBusAttrList", map[string]any{}, "x",
			dbus.Variant{Sig: "u", Value: uint32(0)}}})
		ctx.Emit("UpdatePreeditText", "vu", ibustest.Text("x"), uint32(0))
		ctx.Emit("ForwardKeyEvent", "uu", uint32(1), uint32(2))
		ctx.Commit(strings.Repeat("x", MaxText+1))
		ctx.Emit("DeleteSurroundingText", "iu", int32(-1), uint32(1)) // slice 4
		ctx.Commit("仮名")
		ctx.Forward(0xff08, 0, 0)
		ctx.Forward(0xff0d, 28, ReleaseMask)
		return true
	})
	tok, err := h.c.ProcessKey('k', 37, 0)
	if err != nil {
		t.Fatal(err)
	}
	evs := h.until(hasReply(tok))
	want := []Event{
		{Kind: Preedit, Text: "かな", Cursor: 3, Visible: true},
		{Kind: Preedit, Text: "かな", Cursor: 6, Visible: true},
		{Kind: HidePreedit},
		{Kind: ShowPreedit},
		{Kind: Preedit},
		{Kind: Commit, Text: "仮名"},
		{Kind: Forward, Keyval: 0xff08},
		{Kind: Forward, Keyval: 0xff0d, Keycode: 28, State: ReleaseMask},
		{Kind: Reply, Token: tok, Method: "ProcessKeyEvent", Handled: true},
	}
	if fmt.Sprint(evs) != fmt.Sprint(want) {
		t.Errorf("events:\n%+v\nwant:\n%+v", evs, want)
	}
}

// TestSignalFromOtherSender is N4: on the session bus only the daemon
// that created the context is listened to.
func TestSignalFromOtherSender(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, nil)
	network, a, _ := dbus.ParseAddress(h.addr)
	conn, err := dbus.DialAddr(network, a)
	if err != nil {
		t.Fatal(err)
	}
	other := dbus.NewClient(conn)
	defer other.Close()
	if err := other.Emit(h.c.Path(), contextIface, "CommitText", "v", ibustest.Text("forged")); err != nil {
		t.Fatal(err)
	}
	// A round trip through the bus after the forged signal: the bus
	// delivers in order per sender, so wait for the real one.
	h.d.OnKey(func(ctx *ibustest.Context, _, _, _ uint32) bool { ctx.Commit("real"); return false })
	// Let the forged signal reach the client first.
	time.Sleep(50 * time.Millisecond)
	tok, _ := h.c.ProcessKey('a', 30, 0)
	evs := h.until(hasReply(tok))
	for _, e := range evs {
		if e.Kind == Commit && e.Text != "real" {
			t.Errorf("took a commit from another sender: %+v", e)
		}
	}
	if evs[0].Kind != Commit || evs[0].Text != "real" {
		t.Errorf("events %+v", evs)
	}
}

func TestPortal(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{Portal: true, NoIBus: true}, func(string) Target {
		return Target{Portal: true, From: "portal"}
	})
	tok, err := h.c.FocusIn()
	if err != nil {
		t.Fatal(err)
	}
	h.until(hasReply(tok))
	calls := h.d.Calls()
	if len(calls) != 3 || calls[0].Member != "CreateInputContext" || calls[2].Member != "FocusIn" {
		t.Errorf("calls %+v", calls)
	}
}

// TestPortalNotOwned: outside a sandbox an unowned portal name is not
// called (calling it would start ibus-portal by activation).
func TestPortalNotOwned(t *testing.T) {
	ibustest.StartBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := ConnectTarget(ctx, Target{Portal: true}, Options{})
	if !errors.Is(err, errNoPortal) {
		t.Fatalf("err = %v, want errNoPortal", err)
	}
}

func TestConnectDiscovery(t *testing.T) {
	addr := ibustest.StartBus(t)
	d, err := ibustest.New(addr, ibustest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	connect := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c, err := Connect(ctx, Options{})
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
	t.Run("IBUS_ADDRESS", func(t *testing.T) {
		t.Setenv("IBUS_ADDRESS", addr)
		connect()
	})
	t.Run("address file", func(t *testing.T) {
		t.Setenv("IBUS_ADDRESS", "")
		f := filepath.Join(t.TempDir(), "addr")
		if err := os.WriteFile(f, []byte("# comment\nIBUS_ADDRESS="+addr+"\nIBUS_DAEMON_PID=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("IBUS_ADDRESS_FILE", f)
		connect()
	})
	t.Run("stale address then nothing", func(t *testing.T) {
		t.Setenv("IBUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "gone"))
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := Connect(ctx, Options{})
		if err == nil || !errors.Is(err, errNoPortal) {
			t.Fatalf("err = %v, want both targets to fail", err)
		}
	})
}

// TestConnectLimit: a daemon that never answers CreateInputContext
// costs Start's limit and no more, and Start itself returns at once.
func TestConnectLimit(t *testing.T) {
	addr := ibustest.StartBus(t)
	d, err := ibustest.New(addr, ibustest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	d.OnCreate(func() { <-release })
	defer d.Close()
	defer close(release)
	t.Setenv("IBUS_ADDRESS", addr)
	type result struct {
		c   *Client
		err error
	}
	res := make(chan result, 1)
	start := time.Now()
	Start(200*time.Millisecond, Options{}, func(c *Client, err error) { res <- result{c, err} })
	if el := time.Since(start); el > 50*time.Millisecond {
		t.Errorf("Start took %v", el)
	}
	select {
	case r := <-res:
		el := time.Since(start)
		if r.err == nil || !errors.Is(r.err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want a deadline error", r.err)
		}
		if r.c != nil {
			r.c.Close()
		}
		if el < 150*time.Millisecond || el > 1500*time.Millisecond {
			t.Errorf("connect gave up after %v, want about 200ms", el)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start never called back")
	}
}

// TestKeyTimeout is S5: an unanswered key ends the connection after
// CallTimeout, so no late answer or commit can follow.
func TestKeyTimeout(t *testing.T) {
	h := newHarness(t, Options{CallTimeout: 100 * time.Millisecond}, ibustest.Options{}, nil)
	release := make(chan struct{})
	h.d.OnKey(func(ctx *ibustest.Context, _, _, _ uint32) bool {
		<-release
		ctx.Commit("late")
		return true
	})
	defer close(release)
	start := time.Now()
	if _, err := h.c.ProcessKey('a', 30, 0); err != nil {
		t.Fatal(err)
	}
	evs := h.until(hasKind(Closed))
	el := time.Since(start)
	if len(evs) != 1 || !errors.Is(evs[0].Err, ErrTimeout) {
		t.Fatalf("events %+v, want one Closed with ErrTimeout", evs)
	}
	if el < 90*time.Millisecond || el > 2*time.Second {
		t.Errorf("timed out after %v, want about 100ms", el)
	}
	if _, err := h.c.FocusIn(); !errors.Is(err, ErrTimeout) {
		t.Errorf("call after timeout: %v", err)
	}
	select {
	case <-h.c.Done():
	default:
		t.Error("Done not closed")
	}
}

// TestAnyCallTimeout is S6: an unanswered call of any kind is a hung
// daemon, not only a key.
func TestAnyCallTimeout(t *testing.T) {
	h := newHarness(t, Options{CallTimeout: 100 * time.Millisecond}, ibustest.Options{}, nil)
	release := make(chan struct{})
	h.d.OnCall(func(_ *ibustest.Context, member string) {
		if member == "SetCursorLocation" {
			<-release
		}
	})
	defer close(release)
	tok, _ := h.c.FocusIn()
	h.until(hasReply(tok))
	h.c.SetCursorLocation(1, 2, 3, 4)
	evs := h.until(hasKind(Closed))
	if last := evs[len(evs)-1]; !errors.Is(last.Err, ErrTimeout) {
		t.Fatalf("events %+v", evs)
	}
}

// TestCallsNeverBlock is S6: with the daemon stuck, calls return at once
// and too many of them end the connection rather than wait.
func TestCallsNeverBlock(t *testing.T) {
	h := newHarness(t, Options{CallTimeout: 10 * time.Second}, ibustest.Options{}, nil)
	release := make(chan struct{})
	h.d.OnKey(func(*ibustest.Context, uint32, uint32, uint32) bool { <-release; return false })
	defer close(release)
	start := time.Now()
	var err error
	for i := 0; i < 2*maxPending && err == nil; i++ {
		_, err = h.c.ProcessKey(uint32(i), 0, 0)
	}
	if el := time.Since(start); el > time.Second {
		t.Errorf("calls took %v", el)
	}
	if !errors.Is(err, ErrOverflow) {
		t.Fatalf("err = %v, want ErrOverflow", err)
	}
	evs := h.until(hasKind(Closed))
	if last := evs[len(evs)-1]; !errors.Is(last.Err, ErrOverflow) {
		t.Fatalf("events %+v", evs)
	}
}

func TestInboxOverflow(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, nil)
	h.d.OnKey(func(ctx *ibustest.Context, _, _, _ uint32) bool {
		for range maxInbox + 10 {
			ctx.Commit("x")
		}
		return true
	})
	h.c.ProcessKey('a', 30, 0)
	<-h.c.Done() // not draining
	evs := h.c.Events(nil)
	if len(evs) != maxInbox+1 || evs[maxInbox].Kind != Closed || !errors.Is(evs[maxInbox].Err, ErrOverflow) {
		t.Fatalf("%d events, last %+v", len(evs), evs[len(evs)-1])
	}
}

func TestDaemonGone(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, nil)
	h.d.Close()
	evs := h.until(hasKind(Closed))
	if !errors.Is(evs[len(evs)-1].Err, ErrGone) {
		t.Fatalf("events %+v, want Closed with ErrGone", evs)
	}
}

func TestTooLargeMessage(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, nil)
	h.d.OnKey(func(ctx *ibustest.Context, _, _, _ uint32) bool {
		ctx.Commit(strings.Repeat("y", maxMessage+1)) // skipped by Conn
		ctx.Commit("after")
		return true
	})
	tok, _ := h.c.ProcessKey('a', 30, 0)
	evs := h.until(hasReply(tok))
	if len(evs) != 2 || evs[0].Text != "after" || !evs[1].Handled {
		t.Fatalf("events %+v", evs)
	}
}

func TestCloseAddsNoEvent(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, nil)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); h.c.Close() }()
	wg.Wait()
	if evs := h.c.Events(nil); len(evs) != 0 {
		t.Errorf("events after Close: %+v", evs)
	}
	if _, err := h.c.FocusIn(); !errors.Is(err, ErrClosed) {
		t.Errorf("call after Close: %v", err)
	}
	if err := h.c.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

// TestCursorLocationCoalesced is #47 comment 6532 S4: a loop of
// SetCursorLocation against a daemon that answers at once used to stop at
// call 66 with ErrOverflow, because the caller filled the writer's queue
// faster than it was emptied. Unsent calls are now coalesced, and the
// daemon ends up with the last rectangle.
func TestCursorLocationCoalesced(t *testing.T) {
	h := newHarness(t, Options{CallTimeout: 5 * time.Second}, ibustest.Options{}, nil)
	const n = 5000
	for i := range n {
		if _, err := h.c.SetCursorLocation(int32(i), 1, 2, 3); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	tok, err := h.c.FocusIn()
	if err != nil {
		t.Fatal(err)
	}
	evs := h.until(hasReply(tok))
	for _, e := range evs {
		if e.Kind != Reply || e.Err != nil {
			t.Fatalf("event %+v", e)
		}
	}
	var last []any
	sent := 0
	for _, c := range h.d.Calls() {
		if c.Member == "SetCursorLocation" {
			last, sent = c.Args, sent+1
		}
	}
	if fmt.Sprint(last) != fmt.Sprint([]any{int32(n - 1), int32(1), int32(2), int32(3)}) {
		t.Fatalf("last SetCursorLocation %v", last)
	}
	t.Logf("%d calls, %d sent", n, sent)
}

// TestNonSessionBus runs the branch for ibus-daemon's own bus: the
// address is not the session bus, so senders are not checked and no
// NameOwnerChanged match is made (#47 comment 6532 S5, N7). When the
// daemon leaves, the next call's ServiceUnknown answer ends the
// connection with ErrGone; it used to give a Reply with that error for
// ever.
func TestNonSessionBus(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, func(addr string) Target {
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/radui-ibus-test")
		return Target{Addr: addr, From: "test"}
	})
	if h.c.Owner() != "" || h.c.session {
		t.Fatalf("owner %q, session %v: the session-bus branch ran", h.c.Owner(), h.c.session)
	}
	h.d.OnKey(func(ctx *ibustest.Context, _, _, _ uint32) bool { ctx.Commit("x"); return true })
	tok, _ := h.c.ProcessKey('a', 30, 0)
	evs := h.until(hasReply(tok))
	if len(evs) != 2 || evs[0].Kind != Commit || evs[0].Text != "x" || !evs[1].Handled {
		t.Fatalf("events %+v", evs)
	}
	h.d.Close()
	// No NameOwnerChanged on this branch: the connection stays up until
	// a call is answered by the bus instead of the daemon.
	tok, err := h.c.ProcessKey('b', 48, 0)
	if err != nil {
		t.Fatal(err)
	}
	evs = h.until(hasKind(Closed))
	if last := evs[len(evs)-1]; !errors.Is(last.Err, ErrGone) {
		t.Fatalf("events %+v, want Closed with ErrGone", evs)
	}
	for _, e := range evs {
		if e.Kind == Reply && e.Token == tok {
			t.Fatalf("the ServiceUnknown answer came out as a Reply: %+v", e)
		}
	}
}

// TestCallToClientAnswered is #47 comment 6532 N1: a method call to the
// client's own name is answered with UnknownMethod at once instead of
// leaving its caller to wait out its timeout.
func TestCallToClientAnswered(t *testing.T) {
	h := newHarness(t, Options{}, ibustest.Options{}, nil)
	calls := h.d.Calls()
	if len(calls) == 0 || calls[0].Sender == "" {
		t.Fatalf("calls %+v", calls)
	}
	network, a, err := dbus.ParseAddress(h.addr)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dbus.DialAddr(network, a)
	if err != nil {
		t.Fatal(err)
	}
	other := dbus.NewClient(conn)
	defer other.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	_, err = other.Call(ctx, calls[0].Sender, "/", "org.freedesktop.DBus.Peer", "Ping", "")
	var ce *dbus.CallError
	if !errors.As(err, &ce) || ce.Name != unknownMethod {
		t.Fatalf("Ping answered %v after %v, want %s", err, time.Since(start), unknownMethod)
	}
	if h.c.Err() != nil {
		t.Fatalf("client ended: %v", h.c.Err())
	}
}
