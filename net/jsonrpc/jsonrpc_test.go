package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// jsonrpcPair returns two connected Conns over net.Pipe.
func jsonrpcPair(t *testing.T, a, b *Options) (*Conn, *Conn) {
	t.Helper()
	p1, p2 := net.Pipe()
	c1, c2 := New(p1, a), New(p2, b)
	t.Cleanup(func() {
		c1.Close()
		c2.Close()
		jsonrpcWaitDone(t, c1)
		jsonrpcWaitDone(t, c2)
	})
	return c1, c2
}

func jsonrpcWaitDone(t *testing.T, c *Conn) {
	t.Helper()
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("connection did not shut down")
	}
}

func jsonrpcCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// jsonrpcMath answers add, echo, fail, boom and, through the peer, twice.
var jsonrpcMath = HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
	switch req.Method {
	case "add":
		var p []int
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
		}
		s := 0
		for _, v := range p {
			s += v
		}
		return s, nil
	case "echo":
		return req.Params, nil
	case "fail":
		return nil, &Error{Code: 42, Message: "failed", Data: json.RawMessage(`{"why":"asked"}`)}
	case "boom":
		return nil, errors.New("boom")
	case "twice":
		// Call back into the peer while answering.
		var n int
		if err := req.Conn().Call(ctx, "add", req.Params, &n); err != nil {
			return nil, err
		}
		return 2 * n, nil
	}
	return nil, &Error{Code: CodeMethodNotFound, Message: "method not found"}
})

func TestJSONRPCCallBothWays(t *testing.T) {
	for _, f := range []Framing{HeaderFraming, LineFraming} {
		t.Run(fmt.Sprint(f), func(t *testing.T) {
			opt := &Options{Framing: f, Handler: jsonrpcMath}
			a, b := jsonrpcPair(t, opt, opt)
			ctx := jsonrpcCtx(t)
			var n int
			if err := a.Call(ctx, "add", []int{1, 2, 3}, &n); err != nil || n != 6 {
				t.Fatalf("a->b add = %d, %v", n, err)
			}
			if err := b.Call(ctx, "twice", []int{4, 5}, &n); err != nil || n != 18 {
				t.Fatalf("b->a twice = %d, %v", n, err)
			}
			var echo map[string]string
			if err := a.Call(ctx, "echo", map[string]string{"s": "line\nbreak"}, &echo); err != nil || echo["s"] != "line\nbreak" {
				t.Fatalf("echo = %v, %v", echo, err)
			}
			err := a.Call(ctx, "fail", nil, nil)
			var e *Error
			if !errors.As(err, &e) || e.Code != 42 || string(e.Data) != `{"why":"asked"}` {
				t.Fatalf("fail: %v", err)
			}
			if err := a.Call(ctx, "boom", nil, nil); !errors.As(err, &e) || e.Code != CodeInternalError || e.Message != "boom" {
				t.Fatalf("boom: %v", err)
			}
			if err := a.Call(ctx, "nope", nil, nil); !errors.As(err, &e) || e.Code != CodeMethodNotFound {
				t.Fatalf("nope: %v", err)
			}
			if err := a.Call(ctx, "add", 5, nil); err == nil {
				t.Fatal("scalar params accepted")
			}
		})
	}
}

func TestJSONRPCNotifyAndNilHandler(t *testing.T) {
	got := make(chan string, 1)
	a, b := jsonrpcPair(t, nil, &Options{Handler: HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		if !req.IsNotification() {
			t.Errorf("%s: not a notification", req.Method)
		}
		got <- req.Method + string(req.Params)
		return nil, errors.New("ignored")
	})})
	ctx := jsonrpcCtx(t)
	if err := a.Notify(ctx, "hello", []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if s := <-got; s != `hello["x"]` {
		t.Fatalf("got %q", s)
	}
	// a has no handler: b's call gets method not found.
	var e *Error
	if err := b.Call(ctx, "x", nil, nil); !errors.As(err, &e) || e.Code != CodeMethodNotFound {
		t.Fatalf("nil handler: %v", err)
	}
}

