package http3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/qpack"
)

// stream527 is a request stream whose server has already sent a complete
// response and then takes only so many more writes of the request: the
// next Write blocks, as on a stream without flow-control credit, until the
// send side is reset.
type stream527 struct {
	resp *bytes.Reader

	mu         sync.Mutex
	writes     int   // Writes that may still succeed
	wrote      int64 // bytes taken
	fin        bool
	failed     int      // Writes that returned an error
	writeReset []uint64 // CancelWrite codes
	readReset  []uint64 // CancelRead codes
	reset      chan struct{}
}

func newStream527(writes int) *stream527 {
	wire := appendFrame(nil, frameHeaders, qpack.AppendFieldSection(nil, []HeaderField{{Name: ":status", Value: "200"}}))
	wire = appendFrame(wire, frameData, []byte("early answer"))
	return &stream527{resp: bytes.NewReader(wire), writes: writes, reset: make(chan struct{})}
}

func (s *stream527) Read(p []byte) (int, error) { return s.resp.Read(p) }

func (s *stream527) Write(p []byte) (int, error) {
	s.mu.Lock()
	if len(s.writeReset) == 0 && s.writes > 0 {
		s.writes--
		s.wrote += int64(len(p))
		s.mu.Unlock()
		return len(p), nil
	}
	s.mu.Unlock()
	<-s.reset
	s.mu.Lock()
	s.failed++
	s.mu.Unlock()
	return 0, errors.New("stream527: send side reset")
}

func (s *stream527) failedWrites() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}

func (s *stream527) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.writeReset) == 0 {
		s.fin = true
	}
	return nil
}

func (s *stream527) CancelWrite(code uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Recorded even after a FIN, so a test sees a reset of a request that
	// was sent in full.
	if len(s.writeReset) == 0 {
		close(s.reset)
	}
	s.writeReset = append(s.writeReset, code)
}

func (s *stream527) CancelRead(code uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readReset = append(s.readReset, code)
}

// state returns the FIN flag and copies of the reset codes.
func (s *stream527) state() (fin bool, writeReset, readReset []uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fin, slices.Clone(s.writeReset), slices.Clone(s.readReset)
}

// ctx527 is a context that counts the AfterFunc registrations it holds
// (context.AfterFunc uses a context's own AfterFunc method), so a test can
// see whether a request still has its hold on the stream.
type ctx527 struct {
	mu    sync.Mutex
	done  chan struct{}
	err   error
	funcs map[int]func()
	next  int
}

func newCtx527() *ctx527 { return &ctx527{done: make(chan struct{}), funcs: map[int]func(){}} }

func (c *ctx527) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *ctx527) Done() <-chan struct{}       { return c.done }
func (c *ctx527) Value(any) any               { return nil }

func (c *ctx527) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *ctx527) AfterFunc(f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.next
	c.next++
	c.funcs[id] = f
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, ok := c.funcs[id]
		delete(c.funcs, id)
		return ok
	}
}

func (c *ctx527) held() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.funcs)
}

func (c *ctx527) cancel() {
	c.mu.Lock()
	c.err = context.Canceled
	close(c.done)
	funcs := c.funcs
	c.funcs = map[int]func(){}
	c.mu.Unlock()
	for _, f := range funcs {
		go f()
	}
}

// body527 is a request body: endless when gate is nil, and otherwise one
// chunk and io.EOF once gate is closed.
type body527 struct {
	gate  chan struct{}
	mu    sync.Mutex
	reads int
	sent  bool
}

func (b *body527) Read(p []byte) (int, error) {
	if b.gate != nil {
		<-b.gate
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads++
	if b.gate != nil {
		if b.sent {
			return 0, io.EOF
		}
		b.sent = true
		return copy(p, "the whole request body"), nil
	}
	return len(p), nil
}

func (b *body527) readCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reads
}

