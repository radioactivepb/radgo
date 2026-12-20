package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

// A notification and the requests started after it from one goroutine
// reach the peer in that order, before anyone waits for an answer.
func TestJSONRPCStartOrder(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, req.Method)
		return len(seen), nil
	})
	a, _ := jsonrpcPair(t, nil, &Options{Handler: h, MaxConcurrent: 1})
	ctx := jsonrpcCtx(t)
	var ps []*Pending
	var res [3]int
	for i, m := range []string{"one", "two", "three"} {
		if err := a.Notify(ctx, "change", nil); err != nil {
			t.Fatal(err)
		}
		p, err := a.Start(ctx, m, nil, &res[i])
		if err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
	for i := len(ps) - 1; i >= 0; i-- {
		if err := ps[i].Wait(); err != nil {
			t.Fatal(err)
		}
		<-ps[i].Done()
	}
	want := []string{"change", "one", "change", "two", "change", "three"}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != len(want) {
		t.Fatalf("seen %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("seen %v, want %v", seen, want)
		}
	}
	if res != [3]int{2, 4, 6} {
		t.Errorf("results %v", res)
	}
}

// Wait returns the peer's error, the same to every waiter.
func TestJSONRPCStartError(t *testing.T) {
	a, _ := jsonrpcPair(t, nil, &Options{Handler: jsonrpcMath})
	p, err := a.Start(jsonrpcCtx(t), "fail", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = p.Wait() }()
	}
	wg.Wait()
	var e *Error
	for _, err := range errs {
		if !errors.As(err, &e) || err != errs[0] {
			t.Fatalf("Wait = %v", errs)
		}
	}
	var sum int
	p, err = a.Start(jsonrpcCtx(t), "add", []int{2, 3}, &sum)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil || sum != 5 {
		t.Fatalf("add = %d, %v", sum, err)
	}
	if _, err := a.Start(jsonrpcCtx(t), "add", 7, nil); err == nil {
		t.Error("Start with non-object params succeeded")
	}
}

// ctx ending after the write fails Wait with ctx's error and cancels the
// handler through CancelMethod; a ctx already done fails Start.
func TestJSONRPCStartCancel(t *testing.T) {
	entered, cancelled := make(chan struct{}), make(chan struct{})
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	})
	opt := &Options{Handler: h, CancelMethod: "$/cancelRequest"}
	a, _ := jsonrpcPair(t, opt, opt)
	ctx, cancel := context.WithCancel(jsonrpcCtx(t))
	p, err := a.Start(ctx, "slow", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	select {
	case <-p.Done():
		t.Fatal("Done closed before the answer")
	default:
	}
	cancel()
	if err := p.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait = %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("handler not cancelled")
	}
	if _, err := a.Start(ctx, "x", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start with done ctx = %v", err)
	}
	a.mu.Lock()
	n := len(a.pending)
	a.mu.Unlock()
	if n != 0 {
		t.Errorf("%d pending entries left", n)
	}
}

// Close fails a waiting request with ErrClosed, and Start after it.
func TestJSONRPCStartClose(t *testing.T) {
	entered := make(chan struct{})
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	a, _ := jsonrpcPair(t, nil, &Options{Handler: h})
	var raw json.RawMessage
	p, err := a.Start(jsonrpcCtx(t), "slow", map[string]int{"a": 1}, &raw)
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	a.Close()
	if err := p.Wait(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Wait = %v", err)
	}
	if _, err := a.Start(jsonrpcCtx(t), "x", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Start after Close = %v", err)
	}
}