func TestJSONRPCOutgoingBatch(t *testing.T) {
	a, _ := jsonrpcPair(t, nil, &Options{Handler: jsonrpcMath})
	ctx := jsonrpcCtx(t)
	var s1, s2 int
	calls := []BatchCall{
		{Method: "add", Params: []int{1, 1}, Result: &s1},
		{Method: "note", Notify: true},
		{Method: "fail"},
		{Method: "add", Params: []int{2, 2}, Result: &s2},
	}
	if err := a.Batch(ctx, calls); err != nil {
		t.Fatal(err)
	}
	if s1 != 2 || s2 != 4 || calls[0].Err != nil || calls[1].Err != nil || calls[3].Err != nil {
		t.Fatalf("results %d %d, errs %v", s1, s2, calls)
	}
	var e *Error
	if !errors.As(calls[2].Err, &e) || e.Code != 42 {
		t.Fatalf("fail element: %v", calls[2].Err)
	}
	if err := a.Batch(ctx, nil); err != nil {
		t.Fatal(err)
	}
}

// jsonrpcRaw is a hand-driven peer: it writes raw frames and reads the
// Conn's replies.
type jsonrpcRaw struct {
	t  *testing.T
	nc net.Conn
	fr *frameReader
	f  Framing
}

func jsonrpcRawPeer(t *testing.T, opt *Options) (*Conn, *jsonrpcRaw) {
	t.Helper()
	p1, p2 := net.Pipe()
	c := New(p1, opt)
	f := HeaderFraming
	if opt != nil {
		f = opt.Framing
	}
	r := &jsonrpcRaw{t: t, nc: p2, fr: newFrameReader(p2, f, 1<<20), f: f}
	t.Cleanup(func() {
		c.Close()
		p2.Close()
		jsonrpcWaitDone(t, c)
	})
	return c, r
}

func (r *jsonrpcRaw) send(s string) {
	r.t.Helper()
	r.nc.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := r.nc.Write(appendFrame(nil, r.f, []byte(s))); err != nil {
		r.t.Fatalf("send: %v", err)
	}
}

func (r *jsonrpcRaw) recv() string {
	r.t.Helper()
	r.nc.SetReadDeadline(time.Now().Add(10 * time.Second))
	b, err := r.fr.next()
	if err != nil {
		r.t.Fatalf("recv: %v", err)
	}
	return string(b)
}