func wait527(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// start527 sends a POST on s and reads the early response to io.EOF.
func start527(t *testing.T, ctx context.Context, s *stream527, body io.Reader) *Response {
	t.Helper()
	resp, err := roundTrip(ctx, s, &Request{
		Fields: post527, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(resp.Body); err != nil || string(b) != "early answer" {
		t.Fatalf("response body %q, %v", b, err)
	}
	return resp
}

var cancelled527 = []uint64{ErrCodeRequestCancelled}

var post527 = []HeaderField{
	{Name: ":method", Value: "POST"}, {Name: ":scheme", Value: "https"},
	{Name: ":authority", Value: "example.com"}, {Name: ":path", Value: "/upload"},
}

// The server answers in full, then stops taking the request body. After
// the response was read to io.EOF, Body.Close must stop the goroutine that
// is still sending the request body (#527).
func TestIssue527CloseStopsUploadAfterEOF(t *testing.T) {
	ctx, s, body := newCtx527(), newStream527(3), &body527{}
	resp := start527(t, ctx, s, body)
	if ctx.held() != 1 {
		t.Fatalf("after io.EOF with the upload running, the context holds %d callbacks, want 1", ctx.held())
	}
	if fin, wr, rr := s.state(); fin || len(wr) != 0 || len(rr) != 0 {
		t.Fatalf("before Close: fin %v, resets %v %v", fin, wr, rr)
	}
	resp.Body.Close()
	if _, wr, rr := s.state(); !slices.Equal(wr, cancelled527) || len(rr) != 0 {
		t.Fatalf("after Close: send side resets %v, want %v; receive side resets %v, want none", wr, cancelled527, rr)
	}
	if ctx.held() != 0 {
		t.Errorf("after Close the context still holds %d callbacks", ctx.held())
	}
	// The goroutine's Write fails, and it ends: it reads no more.
	wait527(t, "the sending goroutine's Write fails", func() bool { return s.failedWrites() == 1 })
	n := body.readCount()
	time.Sleep(20 * time.Millisecond)
	if m := body.readCount(); m != n || s.failedWrites() != 1 {
		t.Errorf("request body still being sent after Close: %d reads, then %d; %d failed writes", n, m, s.failedWrites())
	}
	resp.Body.Close() // twice is harmless
	if _, wr, _ := s.state(); !slices.Equal(wr, cancelled527) {
		t.Errorf("second Close reset again: %v", wr)
	}
}

// Same server; without Close, the context must still stop the upload after
// the response was read to io.EOF.
func TestIssue527ContextStopsUploadAfterEOF(t *testing.T) {
	ctx, s, body := newCtx527(), newStream527(3), &body527{}
	start527(t, ctx, s, body)
	if ctx.held() != 1 {
		t.Fatalf("after io.EOF with the upload running, the context holds %d callbacks, want 1", ctx.held())
	}
	ctx.cancel()
	wait527(t, "the send side is reset", func() bool {
		_, wr, _ := s.state()
		return slices.Equal(wr, cancelled527) && s.failedWrites() == 1
	})
}

// An upload that goes on after the response and then ends by itself gets
// its FIN, lets go of the context when it ends, and is not reset by Close.
func TestIssue527UploadFinishesAfterEOF(t *testing.T) {
	ctx, s, body := newCtx527(), newStream527(100), &body527{gate: make(chan struct{})}
	resp := start527(t, ctx, s, body)
	if ctx.held() != 1 {
		t.Fatalf("after io.EOF with the upload running, the context holds %d callbacks, want 1", ctx.held())
	}
	close(body.gate)
	wait527(t, "the request ends with a FIN and the context is let go", func() bool {
		fin, _, _ := s.state()
		return fin && ctx.held() == 0
	})
	resp.Body.Close()
	if _, wr, rr := s.state(); len(wr) != 0 || len(rr) != 0 {
		t.Errorf("Close reset a finished exchange: %v %v", wr, rr)
	}
}

// The usual order: the request is sent in full before the response ends.
func TestIssue527UploadFinishesBeforeEOF(t *testing.T) {
	gate := make(chan struct{})
	close(gate)
	ctx, s, body := newCtx527(), newStream527(100), &body527{gate: gate}
	resp, err := roundTrip(ctx, s, &Request{Fields: post527, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	wait527(t, "the request ends with a FIN", func() bool {
		fin, _, _ := s.state()
		return fin
	})
	if ctx.held() != 1 {
		t.Fatalf("before io.EOF the context holds %d callbacks, want 1", ctx.held())
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	if ctx.held() != 0 {
		t.Errorf("after io.EOF the context still holds %d callbacks", ctx.held())
	}
	resp.Body.Close()
	if _, wr, rr := s.state(); len(wr) != 0 || len(rr) != 0 {
		t.Errorf("Close reset a finished exchange: %v %v", wr, rr)
	}
}

// Without a request body nothing changes: io.EOF lets go of the context
// and Close resets nothing.
func TestIssue527NoRequestBody(t *testing.T) {
	ctx, s := newCtx527(), newStream527(1)
	resp := start527(t, ctx, s, nil)
	if fin, _, _ := s.state(); !fin || ctx.held() != 0 {
		t.Errorf("after io.EOF: fin %v, context holds %d callbacks", fin, ctx.held())
	}
	resp.Body.Close()
	if _, wr, rr := s.state(); len(wr) != 0 || len(rr) != 0 {
		t.Errorf("Close reset a finished exchange: %v %v", wr, rr)
	}
}

// Close before io.EOF still resets both directions and stops the upload.
func TestIssue527CloseBeforeEOF(t *testing.T) {
	ctx, s, body := newCtx527(), newStream527(3), &body527{}
	resp, err := roundTrip(ctx, s, &Request{Fields: post527, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, wr, rr := s.state(); !slices.Equal(wr, cancelled527) || !slices.Equal(rr, cancelled527) {
		t.Errorf("resets %v and %v, want %v for both", wr, rr, cancelled527)
	}
	if ctx.held() != 0 {
		t.Errorf("after Close the context still holds %d callbacks", ctx.held())
	}
}
