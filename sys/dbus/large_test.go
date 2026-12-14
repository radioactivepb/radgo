package dbus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// big is a string whose encoding is over the default 1 MiB limit.
var big = strings.Repeat("x", 2<<20)

// TestOversizedOverBus is issue #109: one message over the limit from
// any peer used to end the Client's connection, and the peer that sent
// it waited for a reply until its timeout.
func TestOversizedOverBus(t *testing.T) {
	startBus(t)
	a, b := client(t), client(t)
	b.Export("/big", "test.Big", &Interface{Methods: map[string]Method{"Get": {Out: "s", Call: func(*Message, []any) ([]any, error) {
		return []any{big}, nil
	}}}})
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()

	// A call to a that is too big for a: b gets an error at once.
	_, err := b.Call(ctx, a.Name(), "/", "test.X", "M", "s", big)
	var ce *CallError
	if !errors.As(err, &ce) || ce.Name != ErrNameLimitsExceeded {
		t.Errorf("oversized call: %v, want a LimitsExceeded error", err)
	}
	// A reply to a that is too big for a: a's call fails at once.
	_, err = a.Call(ctx, b.Name(), "/big", "test.Big", "Get", "")
	checkTooLarge(t, "oversized reply", err)
	// a's connection still works.
	if _, err := a.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetId", ""); err != nil {
		t.Fatalf("a afterwards: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("calls waited for the timeout")
	}
}

// TestOversizedOverPipe is TestOversizedOverBus without a bus: a peer
// sends the Client an oversized reply and an oversized call.
func TestOversizedOverPipe(t *testing.T) {
	cli, peer := pipeClient(t)
	// Without the fix the Client stops reading, and a write to it would
	// block for ever.
	peer.conn.SetDeadline(time.Now().Add(10 * time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	reply := func(call *Message, s string) {
		peer.send(MethodReturn, 1, func(field func(byte, string, any)) {
			field(5, "u", call.Serial)
			field(7, "s", peer.Name)
		}, "s", func(b *Msg) { b.Str(s) })
	}

	// An oversized reply fails its call.
	done := make(chan error, 1)
	go func() {
		_, err := cli.Call(ctx, peer.Name, "/", "test.Peer", "Get", "")
		done <- err
	}()
	call := readUntil(t, peer, "Get", func(m *Message) bool { return m.Member == "Get" })
	reply(call, big)
	checkTooLarge(t, "oversized reply", <-done)

	// An oversized call is answered with LimitsExceeded.
	serial, err := peer.CallValues(cli.Name(), "/", "test.X", "M", "s", false, big)
	if err != nil {
		t.Fatal(err)
	}
	m := readUntil(t, peer, "the error reply", func(m *Message) bool { return m.ReplySerial == serial })
	if m.Type != Error || m.ErrorName != ErrNameLimitsExceeded {
		t.Errorf("oversized call answered with %+v", m)
	}

	// The Client still works.
	go func() {
		vs, err := cli.Call(ctx, peer.Name, "/", "test.Peer", "Get", "")
		if err == nil && (len(vs) != 1 || vs[0] != "small") {
			err = errors.New("wrong reply")
		}
		done <- err
	}()
	call = readUntil(t, peer, "Get", func(m *Message) bool { return m.Member == "Get" })
	reply(call, "small")
	if err := <-done; err != nil {
		t.Fatalf("call afterwards: %v", err)
	}
}

func checkTooLarge(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil || errors.Is(err, ErrClosed) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%s: %v", what, err)
	}
}

// TestReadSkipsOversized checks that Read skips a message over
// MaxMessage, reports its header, and reads the next one.
func TestReadSkipsOversized(t *testing.T) {
	// REPLY_SERIAL (5, u) = 9 and SENDER (7, s) = ":1.5".
	fields := []byte{5, 1, 'u', 0, 9, 0, 0, 0}
	fields = append(fields, 7, 1, 's', 0, 4, 0, 0, 0, ':', '1', '.', '5', 0)
	next := message(binary.LittleEndian, Signal, 2, nil, nil)
	for _, tc := range []struct {
		name     string
		max      int
		fields   []byte
		body     int
		skip     bool
		hasField bool
	}{
		{"default, body at the limit", 0, fields, DefaultMaxMessage, false, true},
		{"default, body over", 0, fields, DefaultMaxMessage + 1, true, true},
		{"default, fields over", 0, append(fields, make([]byte, DefaultMaxMessage)...), 0, true, false},
		{"small limit counts as 4096", 100, fields, 4096, false, true},
		{"small limit", 100, fields, 4097, true, true},
		{"small limit, fields over", 16, append(fields, make([]byte, 4096)...), 0, true, false},
		{"no limit", -1, fields, 4 << 20, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := message(binary.LittleEndian, MethodReturn, 1, tc.fields, make([]byte, tc.body))
			c := reader(append(msg, next...))
			c.MaxMessage = tc.max
			m, err := c.Read()
			var e *TooLargeError
			switch {
			case !tc.skip:
				if err != nil || len(m.Body) != tc.body || m.ReplySerial != 9 {
					t.Fatalf("Read: %v", err)
				}
			case !errors.As(err, &e) || !errors.Is(err, ErrTooLarge) || m != nil:
				t.Fatalf("Read: %v, %v", m, err)
			case e.Size != int64(len(msg)) || e.Header.Type != MethodReturn || e.Header.Serial != 1 || e.fields != tc.hasField:
				t.Fatalf("error %+v, header %+v", e, e.Header)
			case tc.hasField && (e.Header.ReplySerial != 9 || e.Header.Sender != ":1.5" || e.Header.Body != nil):
				t.Fatalf("header %+v", e.Header)
			}
			if m, err := c.Read(); err != nil || m.Type != Signal || m.Serial != 2 {
				t.Fatalf("next message: %v, %v", m, err)
			}
		})
	}
	// A message over the protocol's limit is an error that ends the
	// connection, whatever MaxMessage says.
	huge := message(binary.LittleEndian, Signal, 1, nil, nil)
	binary.LittleEndian.PutUint32(huge[4:], ProtocolMaxMessage)
	c := reader(huge)
	c.MaxMessage = -1
	if _, err := c.Read(); err == nil || errors.Is(err, ErrTooLarge) {
		t.Fatalf("over the protocol's limit: %v", err)
	}
}

