package sse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// TestClientTooLargeGivesUp is issue #157: a server that resends the same
// oversized event on every connection must not be reconnected to
// forever. Stream backs off and returns ErrTooLarge after
// MaxTooLargeRetries reconnects.
func TestClientTooLargeGivesUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conns.Add(1) > 20 {
			cancel() // without the fix the client never stops; fail, don't hang
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "id: 1\ndata: ok\n\n"+manyLines(3))
	}))
	defer srv.Close()
	var delays []time.Duration
	c := &Client{HTTPClient: srv.Client(), MaxEventSize: 2000, Retry: time.Millisecond,
		OnReconnect: func(_ error, d time.Duration) { delays = append(delays, d) }}
	err := c.Stream(ctx, srv.URL, func(Event) error { return nil })
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Stream returned %v after %d connections, want ErrTooLarge", err, conns.Load())
	}
	// The first connection moves the last event ID from "" to "1"
	// (progress); the next three make none, then Stream gives up.
	want := []time.Duration{1, 2, 4, 8}
	for i := range want {
		want[i] *= time.Millisecond
	}
	if n := conns.Load(); n != 5 || !reflect.DeepEqual(delays, want) {
		t.Fatalf("%d connections, delays %v; want 5, %v", n, delays, want)
	}
}

// TestClientTooLargeProgress: an oversized event does not count toward
// MaxTooLargeRetries when the connection delivered a new event ID, and a
// negative MaxTooLargeRetries never gives up.
func TestClientTooLargeProgress(t *testing.T) {
	for _, tc := range []struct {
		name   string
		newIDs bool
		max    int
	}{{"progress", true, 1}, {"unlimited", false, -1}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var conns atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := conns.Add(1)
				if n > 6 {
					cancel()
				}
				id := 1
				if tc.newIDs {
					id = int(n)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "id: %d\ndata: ok\n\n%s", id, manyLines(3))
			}))
			defer srv.Close()
			c := &Client{HTTPClient: srv.Client(), MaxEventSize: 2000, Retry: time.Microsecond, MaxTooLargeRetries: tc.max}
			err := c.Stream(ctx, srv.URL, func(Event) error { return nil })
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Stream gave up with %v after %d connections", err, conns.Load())
			}
		})
	}
}

// TestClientTooLargeNoIDs: on a stream with no event IDs, a connection
// that delivered events before an oversized one counts as progress, so
// Stream does not give up; the delay still backs off.
func TestClientTooLargeNoIDs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := conns.Add(1)
		if n > 8 {
			cancel()
			<-r.Context().Done() // the client hangs up; no response to race with
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 10; i++ {
			fmt.Fprintf(w, "data: %d-%d\n\n", n, i)
		}
		io.WriteString(w, manyLines(3))
	}))
	defer srv.Close()
	var delays []time.Duration
	events := 0
	c := &Client{HTTPClient: srv.Client(), MaxEventSize: 2000, Retry: time.Microsecond,
		OnReconnect: func(_ error, d time.Duration) { delays = append(delays, d) }}
	err := c.Stream(ctx, srv.URL, func(Event) error { events++; return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Stream gave up with %v after %d connections, %d events", err, conns.Load(), events)
	}
	if events != 80 {
		t.Errorf("%d events, want 80", events)
	}
	// Back-off keeps doubling (capped at 64x) though the give-up count resets.
	for i, d := range delays[:min(len(delays), 7)] {
		if want := time.Microsecond << min(i+1, 6); d != want {
			t.Fatalf("delays %v: delay %d is %v, want %v", delays, i, d, want)
		}
	}
}

// TestClientTooLargeNoIDsNoEvents: a stream with no IDs whose connections
// deliver nothing before the oversized event still gives up.
func TestClientTooLargeNoIDsNoEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conns.Add(1) > 20 {
			cancel()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, manyLines(3))
	}))
	defer srv.Close()
	c := &Client{HTTPClient: srv.Client(), MaxEventSize: 2000, Retry: time.Microsecond}
	err := c.Stream(ctx, srv.URL, func(Event) error { return nil })
	if !errors.Is(err, ErrTooLarge) || conns.Load() != 4 {
		t.Fatalf("Stream returned %v after %d connections, want ErrTooLarge after 4", err, conns.Load())
	}
}