// jsonrpcSame compares JSON values ignoring member order and, for
// arrays at the top level, element order.
func jsonrpcSame(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("bad JSON %q: %v", got, err)
	}
	json.Unmarshal([]byte(want), &w)
	norm := func(v any) string {
		if arr, ok := v.([]any); ok {
			ss := make([]string, len(arr))
			for i, e := range arr {
				b, _ := json.Marshal(e)
				ss[i] = string(b)
			}
			for i := range ss { // simple sort
				for j := i + 1; j < len(ss); j++ {
					if ss[j] < ss[i] {
						ss[i], ss[j] = ss[j], ss[i]
					}
				}
			}
			return strings.Join(ss, ",")
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	if norm(g) != norm(w) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// The examples of section 7 of the JSON-RPC 2.0 specification.
func TestJSONRPCSpecExamples(t *testing.T) {
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		var p []int
		json.Unmarshal(req.Params, &p)
		switch req.Method {
		case "subtract":
			if len(p) == 2 {
				return p[0] - p[1], nil
			}
			var named struct{ Minuend, Subtrahend int }
			json.Unmarshal(req.Params, &named)
			return named.Minuend - named.Subtrahend, nil
		case "sum":
			s := 0
			for _, v := range p {
				s += v
			}
			return s, nil
		case "get_data":
			return []any{"hello", 5}, nil
		}
		return nil, &Error{Code: CodeMethodNotFound, Message: "Method not found"}
	})
	_, r := jsonrpcRawPeer(t, &Options{Framing: LineFraming, Handler: h})
	cases := []struct{ in, want string }{
		{`{"jsonrpc": "2.0", "method": "subtract", "params": [42, 23], "id": 1}`,
			`{"jsonrpc": "2.0", "result": 19, "id": 1}`},
		{`{"jsonrpc": "2.0", "method": "subtract", "params": {"subtrahend": 23, "minuend": 42}, "id": 3}`,
			`{"jsonrpc": "2.0", "result": 19, "id": 3}`},
		{`{"jsonrpc": "2.0", "method": "foobar", "id": "1"}`,
			`{"jsonrpc": "2.0", "error": {"code": -32601, "message": "Method not found"}, "id": "1"}`},
		{`{"jsonrpc": "2.0", "method": "foobar, "params": "bar", "baz]`,
			`{"jsonrpc": "2.0", "error": {"code": -32700, "message": "parse error"}, "id": null}`},
		{`{"jsonrpc": "2.0", "method": 1, "params": "bar"}`,
			`{"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": null}`},
		{`[{"jsonrpc": "2.0", "method": "sum", "params": [1,2,4], "id": "1"},{"jsonrpc": "2.0", "method"]`,
			`{"jsonrpc": "2.0", "error": {"code": -32700, "message": "parse error"}, "id": null}`},
		{`[]`,
			`{"jsonrpc": "2.0", "error": {"code": -32600, "message": "empty batch"}, "id": null}`},
		{`[1]`,
			`[{"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": null}]`},
		{`[1,2,3]`,
			`[{"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": null},
			  {"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": null},
			  {"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": null}]`},
		{`[
			{"jsonrpc": "2.0", "method": "sum", "params": [1,2,4], "id": "1"},
			{"jsonrpc": "2.0", "method": "notify_hello", "params": [7]},
			{"jsonrpc": "2.0", "method": "subtract", "params": [42,23], "id": "2"},
			{"foo": "boo"},
			{"jsonrpc": "2.0", "method": "foo.get", "params": {"name": "myself"}, "id": "5"},
			{"jsonrpc": "2.0", "method": "get_data", "id": "9"}
		]`,
			`[{"jsonrpc": "2.0", "result": 7, "id": "1"},
			  {"jsonrpc": "2.0", "result": 19, "id": "2"},
			  {"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": null},
			  {"jsonrpc": "2.0", "error": {"code": -32601, "message": "Method not found"}, "id": "5"},
			  {"jsonrpc": "2.0", "result": ["hello", 5], "id": "9"}]`},
		// Not from the spec: a null id, wrong version, scalar params and
		// a bad id type.
		{`{"jsonrpc": "2.0", "method": "sum", "params": [1], "id": null}`,
			`{"jsonrpc": "2.0", "result": 1, "id": null}`},
		{`{"jsonrpc": "1.0", "method": "sum", "id": 7}`,
			`{"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": 7}`},
		{`{"jsonrpc": "2.0", "method": "sum", "params": 3, "id": 8}`,
			`{"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request"}, "id": 8}`},
		{`{"jsonrpc": "2.0", "method": "sum", "id": {"a":1}}`,
			`{"jsonrpc": "2.0", "error": {"code": -32600, "message": "invalid request id"}, "id": null}`},
	}
	for _, tc := range cases {
		r.send(strings.ReplaceAll(strings.ReplaceAll(tc.in, "\n", " "), "\t", " "))
		jsonrpcSame(t, r.recv(), tc.want)
	}
	// Notifications, alone or in a batch, get no reply: the next reply is
	// for the request sent after them.
	r.send(`{"jsonrpc": "2.0", "method": "update", "params": [1,2,3,4,5]}`)
	r.send(`[{"jsonrpc": "2.0", "method": "notify_sum", "params": [1,2,4]},{"jsonrpc": "2.0", "method": "notify_hello", "params": [7]}]`)
	r.send(`{"jsonrpc": "2.0", "method": "sum", "params": [2], "id": 10}`)
	jsonrpcSame(t, r.recv(), `{"jsonrpc": "2.0", "result": 2, "id": 10}`)
}

func TestJSONRPCHeaderFramingWire(t *testing.T) {
	_, r := jsonrpcRawPeer(t, &Options{Handler: jsonrpcMath})
	// Extra header fields, mixed case and a stray blank line are accepted.
	body := `{"jsonrpc":"2.0","method":"add","params":[1,2],"id":1}`
	msg := fmt.Sprintf("\r\ncontent-length: %d\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n%s", len(body), body)
	r.nc.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := r.nc.Write([]byte(msg)); err != nil {
		t.Fatal(err)
	}
	r.nc.SetReadDeadline(time.Now().Add(10 * time.Second))
	want := `{"jsonrpc":"2.0","id":1,"result":3}`
	got := make([]byte, len(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(want), want)))
	if _, err := io.ReadFull(r.nc, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(want), want) {
		t.Fatalf("wire = %q", got)
	}
}

