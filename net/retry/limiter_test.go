package retry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLimiterAllow(t *testing.T) {
	clk := newFakeClock()
	l := NewLimiter(10, 3, &LimiterOptions{Clock: clk})
	for i := range 3 {
		if !l.Allow() {
			t.Fatalf("Allow %d in burst", i)
		}
	}
	if l.Allow() {
		t.Fatal("Allow past burst")
	}
	clk.Advance(100 * time.Millisecond)
	if !l.Allow() || l.Allow() {
		t.Fatal("one token after 100 ms at 10/s")
	}
	clk.Advance(time.Hour)
	if l.AllowN(4) || !l.AllowN(3) {
		t.Fatal("refill is capped at burst")
	}
	if !l.AllowN(0) || !l.AllowN(-1) {
		t.Fatal("AllowN(<=0)")
	}
	if l.Rate() != 10 || l.Burst() != 3 {
		t.Error("Rate/Burst")
	}
}

func TestLimiterWaitN(t *testing.T) {
	clk := newFakeClock()
	l := NewLimiter(100, 10, &LimiterOptions{Clock: clk})
	ctx := context.Background()
	if err := l.WaitN(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if err := l.WaitN(ctx, 5); err != nil { // 5 tokens of debt: 50 ms
		t.Fatal(err)
	}
	if err := l.WaitN(ctx, 11); !errors.Is(err, ErrExceedsBurst) {
		t.Fatalf("over burst: %v", err)
	}
	if err := l.Wait(ctx); err != nil { // the fake Sleep advanced 50 ms; debt 1: 10 ms
		t.Fatal(err)
	}
	s := clk.Sleeps()
	if len(s) != 2 || s[0] != 50*time.Millisecond || s[1] != 10*time.Millisecond {
		t.Errorf("sleeps %v", s)
	}
}

// TestLimiterFIFO checks that waiters queue: each takes its tokens at once
// and waits for its place, so the waits grow with the debt ahead of it.
func TestLimiterFIFO(t *testing.T) {
	clk := &frozenClock{now: time.Unix(0, 0)}
	l := NewLimiter(10, 10, &LimiterOptions{Clock: clk})
	ctx := context.Background()
	l.WaitN(ctx, 10)
	for range 3 {
		l.WaitN(ctx, 10)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 3 * time.Second}; !equalDurations(clk.sleeps, want) {
		t.Errorf("sleeps %v, want %v", clk.sleeps, want)
	}
}

// frozenClock records sleeps but never moves.
type frozenClock struct {
	now    time.Time
	sleeps []time.Duration
	err    error
}

func (c *frozenClock) Now() time.Time { return c.now }
func (c *frozenClock) Sleep(ctx context.Context, d time.Duration) error {
	c.sleeps = append(c.sleeps, d)
	return c.err
}

func equalDurations(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestLimiterCancelReturnsTokens(t *testing.T) {
	clk := &frozenClock{now: time.Unix(0, 0), err: context.Canceled}
	l := NewLimiter(1, 5, &LimiterOptions{Clock: clk})
	l.WaitN(context.Background(), 5)
	if err := l.WaitN(context.Background(), 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	clk.err = nil
	clk.sleeps = nil
	// The cancelled waiter's 3 tokens are back: the bucket is empty, not in debt.
	l.WaitN(context.Background(), 1)
	if !equalDurations(clk.sleeps, []time.Duration{time.Second}) {
		t.Errorf("sleeps %v", clk.sleeps)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.WaitN(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("done ctx: %v", err)
	}
}

func TestLimiterInf(t *testing.T) {
	l := NewLimiter(math.Inf(1), 1, nil)
	for range 1000 {
		if !l.AllowN(100) {
			t.Fatal("Inf rate refused")
		}
	}
	if err := l.WaitN(context.Background(), 1<<30); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	n, err := io.Copy(NewWriter(context.Background(), &buf, l), strings.NewReader(strings.Repeat("x", 100000)))
	if n != 100000 || err != nil {
		t.Fatal(n, err)
	}
}

func TestLimiterTinyRate(t *testing.T) {
	clk := &frozenClock{now: time.Unix(0, 0)}
	l := NewLimiter(1e-300, 1, &LimiterOptions{Clock: clk})
	l.Wait(context.Background())
	l.Wait(context.Background())
	if len(clk.sleeps) != 1 || clk.sleeps[0] != math.MaxInt64 {
		t.Errorf("sleeps %v", clk.sleeps)
	}
}

func TestNewLimiterPanics(t *testing.T) {
	for _, tc := range []struct {
		r float64
		b int
	}{{0, 1}, {-1, 1}, {math.NaN(), 1}, {1, 0}, {1, -1}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("NewLimiter(%v, %d) did not panic", tc.r, tc.b)
				}
			}()
			NewLimiter(tc.r, tc.b, nil)
		}()
	}
}

func TestReaderWriter(t *testing.T) {
	clk := newFakeClock()
	l := NewLimiter(1000, 100, &LimiterOptions{Clock: clk})
	data := strings.Repeat("abcdefghij", 100) // 1000 bytes
	var got bytes.Buffer
	n, err := io.Copy(&got, NewReader(context.Background(), strings.NewReader(data), l))
	if err != nil || n != 1000 || got.String() != data {
		t.Fatalf("read %d %v", n, err)
	}
	// 1000 bytes at 1000 B/s with a full 100-byte bucket: 0.9 s.
	var total time.Duration
	for _, s := range clk.Sleeps() {
		total += s
	}
	if total < 899*time.Millisecond || total > 901*time.Millisecond {
		t.Errorf("reader slept %v", total)
	}

	clk2 := newFakeClock()
	l2 := NewLimiter(1000, 100, &LimiterOptions{Clock: clk2})
	var out bytes.Buffer
	w := NewWriter(context.Background(), &out, l2)
	if n, err := w.Write([]byte(data)); n != 1000 || err != nil || out.String() != data {
		t.Fatalf("write %d %v", n, err)
	}
	total = 0
	for _, s := range clk2.Sleeps() {
		total += s
	}
	if total < 899*time.Millisecond || total > 901*time.Millisecond {
		t.Errorf("writer slept %v", total)
	}
}

func TestReaderWriterCancel(t *testing.T) {
	clk := &frozenClock{now: time.Unix(0, 0), err: context.Canceled}
	l := NewLimiter(1, 4, &LimiterOptions{Clock: clk})
	ctx := context.Background()
	r := NewReader(ctx, strings.NewReader("abcdefgh"), l)
	p := make([]byte, 16)
	if n, err := r.Read(p); n != 4 || err != nil {
		t.Fatalf("first read %d %v", n, err)
	}
	if n, err := r.Read(p); n != 4 || !errors.Is(err, context.Canceled) || string(p[:n]) != "efgh" {
		t.Fatalf("second read %d %v", n, err)
	}

	var out bytes.Buffer
	if n, err := NewWriter(ctx, &out, l).Write([]byte("abcdefgh")); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("write %d %v", n, err)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if n, err := NewReader(cctx, strings.NewReader("x"), l).Read(p); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read %d %v", n, err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

func TestWriterShort(t *testing.T) {
	l := NewLimiter(math.Inf(1), 1, nil)
	if n, err := NewWriter(context.Background(), shortWriter{}, l).Write([]byte("abcd")); n != 2 || err != io.ErrShortWrite {
		t.Fatalf("%d %v", n, err)
	}
}

// TestLimiterConcurrent runs waiters on the system clock (for -race) and
// checks the total rate.
func TestLimiterConcurrent(t *testing.T) {
	l := NewLimiter(2000, 10, nil)
	start := time.Now()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				if err := l.Wait(context.Background()); err != nil {
					t.Error(err)
				}
				l.Allow()
			}
		}()
	}
	wg.Wait()
	// 200 waits (and any allowed extras) less the 10-token burst need at
	// least 95 ms at 2000/s.
	if el := time.Since(start); el < 90*time.Millisecond {
		t.Errorf("200 events at 2000/s took %v", el)
	}
}
