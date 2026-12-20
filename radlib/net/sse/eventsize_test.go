package sse

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// manyLines is one event of n "data: x...x" lines of 1023 bytes of data
// each (1 KiB with the joining newline).
func manyLines(n int) string {
	line := "data: " + strings.Repeat("x", 1023) + "\n"
	return strings.Repeat(line, n) + "\n"
}

// TestEventSizeDefault: one event's data is bounded by default (16 MiB)
// even when every line is short (api-review/radlib.md, sse.go data
// field).
func TestEventSizeDefault(t *testing.T) {
	d := NewDecoder(strings.NewReader(manyLines(16<<10 + 1)))
	if ev, err := d.Next(); err == nil {
		t.Fatalf("16 MiB + 1 KiB event accepted (%d bytes)", len(ev.Data))
	}
	d = NewDecoder(strings.NewReader(manyLines(16 << 10)))
	if ev, err := d.Next(); err != nil || len(ev.Data) != 16<<20-1 {
		t.Fatalf("16 MiB event: %d bytes, %v", len(ev.Data), err)
	}
}

func TestSetMaxEventSize(t *testing.T) {
	if DefaultMaxEventSize != 16<<20 {
		t.Fatalf("DefaultMaxEventSize = %d", DefaultMaxEventSize)
	}
	for _, tc := range []struct {
		max, lines int
		ok         bool
	}{
		{0, 16 << 10, true}, {0, 16<<10 + 1, false},
		{-1, 20 << 10, true},
		{2047, 2, true}, {2046, 2, false}, {1023, 1, true}, {1022, 1, false},
	} {
		d := NewDecoder(strings.NewReader(manyLines(tc.lines)))
		d.SetMaxEventSize(tc.max)
		ev, err := d.Next()
		if tc.ok && (err != nil || len(ev.Data) != tc.lines*1024-1) {
			t.Errorf("max %d, %d lines: %d bytes, %v", tc.max, tc.lines, len(ev.Data), err)
		}
		if !tc.ok {
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("max %d, %d lines: %v, want ErrTooLarge", tc.max, tc.lines, err)
			}
			if _, err2 := d.Next(); err2 != err {
				t.Errorf("max %d: later Next gave %v", tc.max, err2)
			}
		}
	}
	if !errors.Is(ErrLineTooLong, ErrTooLarge) || ErrLineTooLong.Error() != "sse: line too long" {
		t.Fatal("ErrLineTooLong")
	}
}

func TestClientMaxEventSize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, manyLines(3))
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got error
	c := &Client{HTTPClient: srv.Client(), MaxEventSize: 2000, Retry: time.Hour,
		OnReconnect: func(err error, _ time.Duration) { got = err; cancel() }}
	c.Stream(ctx, srv.URL, func(Event) error { t.Error("event delivered"); return nil })
	if !errors.Is(got, ErrTooLarge) {
		t.Fatalf("reconnect after %v, want ErrTooLarge", got)
	}
}