func TestJSONRPCTooLarge(t *testing.T) {
	big := `{"jsonrpc":"2.0","method":"x","params":["` + strings.Repeat("a", 200) + `"]}`
	for _, tc := range []struct {
		name string
		f    Framing
		raw  string
	}{
		{"line", LineFraming, big + "\n"},
		{"header", HeaderFraming, string(appendFrame(nil, HeaderFraming, []byte(big)))},
		// A huge declared length is refused before reading the body.
		{"header-claim", HeaderFraming, "Content-Length: 9999999999999\r\n\r\n"},
		{"header-line", HeaderFraming, "X: " + strings.Repeat("b", 5000) + "\r\n"},
		{"header-count", HeaderFraming, strings.Repeat("X: y\r\n", 100)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := jsonrpcRawPeer(t, &Options{Framing: tc.f, MaxMessageSize: 100})
			r.nc.SetWriteDeadline(time.Now().Add(10 * time.Second))
			go r.nc.Write([]byte(tc.raw)) // may fail once c has closed
			jsonrpcWaitDone(t, c)
			if !errors.Is(c.Err(), ErrTooLarge) {
				t.Fatalf("Err = %v", c.Err())
			}
			err := c.Call(context.Background(), "x", nil, nil)
			if !errors.Is(err, ErrClosed) || !errors.Is(err, ErrTooLarge) {
				t.Fatalf("Call after: %v", err)
			}
		})
	}
}

func TestJSONRPCMaxBatch(t *testing.T) {
	_, r := jsonrpcRawPeer(t, &Options{Framing: LineFraming, MaxBatch: 3, Handler: jsonrpcMath})
	r.send(`[1,2,3,4]`)
	jsonrpcSame(t, r.recv(), `{"jsonrpc":"2.0","error":{"code":-32600,"message":"batch too large"},"id":null}`)
	r.send(`[{"jsonrpc":"2.0","method":"add","params":[1],"id":1},2,3]`)
	jsonrpcSame(t, r.recv(), `[{"jsonrpc":"2.0","result":1,"id":1},
		{"jsonrpc":"2.0","error":{"code":-32600,"message":"invalid request"},"id":null},
		{"jsonrpc":"2.0","error":{"code":-32600,"message":"invalid request"},"id":null}]`)
}

func TestJSONRPCMaxConcurrent(t *testing.T) {
	for _, limit := range []int{1, 3} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			var running, peak atomic.Int32
			var mu sync.Mutex
			var order []int
			h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
				n := running.Add(1)
				defer running.Add(-1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				var i []int
				json.Unmarshal(req.Params, &i)
				mu.Lock()
				order = append(order, i[0])
				mu.Unlock()
				time.Sleep(time.Millisecond)
				return i[0], nil
			})
			a, _ := jsonrpcPair(t, nil, &Options{Handler: h, MaxConcurrent: limit})
			ctx := jsonrpcCtx(t)
			// Batch keeps arrival order for MaxConcurrent 1; then many
			// concurrent callers for the peak.
			const n = 20
			calls := make([]BatchCall, n)
			for i := range calls {
				calls[i] = BatchCall{Method: "n", Params: []int{i}, Notify: true}
			}
			if err := a.Batch(ctx, calls); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					var got int
					if err := a.Call(ctx, "n", []int{n + i}, &got); err != nil || got != n+i {
						t.Errorf("call %d = %d, %v", i, got, err)
					}
				}(i)
			}
			wg.Wait()
			if p := peak.Load(); p > int32(limit) {
				t.Fatalf("peak %d handlers, limit %d", p, limit)
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				mu.Lock()
				l := len(order)
				mu.Unlock()
				if l == 2*n || time.Now().After(deadline) {
					break
				}
				time.Sleep(time.Millisecond)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(order) != 2*n {
				t.Fatalf("%d handled", len(order))
			}
			// A batch runs in order on one handler goroutine.
			next := 0
			for _, v := range order {
				if v < n {
					if v != next {
						t.Fatalf("batch order %v", order)
					}
					next++
				}
			}
		})
	}
}