// TestSkippedBodyNotReserved is a #109 review nit (comment 2495): Read
// reserved room for min(body, MaxMessage) bytes even for a body it was
// going to skip, so each skipped message cost an unused 1 MiB.
func TestSkippedBodyNotReserved(t *testing.T) {
	msg := message(binary.LittleEndian, Signal, 1, nil, make([]byte, DefaultMaxMessage+1))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range 4 {
		c := reader(msg)
		if _, err := c.Read(); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("Read: %v", err)
		}
	}
	runtime.ReadMemStats(&after)
	// The bufio buffer and io.Discard's copy buffer, but not 1 MiB.
	if n := (after.TotalAlloc - before.TotalAlloc) / 4; n > 64<<10 {
		t.Errorf("skipping a %d-byte body allocated %d bytes", DefaultMaxMessage+1, n)
	}
}

// FuzzReadSkip reads hostile streams with MaxMessage taken from the
// input (zero, below the 4096 floor and above it), going on after each
// TooLargeError as Client does: nothing may panic, a skipped message
// must be over the limit, and a message read must be within it. A
// negative MaxMessage skips nothing, and Read allocates up to the 128
// MiB a header claims, so it is left to FuzzRead's 1 MiB default and
// TestReadSkipsOversized.
func FuzzReadSkip(f *testing.F) {
	fields := []byte{5, 1, 'u', 0, 9, 0, 0, 0}
	fields = append(fields, 7, 1, 's', 0, 4, 0, 0, 0, ':', '1', '.', '5', 0)
	small := message(binary.LittleEndian, Signal, 2, []byte{8, 1, 'g', 0, 1, 's', 0}, []byte{2, 0, 0, 0, 'h', 'i', 0})
	f.Add(int16(16), append(message(binary.LittleEndian, MethodReturn, 1, fields, make([]byte, 5000)), small...))
	f.Add(int16(5000), append(message(binary.BigEndian, MethodReturn, 1, append(fields, make([]byte, 6000)...), nil), small...))
	f.Add(int16(0), append(small, small...))
	f.Add(int16(4095), small)
	f.Fuzz(func(t *testing.T, max int16, b []byte) {
		if max < 0 {
			max = -(max + 1)
		}
		limit := int(max)
		switch {
		case limit == 0:
			limit = DefaultMaxMessage
		case limit < 0:
			limit = ProtocolMaxMessage
		case limit < 4096:
			limit = 4096
		}
		c := &Conn{r: bufio.NewReader(bytes.NewReader(b)), fds: &fdQueue{}, MaxMessage: int(max)}
		for {
			m, err := c.Read()
			var e *TooLargeError
			if errors.As(err, &e) {
				if m != nil || e.Header == nil || e.Size <= int64(limit) || e.Size > int64(len(b)) {
					t.Fatalf("skipped %+v (limit %d, input %d bytes)", e, limit, len(b))
				}
				continue
			}
			if err != nil {
				return
			}
			if len(m.Body) > limit {
				t.Fatalf("read a %d-byte body with limit %d", len(m.Body), limit)
			}
			m.Values()
			m.Decoder().Str()
		}
	})
}
