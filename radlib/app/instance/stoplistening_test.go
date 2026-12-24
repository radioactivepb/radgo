package instance

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// slowSave is how long the quitting instance of these tests keeps the lock
// after it stopped listening.
const slowSave = 1500 * time.Millisecond

// shortStart makes Start give up after d.
func shortStart(t *testing.T, d time.Duration) {
	t.Helper()
	old := startTimeout
	startTimeout = d
	t.Cleanup(func() { startTimeout = old })
}

type started struct {
	inst *Instance
	err  error
}

func startAsync(id string, args ...string) <-chan started {
	ch := make(chan started, 1)
	go func() {
		inst, err := Start(id, args)
		ch <- started{inst, err}
	}()
	return ch
}

func await[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testutil.ScaleMax(20*time.Second, 40*time.Second)):
		t.Fatal("no " + what)
		panic("unreachable")
	}
}

func lockStart(t *testing.T, id string) *Instance {
	t.Helper()
	startDirs(t)
	inst, err := Lock(id, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { inst.Close() })
	return inst
}

// A launch that comes while the instance saves, after its loop has ended,
// waits and takes over.
func TestStartDuringSlowSave(t *testing.T) {
	const id = "org.example.SlowSave"
	first := lockStart(t, id)
	first.StopListening()
	first.StopListening() // again: nothing happens
	if _, ok := <-first.Messages(); ok {
		t.Error("Messages not closed")
	}
	if _, err := Lock(id, nil); !errors.Is(err, ErrRunning) {
		t.Fatalf("StopListening released the lock: %v", err)
	}
	ch := startAsync(id, "report.txt")
	time.Sleep(slowSave)
	first.Close()
	r := await(t, ch, "Start")
	if r.err != nil {
		t.Fatalf("nobody has report.txt: %v", r.err)
	}
	r.inst.Close()
}

// A message taken but not answered when the instance stops listening gets
// no answer, so its sender takes over.
func TestStopListeningUnanswered(t *testing.T) {
	const id = "org.example.Unanswered"
	first := lockStart(t, id)
	ch := startAsync(id, "report.txt")
	m := await(t, first.Messages(), "message")
	first.StopListening()
	m.Reply(nil) // too late: does nothing
	time.Sleep(slowSave)
	select {
	case r := <-ch:
		t.Fatalf("Start returned while the lock was held: %v", r.err)
	default:
	}
	first.Close()
	r := await(t, ch, "Start")
	if r.err != nil {
		t.Fatalf("nobody opened report.txt: %v", r.err)
	}
	r.inst.Close()
}

func TestCallUnanswered(t *testing.T) {
	const id = "org.example.CallUnanswered"
	first := lockStart(t, id)
	res := make(chan error, 1)
	go func() {
		_, err := Call(context.Background(), id, nil, Message{})
		res <- err
	}()
	m := await(t, first.Messages(), "message")
	first.StopListening()
	m.Reply([]byte("late"))
	if err := await(t, res, "answer"); !errors.Is(err, ErrNotRunning) || !errors.Is(err, io.EOF) {
		t.Errorf("Call: %v, want ErrNotRunning and EOF", err)
	}
}

// Close alone answers a delivered message with an empty reply, as a
// program that acts on "quit" and closes relies on.
func TestCloseAnswersEmpty(t *testing.T) {
	const id = "org.example.CloseEmpty"
	first := lockStart(t, id)
	type result struct {
		b   []byte
		err error
	}
	res := make(chan result, 1)
	go func() {
		b, err := Call(context.Background(), id, nil, Message{})
		res <- result{b, err}
	}()
	await(t, first.Messages(), "message")
	first.Close()
	first.StopListening() // after Close: nothing happens
	if r := await(t, res, "answer"); r.err != nil || len(r.b) != 0 {
		t.Errorf("Call: %q, %v", r.b, r.err)
	}
}

func TestReplyBeforeStopListening(t *testing.T) {
	for i := range 300 {
		o := &Options{Dir: testDir(t)}
		inst, err := Lock("org.example.LateStop", o)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			m := <-inst.Messages()
			m.Reply([]byte("answer"))
			inst.StopListening()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
		reply, err := Call(ctx, "org.example.LateStop", o, Message{})
		cancel()
		inst.Close()
		if err != nil || string(reply) != "answer" {
			t.Fatalf("round %d: reply %q, %v", i, reply, err)
		}
	}
}