// With a tiny queue the reader waits for handlers instead of growing
// memory, and every request is still answered.
func TestJSONRPCQueueBackPressure(t *testing.T) {
	release := make(chan struct{})
	var started atomic.Int32
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		if started.Add(1) == 1 {
			<-release
		}
		return "ok", nil
	})
	a, b := jsonrpcPair(t, nil, &Options{Handler: h, MaxConcurrent: 1, MaxQueuedBytes: 1})
	ctx := jsonrpcCtx(t)
	var wg sync.WaitGroup
	var done atomic.Int32
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := a.Call(ctx, "x", nil, nil); err != nil {
				t.Error(err)
			}
			done.Add(1)
		}()
	}
	time.Sleep(50 * time.Millisecond)
	b.mu.Lock()
	queued := len(b.queue)
	b.mu.Unlock()
	if queued > 1 || done.Load() != 0 {
		t.Fatalf("queued %d, done %d while blocked", queued, done.Load())
	}
	close(release)
	wg.Wait()
}

func TestJSONRPCCancel(t *testing.T) {
	cancelled := make(chan struct{})
	entered := make(chan struct{})
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		if req.Method != "slow" {
			return nil, errors.New("not slow")
		}
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	})
	opt := &Options{Handler: h, CancelMethod: "$/cancelRequest"}
	a, _ := jsonrpcPair(t, opt, opt)
	ctx, cancel := context.WithCancel(jsonrpcCtx(t))
	errc := make(chan error, 1)
	go func() { errc <- a.Call(ctx, "slow", nil, nil) }()
	<-entered
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("Call = %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("handler not cancelled through $/cancelRequest")
	}
	// The connection still works, and a late response is dropped.
	if err := a.Call(context.Background(), "nope", nil, nil); err == nil {
		t.Fatal("expected handler error")
	}
	if err := a.Call(ctx, "x", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Call with done ctx = %v", err)
	}
}

func TestJSONRPCClose(t *testing.T) {
	entered := make(chan struct{})
	handlerDone := make(chan struct{})
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		if req.Method == "exit" {
			return nil, req.Conn().Close() // Close from a handler must not deadlock
		}
		close(entered)
		<-ctx.Done()
		close(handlerDone)
		return nil, nil
	})
	a, b := jsonrpcPair(t, nil, &Options{Handler: h})
	errc := make(chan error, 1)
	go func() { errc <- a.Call(context.Background(), "hang", nil, nil) }()
	<-entered
	b.Close()
	<-handlerDone
	jsonrpcWaitDone(t, b)
	if !errors.Is(b.Err(), ErrClosed) {
		t.Fatalf("b.Err = %v", b.Err())
	}
	if err := <-errc; !errors.Is(err, ErrClosed) {
		t.Fatalf("pending Call = %v", err)
	}
	jsonrpcWaitDone(t, a)
	if err := a.Notify(context.Background(), "x", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Notify after close = %v", err)
	}
	if b.Close() != nil {
		t.Fatal("second Close returned an error")
	}

	c, d := jsonrpcPair(t, nil, &Options{Handler: h})
	c.Notify(context.Background(), "exit", nil)
	jsonrpcWaitDone(t, d)
	jsonrpcWaitDone(t, c)
}

func TestJSONRPCPeerEOF(t *testing.T) {
	c, r := jsonrpcRawPeer(t, nil)
	r.nc.Close()
	jsonrpcWaitDone(t, c)
	if c.Err() == nil {
		t.Fatal("Err nil after peer closed")
	}
}

