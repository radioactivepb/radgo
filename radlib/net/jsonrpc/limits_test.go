package jsonrpc

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
)

// A negative limit means no limit (#220).
func TestJSONRPCNegativeLimits(t *testing.T) {
	for _, f := range []Framing{HeaderFraming, LineFraming} {
		n := DefaultMaxConcurrent + 2
		var running sync.WaitGroup
		running.Add(n)
		all := make(chan struct{})
		go func() { running.Wait(); close(all) }()
		h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			if req.Method == "wait" {
				// Returns only when more handlers than the default run.
				running.Done()
				select {
				case <-all:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return "ok", nil
		})
		none := &Options{Framing: f, Handler: h, MaxMessageSize: -1, MaxBatch: -1, MaxConcurrent: -1, MaxQueuedBytes: -1}
		// a takes the answers to the oversized batch below.
		a, b := jsonrpcPair(t, &Options{Framing: f, MaxBatch: 2 * DefaultMaxBatch}, none)
		if o := b.opt; o.MaxMessageSize != math.MaxInt || o.MaxBatch != math.MaxInt ||
			o.MaxConcurrent != math.MaxInt || o.MaxQueuedBytes != math.MaxInt {
			t.Fatalf("limits: %+v", o)
		}
		ctx := jsonrpcCtx(t)
		var calls sync.WaitGroup
		for range n {
			calls.Add(1)
			go func() {
				defer calls.Done()
				if err := a.Call(ctx, "wait", nil, nil); err != nil {
					t.Error(err)
				}
			}()
		}
		calls.Wait()
		// Over the default message size.
		big := strings.Repeat("a", DefaultMaxMessageSize)
		if err := a.Call(ctx, "big", []string{big}, nil); err != nil {
			t.Fatal(err)
		}
		// Over the default batch size.
		batch := make([]BatchCall, DefaultMaxBatch+1)
		for i := range batch {
			batch[i] = BatchCall{Method: "x"}
		}
		if err := a.Batch(ctx, batch); err != nil {
			t.Fatal(err)
		}
		for _, c := range batch {
			if c.Err != nil {
				t.Fatal(c.Err)
			}
		}
	}
}