// Reply, StopListening and Close at once: the sender gets the answer, an
// empty reply (Close came first) or none.
func TestStopListeningRaces(t *testing.T) {
	for i := range 100 {
		o := &Options{Dir: testDir(t)}
		inst, err := Lock("org.example.Races", o)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := <-inst.Messages()
			for _, f := range []func(){
				func() { m.Reply([]byte("answer")) },
				inst.StopListening,
				inst.StopListening,
				func() { inst.Close() },
				func() { inst.Close() },
			} {
				wg.Add(1)
				go func() { defer wg.Done(); f() }()
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
		reply, err := Call(ctx, "org.example.Races", o, Message{})
		cancel()
		wg.Wait()
		if err != nil && !errors.Is(err, ErrNotRunning) || err == nil && len(reply) != 0 && string(reply) != "answer" {
			t.Fatalf("round %d: reply %q, %v", i, reply, err)
		}
	}
}

// Of several launches waiting for a quitting instance, one takes its place
// and gets the others' arguments.
func TestStartSeveralDuringSlowSave(t *testing.T) {
	const id = "org.example.Several"
	first := lockStart(t, id)
	first.StopListening()
	names := []string{"a.txt", "b.txt", "c.txt"}
	all := make(chan started, len(names))
	for _, n := range names {
		go func() {
			inst, err := Start(id, []string{n})
			all <- started{inst, err}
		}()
	}
	time.Sleep(slowSave)
	first.Close()
	var next *Instance
	for next == nil {
		r := await(t, all, "new instance")
		if r.inst == nil {
			t.Fatalf("a launch ended before any instance took its arguments: %v", r.err)
		}
		next = r.inst
	}
	defer next.Close()
	var got []string
	for range len(names) - 1 {
		m := await(t, next.Messages(), "message")
		got = append(got, m.Args...)
		m.Reply(nil)
	}
	for range len(names) - 1 {
		if r := await(t, all, "other launch"); r.inst != nil || !errors.Is(r.err, ErrRunning) {
			t.Errorf("another launch: instance %v, %v", r.inst != nil, r.err)
		}
	}
	slices.Sort(got)
	if len(got) != 2 || got[0] == got[1] || !slices.Contains(names, got[0]) || !slices.Contains(names, got[1]) {
		t.Errorf("the new instance got %q", got)
	}
}

// A save longer than Start waits is an error, not ErrRunning.
func TestStartSaveTooLong(t *testing.T) {
	const id = "org.example.TooLong"
	first := lockStart(t, id)
	shortStart(t, time.Second)
	first.StopListening()
	r := await(t, startAsync(id, "report.txt"), "Start")
	if r.inst != nil {
		r.inst.Close()
		t.Fatal("two instances run")
	}
	if r.err == nil || errors.Is(r.err, ErrRunning) {
		t.Errorf("Start: %v", r.err)
	}
}

// A copy that hangs takes the connection and never answers.
func TestStartHangingInstance(t *testing.T) {
	const id = "org.example.Hangs"
	first := lockStart(t, id)
	var mu sync.Mutex
	var held []net.Conn
	connections(t, first, func(c net.Conn) {
		mu.Lock()
		defer mu.Unlock()
		held = append(held, c)
	})
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	shortStart(t, time.Second)
	r := await(t, startAsync(id, "report.txt"), "Start")
	if r.inst != nil {
		r.inst.Close()
		t.Fatal("two instances run")
	}
	if r.err == nil || errors.Is(r.err, ErrRunning) || errors.Is(r.err, ErrNotRunning) {
		t.Errorf("Start: %v", r.err)
	}
}

// What a copy closed without answering is sent again.
func TestStartSendsAgain(t *testing.T) {
	const id = "org.example.Again"
	first := lockStart(t, id)
	n := 0
	connections(t, first, func(c net.Conn) {
		defer c.Close()
		if _, err := readFrame(c); err != nil {
			return
		}
		if n++; n == 3 {
			writeFrame(c, nil)
		}
	})
	r := await(t, startAsync(id, "report.txt"), "Start")
	if r.inst != nil || r.err != ErrRunning {
		t.Fatalf("Start: instance %v, %v", r.inst != nil, r.err)
	}
}

// Call's error matches ErrNotRunning only when no part of an answer came.
func TestCallErrors(t *testing.T) {
	header := func(n uint32) []byte { return binary.BigEndian.AppendUint32(nil, n) }
	for _, c := range []struct {
		name  string
		data  int // size of the message's Data
		serve func(net.Conn)
		gone  bool
	}{
		{"closed after the message", 0, func(c net.Conn) { readFrame(c) }, true},
		{"closed with the message unread", 1 << 10, func(c net.Conn) { io.ReadFull(c, make([]byte, 4)) }, true},
		{"closed while the message is written", 8 << 20, func(c net.Conn) { io.ReadFull(c, make([]byte, 4)) }, true},
		{"cut in the header", 0, func(c net.Conn) { readFrame(c); c.Write(header(8)[:2]) }, false},
		{"cut after the header", 0, func(c net.Conn) { readFrame(c); c.Write(header(8)) }, false},
		{"cut in the answer", 0, func(c net.Conn) { readFrame(c); c.Write(append(header(8), "half"...)) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			const id = "org.example.Errors"
			o := &Options{Dir: testDir(t)}
			inst, err := Lock(id, o)
			if err != nil {
				t.Fatal(err)
			}
			defer inst.Close()
			connections(t, inst, func(conn net.Conn) { c.serve(conn); conn.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
			defer cancel()
			_, err = Call(ctx, id, o, Message{Data: make([]byte, c.data)})
			if err == nil || errors.Is(err, ErrNotRunning) != c.gone {
				t.Errorf("Call: %v, want matching ErrNotRunning: %v", err, c.gone)
			}
			if !c.gone && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("Call: %v, want ErrUnexpectedEOF", err)
			}
		})
	}
}

func TestCallCancelledAndTooBig(t *testing.T) {
	o := &Options{Dir: testDir(t)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Call(ctx, "org.example.None", o, Message{}); err != ErrNotRunning {
		t.Errorf("cancelled, nothing running: %v", err)
	}
	inst, err := Lock("org.example.Big", o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	_, err = Call(context.Background(), "org.example.Big", o, Message{Data: make([]byte, maxFrame)})
	if err == nil || errors.Is(err, ErrNotRunning) {
		t.Errorf("too big: %v", err)
	}
}

// A Reply made after the time for reading the message is up still
// arrives; without it the sender would think the copy had quit.
func TestLateReply(t *testing.T) {
	old := connTimeout
	connTimeout = 100 * time.Millisecond
	t.Cleanup(func() { connTimeout = old })
	o := &Options{Dir: testDir(t)}
	inst, err := Lock("org.example.Late", o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	go func() {
		for m := range inst.Messages() {
			time.Sleep(300 * time.Millisecond)
			m.Reply([]byte("done"))
		}
	}()
	if b, err := Call(context.Background(), "org.example.Late", o, Message{}); err != nil || string(b) != "done" {
		t.Errorf("Call: %q, %v", b, err)
	}
}

// An instance that ends after a part of its answer leaves the lock free,
// and nobody else is left to open the file.
func TestStartCutAnswer(t *testing.T) {
	const id = "org.example.Cut"
	first := lockStart(t, id)
	connections(t, first, func(c net.Conn) {
		readFrame(c)
		c.Write([]byte{0, 0})
		first.lock.Close()
		c.Close()
	})
	r := await(t, startAsync(id, "report.txt"), "Start")
	if r.err != nil {
		t.Fatalf("Start: %v", r.err)
	}
	r.inst.Close()
}

// missedClose is a connection whose first read does not notice that the
// other end has closed it, as on Windows.
type missedClose struct {
	net.Conn
	deadline time.Time
	reads    int
}

func (c *missedClose) SetReadDeadline(t time.Time) error { c.deadline = t; return nil }

func (c *missedClose) Read([]byte) (int, error) {
	if c.reads++; c.reads > 1 {
		return 0, io.EOF
	}
	time.Sleep(time.Until(c.deadline))
	return 0, os.ErrDeadlineExceeded
}

func TestCloseReaderMissedClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	if _, err := (&closeReader{ctx, &missedClose{}}).Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("Read: %v, want EOF", err)
	}
	cancel()
	if _, err := (&closeReader{ctx, &missedClose{}}).Read(make([]byte, 1)); err != context.Canceled {
		t.Errorf("Read after cancel: %v", err)
	}
}

// When saving takes longer than Start waits, its error says that no
// instance could be reached, by which a program knows that one still has
// the lock (#303).
func TestStartGivesUpDuringSave(t *testing.T) {
	const id = "org.example.LongSave"
	first := lockStart(t, id)
	first.StopListening()
	shortStart(t, time.Second)
	inst, err := Start(id, []string{"report.txt"})
	if inst != nil || errors.Is(err, ErrRunning) || !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Start: %v, %v", inst, err)
	}
}