// FuzzJSONRPCRead feeds arbitrary bytes to a connection and checks it
// neither panics nor hangs.
func FuzzJSONRPCRead(f *testing.F) {
	f.Add([]byte("Content-Length: 2\r\n\r\n{}"), false)
	f.Add([]byte(`{"jsonrpc":"2.0","method":"echo","params":[1],"id":1}`+"\n"), true)
	f.Add([]byte(`[{"jsonrpc":"2.0","method":"echo","id":"a"},{"jsonrpc":"2.0","result":1,"id":1},5]`+"\n"), true)
	f.Add([]byte(`{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":1}}`+"\n"), true)
	f.Fuzz(func(t *testing.T, data []byte, line bool) {
		fr := Framing(HeaderFraming)
		if line {
			fr = LineFraming
		}
		rwc := &jsonrpcFuzzRWC{r: bytes.NewReader(data)}
		c := New(rwc, &Options{Framing: fr, Handler: jsonrpcMath, MaxMessageSize: 4096,
			MaxBatch: 8, CancelMethod: "$/cancelRequest"})
		select {
		case <-c.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("hang")
		}
	})
}

// jsonrpcFuzzRWC reads from r and discards writes.
type jsonrpcFuzzRWC struct {
	r io.Reader
}

func (f *jsonrpcFuzzRWC) Read(p []byte) (int, error)  { return f.r.Read(p) }
func (f *jsonrpcFuzzRWC) Write(p []byte) (int, error) { return len(p), nil }
func (f *jsonrpcFuzzRWC) Close() error                { return nil }

// A call waiting behind a write that the stream does not take (the peer
// stopped reading) still returns when its ctx ends.
func TestJSONRPCWriteWaitHonoursCtx(t *testing.T) {
	p1, p2 := net.Pipe() // p2 is never read
	a := New(p1, nil)
	defer func() {
		a.Close()
		p2.Close()
		jsonrpcWaitDone(t, a)
	}()
	blocked := make(chan error, 1)
	go func() { blocked <- a.Notify(context.Background(), "stuck", nil) }()
	time.Sleep(50 * time.Millisecond) // let it take the write slot
	errc := make(chan error, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	go func() { errc <- a.Call(ctx, "x", nil, nil) }()
	go func() { errc <- a.Notify(ctx, "y", nil) }()
	for range 2 {
		select {
		case err := <-errc:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("got %v, want deadline exceeded", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("ctx ignored while waiting to write")
		}
	}
	a.Close() // the way out of the blocked write
	if err := <-blocked; !errors.Is(err, ErrClosed) {
		t.Errorf("blocked Notify = %v, want ErrClosed", err)
	}
}

// Close while the read loop waits for queue space ends the connection.
func TestJSONRPCCloseWhileQueueFull(t *testing.T) {
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	a, b := jsonrpcPair(t, nil, &Options{Handler: h, MaxConcurrent: 1, MaxQueuedBytes: 1})
	ctx := jsonrpcCtx(t)
	for i := range 3 { // one running, one queued, one waiting for space
		if err := a.Notify(ctx, "n", []int{i}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	b.Close()
	jsonrpcWaitDone(t, b)
}

// Two running requests with one ID: a cancel reaches the first, and the
// second finishing does not remove the first's entry.
func TestJSONRPCDuplicateIDCancel(t *testing.T) {
	var entered sync.WaitGroup
	entered.Add(2)
	firstDone := make(chan error, 1)
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		entered.Done()
		if req.Method == "first" {
			<-ctx.Done()
			firstDone <- ctx.Err()
			return nil, ctx.Err()
		}
		return "ok", nil
	})
	p1, p2 := net.Pipe()
	b := New(p2, &Options{Handler: h, CancelMethod: "cancel"})
	defer func() { b.Close(); p1.Close(); jsonrpcWaitDone(t, b) }()
	go io.Copy(io.Discard, p1)
	for _, m := range []string{
		`{"jsonrpc":"2.0","id":7,"method":"first"}`,
		`{"jsonrpc":"2.0","id":7,"method":"second"}`,
	} {
		if _, err := p1.Write(appendFrame(nil, HeaderFraming, []byte(m))); err != nil {
			t.Fatal(err)
		}
	}
	entered.Wait()
	time.Sleep(20 * time.Millisecond) // let "second" finish
	if _, err := p1.Write(appendFrame(nil, HeaderFraming, []byte(`{"jsonrpc":"2.0","method":"cancel","params":{"id":7}}`))); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-firstDone:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("first ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not reach the first request")
	}
}
