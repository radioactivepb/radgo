package dbus

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

func client(t *testing.T) *Client {
	t.Helper()
	c, err := SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestClient(t *testing.T) {
	startBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	srv, cli := client(t), client(t)

	var volume atomic.Int32 // set on the client goroutine, read by the test
	volume.Store(5)
	srv.Export("/test/obj", "test.Iface", &Interface{
		Methods: map[string]Method{
			"Add": {In: "ii", Out: "i", Call: func(m *Message, a []any) ([]any, error) {
				return []any{a[0].(int32) + a[1].(int32)}, nil
			}},
			"Fail": {In: "", Out: "", Call: func(*Message, []any) ([]any, error) {
				return nil, &CallError{Name: "test.Error.Nope", Message: "no"}
			}},
			// A handler that makes a call of its own must not deadlock.
			"Nested": {In: "", Out: "b", Call: func(*Message, []any) ([]any, error) {
				ok, err := srv.NameHasOwner(ctx, "test.Service")
				return []any{ok}, err
			}},
		},
		Props: map[string]Prop{
			"Volume": {Sig: "i", Get: func() any { return volume.Load() }, Set: func(v any) error {
				x, ok := v.(int32)
				if !ok {
					return errors.New("want int32")
				}
				volume.Store(x)
				return nil
			}},
			"Name": {Sig: "s", Get: func() any { return "radlib" }},
		},
		Signals: map[string]string{"Changed": "s"},
	})
	if r, err := srv.RequestName(ctx, "test.Service", NameFlagDoNotQueue); err != nil || r != NameReplyPrimaryOwner {
		t.Fatalf("RequestName %v %v", r, err)
	}

	vs, err := cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Add", "ii", int32(2), int32(40))
	if err != nil || vs[0] != int32(42) {
		t.Fatalf("Add: %v %v", vs, err)
	}
	_, err = cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Fail", "")
	var ce *CallError
	if !errors.As(err, &ce) || ce.Name != "test.Error.Nope" || ce.Message != "no" {
		t.Fatalf("Fail: %v", err)
	}
	if _, err := cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Add", "s", "x"); err == nil {
		t.Error("wrong signature accepted")
	}
	if _, err := cli.Call(ctx, "test.Service", "/nope", "test.Iface", "Add", "ii", int32(1), int32(1)); !NoService(err) {
		t.Errorf("unknown object: %v", err)
	}
	if _, err := cli.Call(ctx, "test.Nobody", "/", "x.y", "Z", ""); !NoService(err) {
		t.Errorf("unknown service: %v", err)
	}
	if vs, err := cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Nested", ""); err != nil || vs[0] != true {
		t.Errorf("Nested: %v %v", vs, err)
	}

	if v, err := cli.GetProperty(ctx, "test.Service", "/test/obj", "test.Iface", "Volume"); err != nil || v != int32(5) {
		t.Errorf("Get: %v %v", v, err)
	}
	if err := cli.SetProperty(ctx, "test.Service", "/test/obj", "test.Iface", "Volume", int32(9)); err != nil || volume.Load() != 9 {
		t.Errorf("Set: %v %d", err, volume.Load())
	}
	if err := cli.SetProperty(ctx, "test.Service", "/test/obj", "test.Iface", "Name", "x"); err == nil {
		t.Error("read-only property set")
	}
	all, err := cli.GetAllProperties(ctx, "test.Service", "/test/obj", "test.Iface")
	if err != nil || all["Name"] != "radlib" || all["Volume"] != int32(9) {
		t.Errorf("GetAll: %v %v", all, err)
	}

	vs, err = cli.Call(ctx, "test.Service", "/test", "org.freedesktop.DBus.Introspectable", "Introspect", "")
	if err != nil || !strings.Contains(vs[0].(string), `<node name="obj"/>`) {
		t.Errorf("Introspect parent: %v %v", vs, err)
	}
	vs, err = cli.Call(ctx, "test.Service", "/test/obj", "org.freedesktop.DBus.Introspectable", "Introspect", "")
	if err != nil || !strings.Contains(vs[0].(string), `<method name="Add"><arg type="i" direction="in"/><arg type="i" direction="in"/><arg type="i" direction="out"/></method>`) ||
		!strings.Contains(vs[0].(string), `<property name="Volume" type="i" access="readwrite"/>`) {
		t.Errorf("Introspect: %v %v", vs, err)
	}

	got := make(chan string, 4)
	stop, err := cli.Subscribe(ctx, Match{Sender: "test.Service", Iface: "test.Iface", Member: "Changed"}, func(m *Message) {
		got <- m.Decoder().Str()
	})
	if err != nil {
		t.Fatal(err)
	}
	// A signal from someone else with the same interface is not ours.
	other := client(t)
	other.Emit("/test/obj", "test.Iface", "Changed", "s", "impostor")
	srv.Emit("/test/obj", "test.Iface", "Changed", "s", "hello")
	select {
	case s := <-got:
		if s != "hello" {
			t.Errorf("signal %q", s)
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("no signal")
	}
	pc := make(chan map[string]any, 1)
	cli.Subscribe(ctx, Match{Path: "/test/obj", Iface: "org.freedesktop.DBus.Properties", Member: "PropertiesChanged", Arg0: "test.Iface"}, func(m *Message) {
		vs, _ := m.Values()
		pc <- vs[1].(map[string]any)
	})
	srv.EmitPropertiesChanged("/test/obj", "test.Iface", map[string]any{"Volume": int32(3)}, nil)
	select {
	case m := <-pc:
		if m["Volume"] != int32(3) {
			t.Errorf("PropertiesChanged %v", m)
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("no PropertiesChanged")
	}
	stop()

	srv.Close()
	if _, err := srv.Call(ctx, "test.Service", "/", "a.b", "C", ""); err != ErrClosed {
		t.Errorf("call after close: %v", err)
	}
}

func TestClientFiles(t *testing.T) {
	startBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	srv, cli := client(t), client(t)
	if !srv.Conn().CanPassFiles() {
		t.Skip("bus refuses file descriptors")
	}
	srv.Export("/fd", "test.FD", &Interface{Methods: map[string]Method{
		// Open returns the read end of a pipe holding "hello".
		"Open": {Out: "h", Call: func(*Message, []any) ([]any, error) {
			r, w, err := os.Pipe()
			if err != nil {
				return nil, err
			}
			w.WriteString("hello")
			w.Close()
			return []any{r}, nil // the Client closes r after replying
		}},
		// Write writes to the file it is given.
		"Write": {In: "hs", Call: func(_ *Message, a []any) ([]any, error) {
			f := a[0].(*os.File)
			defer f.Close()
			_, err := f.WriteString(a[1].(string))
			return nil, err
		}},
	}})
	vs, err := cli.Call(ctx, srv.Name(), "/fd", "test.FD", "Open", "")
	if err != nil {
		t.Fatal(err)
	}
	f := vs[0].(*os.File)
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "hello" {
		t.Errorf("read %q", b)
	}
	r, w, _ := os.Pipe()
	if _, err := cli.Call(ctx, srv.Name(), "/fd", "test.FD", "Write", "hs", w, "back"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	b, _ = io.ReadAll(r)
	if string(b) != "back" {
		t.Errorf("wrote %q", b)
	}
}

// TestReplySpoof checks that a reply from a peer other than the one
// called is not taken as the answer: another connection on the bus may
// send a method return with any reply serial.
func TestReplySpoof(t *testing.T) {
	startBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	srv, cli := client(t), client(t)
	release := make(chan struct{})
	srv.Export("/slow", "test.Slow", &Interface{Methods: map[string]Method{
		"Wait": {Out: "s", Call: func(*Message, []any) ([]any, error) {
			<-release
			return []any{"genuine"}, nil
		}},
	}})
	attacker := dial(t)
	go attacker.Drain()
	// Calls to a well-known name are checked once a subscription follows
	// its owner; others are not (see Call).
	if r, err := srv.RequestName(ctx, "test.Followed", NameFlagDoNotQueue); err != nil || r != NameReplyPrimaryOwner {
		t.Fatalf("RequestName %v %v", r, err)
	}
	stop, err := cli.Subscribe(ctx, Match{Sender: "test.Followed", Member: "Nothing"}, func(*Message) {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for _, dest := range []string{srv.Name(), "org.freedesktop.DBus", "test.Followed"} {
		t.Run(dest, func(t *testing.T) {
			done := make(chan []any, 1)
			go func() {
				var vs []any
				var err error
				if dest == "org.freedesktop.DBus" {
					// The bus answers at once, so spoof before it can: a
					// call it never answers is enough to test matching.
					vs, err = cli.Call(ctx, dest, "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetNameOwner", "s", srv.Name())
				} else {
					vs, err = cli.Call(ctx, dest, "/slow", "test.Slow", "Wait", "")
				}
				if err != nil {
					t.Error(err)
				}
				done <- vs
			}()
			// Guess the serial: the Client's calls so far are few.
			for s := uint32(1); s < 64; s++ {
				attacker.ReplyValues(&Message{Serial: s, Sender: cli.Name()}, "s", "spoofed")
			}
			time.Sleep(100 * time.Millisecond)
			if dest != "org.freedesktop.DBus" {
				release <- struct{}{}
			}
			select {
			case vs := <-done:
				if len(vs) == 1 && vs[0] == "spoofed" {
					t.Fatalf("reply from %s accepted for a call to %s", attacker.Name, dest)
				}
			case <-ctx.Done():
				t.Fatal("no reply")
			}
		})
	}
}

// TestDroppedFilesClosed checks that descriptors sent with messages the
// Client does not hand to anyone are closed, so a peer cannot use up the
// process's descriptors.
func TestDroppedFilesClosed(t *testing.T) {
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip("no /proc/self/fd")
	}
	startBus(t)
	cli := client(t)
	if !cli.Conn().CanPassFiles() {
		t.Skip("bus refuses file descriptors")
	}
	cli.Export("/obj", "test.Obj", &Interface{Methods: map[string]Method{"Take": {In: "h", Call: func(_ *Message, a []any) ([]any, error) {
		a[0].(*os.File).Close()
		return nil, nil
	}}}})
	peer := dial(t)
	open := func() int {
		des, _ := os.ReadDir("/proc/self/fd")
		return len(des)
	}
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Let the connections settle, then count.
	ping := func() {
		s, err := peer.CallValues(cli.Name(), "/", "org.freedesktop.DBus.Peer", "Ping", "", false)
		if err != nil {
			t.Fatal(err)
		}
		readUntil(t, peer, "Ping reply", func(m *Message) bool { return m.ReplySerial == s })
	}
	ping()
	before := open()
	for i := 0; i < 20; i++ {
		// Unknown object, unknown method, wrong signature, a Peer method,
		// Properties, and a reply nobody waits for.
		peer.CallValues(cli.Name(), "/nope", "test.Obj", "Take", "h", false, f)
		peer.CallValues(cli.Name(), "/obj", "test.Obj", "Nope", "h", false, f)
		peer.CallValues(cli.Name(), "/obj", "test.Obj", "Take", "hh", false, f, f)
		peer.CallValues(cli.Name(), "/obj", "org.freedesktop.DBus.Peer", "Ping", "h", false, f)
		peer.CallValues(cli.Name(), "/obj", "org.freedesktop.DBus.Properties", "GetAll", "sh", false, "test.Obj", f)
		peer.ReplyValues(&Message{Serial: 1000 + uint32(i), Sender: cli.Name()}, "h", f)
		peer.CallValues(cli.Name(), "/obj", "test.Obj", "Take", "h", false, f) // handled: closed by the handler
	}
	ping()
	if after := open(); after > before+2 {
		t.Fatalf("%d descriptors open before, %d after", before, after)
	}
}

// TestQueueBounded checks that calls arriving faster than a handler
// serves them are refused past maxQueued instead of piling up in memory.
func TestQueueBounded(t *testing.T) {
	// Restored after the Client's cleanup, which runs first.
	old := maxQueued
	t.Cleanup(func() { maxQueued = old })
	maxQueued = 1 << 20
	startBus(t)
	cli := client(t)
	release := make(chan struct{})
	var served atomic.Int32
	cli.Export("/obj", "test.Obj", &Interface{Methods: map[string]Method{"Eat": {In: "ay", Call: func(*Message, []any) ([]any, error) {
		<-release
		served.Add(1)
		return nil, nil
	}}}})
	peer := dial(t)
	big := make([]byte, 200<<10)
	const n = 20
	serials := map[uint32]bool{}
	for i := 0; i < n; i++ {
		s, err := peer.CallValues(cli.Name(), "/obj", "test.Obj", "Eat", "ay", false, big)
		if err != nil {
			t.Fatal(err)
		}
		serials[s] = true
	}
	limited := 0
	readUntil(t, peer, "LimitsExceeded errors", func(m *Message) bool {
		if serials[m.ReplySerial] && m.Type == Error && m.ErrorName == ErrNameLimitsExceeded {
			limited++
		}
		return limited >= n-5
	})
	close(release)
	ok := 0
	readUntil(t, peer, "replies", func(m *Message) bool {
		if serials[m.ReplySerial] && m.Type == MethodReturn {
			ok++
		}
		return ok+limited == n
	})
	if ok == 0 || ok > 5 {
		t.Fatalf("%d calls served, %d refused", ok, limited)
	}
}

// pipeClient returns a Client over an in-memory pipe, and the peer's
// end as a Conn that nothing reads unless the test does.
func pipeClient(t *testing.T) (*Client, *Conn) {
	t.Helper()
	a, b := net.Pipe()
	cli := NewClient(&Conn{conn: a, r: bufio.NewReader(a), fds: &fdQueue{}, Name: ":1.1"})
	peer := &Conn{conn: b, r: bufio.NewReader(b), fds: &fdQueue{}, Name: ":1.2"}
	t.Cleanup(func() { b.Close(); cli.Close() })
	return cli, peer
}

// TestCallWriteDoesNotStallReader checks that a call whose write blocks
// (the bus has stopped reading) does not keep the reader from delivering
// signals: Call used to hold the lock the reader needs across the write.
func TestCallWriteDoesNotStallReader(t *testing.T) {
	cli, peer := pipeClient(t)
	got := make(chan bool, 1)
	cli.mu.Lock()
	cli.subs[cli.nextSub] = &subscription{m: Match{Member: "Tick"}, f: func(*Message) { got <- true }}
	cli.nextSub++
	cli.mu.Unlock()
	go cli.Call(context.Background(), ":1.2", "/", "test.Iface", "Blocked", "")
	time.Sleep(50 * time.Millisecond) // let the call block in its write
	go peer.Emit("/", "test.Iface", "Tick", "", nil)
	select {
	case <-got:
	case <-time.After(testutil.Scale(3 * time.Second)):
		t.Fatal("a blocked write kept the reader from delivering a signal")
	}
}

// TestAwaitKeepsTakenReply checks that a reply the reader has already
// handed over is returned even when the context ends at the same time.
// The final select used to pick at random, returning ctx.Err for a call
// that completed and dropping its reply (and its files, until GC).
func TestAwaitKeepsTakenReply(t *testing.T) {
	c := &Client{replies: map[uint32]*pending{}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var b Msg
	b.Str("done")
	for i := 0; i < 64; i++ {
		ch := make(chan *Message, 1)
		ch <- &Message{Type: MethodReturn, Sig: "s", Body: b.b}
		vs, err := c.await(ctx, 7, ch)
		if err != nil || len(vs) != 1 || vs[0] != "done" {
			t.Fatalf("try %d: %v %v", i, vs, err)
		}
	}
	// A call still waiting when its context ends reports ctx.Err.
	c.replies[8] = &pending{ch: make(chan *Message, 1)}
	if _, err := c.await(ctx, 8, c.replies[8].ch); err != context.Canceled {
		t.Fatalf("waiting call: %v", err)
	}
	if len(c.replies) != 0 {
		t.Fatal("pending call not forgotten")
	}
}

// TestUnreferencedFilesClosed checks that descriptors sent with a good
// reply or a handled call, but that no h value refers to, are closed at
// once instead of staying open until the garbage collector runs.
func TestUnreferencedFilesClosed(t *testing.T) {
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip("no /proc/self/fd")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	startBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	cli := client(t)
	if !cli.Conn().CanPassFiles() {
		t.Skip("bus refuses file descriptors")
	}
	cli.Export("/obj", "test.Obj", &Interface{Methods: map[string]Method{"Take": {In: "h", Call: func(_ *Message, a []any) ([]any, error) {
		a[0].(*os.File).Close()
		return nil, nil
	}}}})
	peer := dial(t)
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fd, err := fileFD(f)
	if err != nil {
		t.Fatal(err)
	}
	// Two descriptors, but the body's one h value refers only to the
	// first.
	twoFiles := func(b *Msg) {
		b.U32(0)
		b.fds, b.files = []int{fd, fd}, []*os.File{f, f}
	}
	open := func() int {
		des, _ := os.ReadDir("/proc/self/fd")
		return len(des)
	}
	ping := func() {
		s, err := peer.CallValues(cli.Name(), "/", "org.freedesktop.DBus.Peer", "Ping", "", false)
		if err != nil {
			t.Fatal(err)
		}
		readUntil(t, peer, "Ping reply", func(m *Message) bool { return m.ReplySerial == s })
	}
	ping()
	before := open()
	for i := 0; i < 20; i++ {
		// A handled call.
		peer.call(cli.Name(), "/obj", "test.Obj", "Take", "h", twoFiles, true, nil)
		// A good reply.
		done := make(chan error, 1)
		go func() {
			vs, err := cli.Call(ctx, peer.Name, "/", "test.Peer", "Give", "")
			if err == nil {
				vs[0].(*os.File).Close()
			}
			done <- err
		}()
		call := readUntil(t, peer, "Give", func(m *Message) bool { return m.Member == "Give" })
		peer.send(MethodReturn, 1, func(field func(byte, string, any)) {
			field(5, "u", call.Serial)
			field(6, "s", call.Sender)
		}, "h", twoFiles)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	ping()
	if after := open(); after > before+2 {
		t.Fatalf("%d descriptors open before, %d after", before, after)
	}
}

// TestExportWhileServing changes a path's interfaces while calls on it
// are served; run with -race (the served path's map was read unlocked).
func TestExportWhileServing(t *testing.T) {
	startBus(t)
	srv, cli := client(t), client(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	ping := &Interface{Methods: map[string]Method{"Ping": {Call: func(*Message, []any) ([]any, error) { return nil, nil }}}}
	srv.Export("/obj", "a.A", ping)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			srv.Export("/obj", "b.B", ping)
			srv.Export("/obj", "b.B", nil)
		}
	}()
	for i := 0; i < 200; i++ {
		if _, err := cli.Call(ctx, srv.Name(), "/obj", "org.freedesktop.DBus.Introspectable", "Introspect", ""); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}
