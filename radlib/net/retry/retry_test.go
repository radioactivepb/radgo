package retry

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock advances its time by each Sleep instead of waiting.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	if d > 0 {
		c.now = c.now.Add(d)
	}
	return nil
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *fakeClock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}

func half() float64 { return 0.5 }

var errBoom = errors.New("boom")

func TestDelays(t *testing.T) {
	clk := newFakeClock()
	b := NewBackoff(&Options{Initial: 100 * time.Millisecond, Max: time.Second, MaxAttempts: -1, Clock: clk, Rand: half})
	want := []time.Duration{50, 100, 200, 400, 500, 500, 500}
	for i, w := range want {
		d, err := b.Next(errBoom)
		if err != nil {
			t.Fatal(err)
		}
		if d != w*time.Millisecond {
			t.Errorf("delay %d = %v, want %v", i+1, d, w*time.Millisecond)
		}
	}
	if b.Attempts() != len(want) {
		t.Errorf("Attempts = %d", b.Attempts())
	}
	b.Reset()
	if d, _ := b.Next(nil); d != 50*time.Millisecond || b.Attempts() != 1 {
		t.Errorf("after Reset: %v, %d", d, b.Attempts())
	}
}

func TestDefaultsAndClamps(t *testing.T) {
	for _, tc := range []struct {
		r    float64
		want time.Duration
	}{{0, 0}, {-1, 0}, {math.NaN(), 0}, {1, DefaultInitial - 1}, {2, DefaultInitial - 1}} {
		b := NewBackoff(&Options{Clock: newFakeClock(), Rand: func() float64 { return tc.r }})
		d, err := b.Next(nil)
		if err != nil || d < 0 || d > tc.want {
			t.Errorf("Rand %v: %v, %v", tc.r, d, err)
		}
	}
	// Multiplier below 1 means a constant ceiling.
	b := NewBackoff(&Options{Multiplier: 0.5, Clock: newFakeClock(), Rand: half})
	for range 3 {
		if d, _ := b.Next(nil); d != DefaultInitial/2 {
			t.Fatalf("constant ceiling: %v", d)
		}
	}
	// Huge exponents stay at Max.
	b = NewBackoff(&Options{Multiplier: 1e10, MaxAttempts: -1, Clock: newFakeClock(), Rand: func() float64 { return 0.999 }})
	for range 2000 {
		d, err := b.Next(nil)
		if err != nil || d < 0 || d > DefaultMax {
			t.Fatalf("huge exponent: %v, %v", d, err)
		}
	}
}

func TestDoSucceeds(t *testing.T) {
	clk := newFakeClock()
	calls := 0
	var seen []int
	err := Do(context.Background(), &Options{Clock: clk, Rand: half, OnRetry: func(n int, err error, d time.Duration) {
		if !errors.Is(err, errBoom) {
			t.Errorf("OnRetry err %v", err)
		}
		seen = append(seen, n)
	}}, func(context.Context) error {
		if calls++; calls < 3 {
			return errBoom
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err %v calls %d", err, calls)
	}
	if len(seen) != 2 || seen[0] != 1 || seen[1] != 2 {
		t.Errorf("OnRetry attempts %v", seen)
	}
	if s := clk.Sleeps(); len(s) != 2 || s[0] != DefaultInitial/2 || s[1] != DefaultInitial {
		t.Errorf("sleeps %v", s)
	}
}

func TestDoMaxAttempts(t *testing.T) {
	calls := 0
	err := Do(context.Background(), &Options{MaxAttempts: 4, Clock: newFakeClock()}, func(context.Context) error {
		calls++
		return errBoom
	})
	if calls != 4 || !errors.Is(err, ErrExhausted) || !errors.Is(err, errBoom) {
		t.Fatalf("calls %d err %v", calls, err)
	}
	if !strings.Contains(err.Error(), "4 attempts") || !strings.HasPrefix(err.Error(), "retry: ") {
		t.Errorf("message %q", err)
	}
}

func TestDoMaxElapsed(t *testing.T) {
	clk := newFakeClock()
	calls := 0
	err := Do(context.Background(), &Options{Initial: time.Second, Multiplier: 1, MaxAttempts: -1, MaxElapsed: 10 * time.Second, Clock: clk, Rand: func() float64 { return 0.9999 }}, func(context.Context) error {
		calls++
		return errBoom
	})
	if !errors.Is(err, ErrExhausted) || !errors.Is(err, errBoom) {
		t.Fatalf("err %v", err)
	}
	// Each wait is just under 1 s; the 11th would end past 10 s.
	if calls != 11 {
		t.Errorf("calls %d", calls)
	}
	if el := clk.Now().Sub(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); el > 10*time.Second {
		t.Errorf("elapsed %v", el)
	}
}

func TestDoPermanent(t *testing.T) {
	calls := 0
	err := Do(context.Background(), &Options{Clock: newFakeClock()}, func(context.Context) error {
		calls++
		return Permanent(errBoom)
	})
	if calls != 1 || !errors.Is(err, errBoom) || errors.Is(err, ErrExhausted) || err.Error() != "boom" {
		t.Fatalf("calls %d err %v", calls, err)
	}
	if Permanent(nil) != nil || After(nil, time.Second) != nil {
		t.Error("nil wrappers")
	}
}

func TestDoRetryAfter(t *testing.T) {
	clk := newFakeClock()
	calls := 0
	err := Do(context.Background(), &Options{Clock: clk}, func(context.Context) error {
		switch calls++; calls {
		case 1:
			return After(errBoom, 7*time.Second)
		case 2:
			return &StatusError{StatusCode: 429, RetryAfter: 3 * time.Second}
		case 3:
			return After(errBoom, -time.Second)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s := clk.Sleeps()
	if len(s) != 3 || s[0] != 7*time.Second || s[1] != 3*time.Second || s[2] != 0 {
		t.Errorf("sleeps %v", s)
	}

	// Negative: any delay.
	first := true
	err = Do(context.Background(), &Options{Clock: newFakeClock(), MaxRetryAfter: -1}, func(context.Context) error {
		if first {
			first = false
			return After(errors.New("busy"), 24*time.Hour)
		}
		return nil
	})
	if err != nil {
		t.Errorf("no limit: %v", err)
	}
	// Longer than MaxRetryAfter: give up.
	err = Do(context.Background(), &Options{Clock: newFakeClock(), MaxRetryAfter: time.Minute}, func(context.Context) error {
		return After(errBoom, time.Hour)
	})
	if !errors.Is(err, ErrExhausted) || !errors.Is(err, errBoom) {
		t.Errorf("long Retry-After: %v", err)
	}
	// Past MaxElapsed: give up.
	err = Do(context.Background(), &Options{Clock: newFakeClock(), MaxElapsed: time.Minute}, func(context.Context) error {
		return After(errBoom, 2*time.Minute)
	})
	if !errors.Is(err, ErrExhausted) {
		t.Errorf("Retry-After past MaxElapsed: %v", err)
	}
}

func TestDoContext(t *testing.T) {
	// Cancelled while waiting (system clock).
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	start := time.Now()
	err := Do(ctx, &Options{Initial: time.Hour, Rand: half}, func(context.Context) error { return errBoom })
	if !errors.Is(err, context.Canceled) || !errors.Is(err, errBoom) {
		t.Fatalf("err %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("did not return promptly")
	}

	// Already cancelled: fn is not called.
	called := false
	err = Do(ctx, nil, func(context.Context) error { called = true; return nil })
	if called || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ctx: called %v err %v", called, err)
	}

	// fn's own context error is returned as it is.
	ctx2, cancel2 := context.WithCancel(context.Background())
	ferr := errors.Join(errBoom, context.Canceled)
	err = Do(ctx2, &Options{Clock: newFakeClock()}, func(context.Context) error { cancel2(); return ferr })
	if err != ferr {
		t.Errorf("fn ctx error: %v", err)
	}

	// Backoff.Wait with no error.
	if err := NewBackoff(nil).Wait(ctx, nil); !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "retry: ") {
		t.Errorf("Wait nil err: %v", err)
	}
}

func TestBackoffExhaustedNilErr(t *testing.T) {
	b := NewBackoff(&Options{MaxAttempts: 1, Clock: newFakeClock()})
	_, err := b.Next(nil)
	if !errors.Is(err, ErrExhausted) || b.Attempts() != 0 {
		t.Errorf("%v %d", err, b.Attempts())
	}
}

func TestOptionsCopied(t *testing.T) {
	o := &Options{Initial: time.Second, Clock: newFakeClock(), Rand: half}
	b := NewBackoff(o)
	o.Initial = time.Hour
	if d, _ := b.Next(nil); d != 500*time.Millisecond {
		t.Errorf("options not copied: %v", d)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2015, 10, 21, 7, 28, 0, 0, time.UTC)
	for _, tc := range []struct {
		v  string
		d  time.Duration
		ok bool
	}{
		{"120", 120 * time.Second, true},
		// The two examples of RFC 9110, section 10.2.3.
		{"Fri, 31 Dec 1999 23:59:59 GMT", 0, true}, // past at now

		{" 0 ", 0, true},
		{"007", 7 * time.Second, true},
		{"99999999999999999999999", math.MaxInt64, true},
		{"9223372037", math.MaxInt64, true},
		{"9223372036", 9223372036 * time.Second, true},
		{"Wed, 21 Oct 2015 07:30:00 GMT", 2 * time.Minute, true},
		{"Wednesday, 21-Oct-15 07:29:00 GMT", time.Minute, true},
		{"Wed Oct 21 07:28:30 2015", 30 * time.Second, true},
		{"Tue, 20 Oct 2015 07:28:00 GMT", 0, true},
		{"", 0, false},
		{"-5", 0, false},
		{"1.5", 0, false},
		{"12a", 0, false},
		{"soon", 0, false},
		{strings.Repeat("1", 65), 0, false},
	} {
		d, ok := ParseRetryAfter(tc.v, now)
		if d != tc.d || ok != tc.ok {
			t.Errorf("ParseRetryAfter(%q) = %v, %v; want %v, %v", tc.v, d, ok, tc.d, tc.ok)
		}
	}
}

func FuzzParseRetryAfter(f *testing.F) {
	for _, s := range []string{"120", "Wed, 21 Oct 2015 07:30:00 GMT", "", "99999999999999999999", "Sun Nov  6 08:49:37 1994"} {
		f.Add(s)
	}
	now := time.Date(2015, 10, 21, 7, 28, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, v string) {
		d, ok := ParseRetryAfter(v, now)
		if d < 0 || (!ok && d != 0) {
			t.Fatalf("%q: %v %v", v, d, ok)
		}
	})
}

func TestResponseError(t *testing.T) {
	for code, want := range map[int]bool{200: false, 204: false, 301: false, 400: false, 404: false, 501: false,
		408: true, 429: true, 500: true, 502: true, 503: true, 504: true} {
		resp := &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{}}
		err := ResponseError(resp)
		if (err != nil) != want {
			t.Errorf("%d: %v", code, err)
		}
	}
	resp := &http.Response{StatusCode: 503, Status: "503 Service Unavailable", Header: http.Header{"Retry-After": {"30"}}}
	err := ResponseError(resp)
	var se *StatusError
	if !errors.As(err, &se) || se.RetryAfter != 30*time.Second || se.StatusCode != 503 {
		t.Fatalf("%#v", err)
	}
	if err.Error() != "retry: HTTP 503 Service Unavailable" {
		t.Errorf("message %q", err)
	}
	if d, ok := retryAfter(err); !ok || d != 30*time.Second {
		t.Errorf("hint %v %v", d, ok)
	}
	if _, ok := retryAfter(&StatusError{StatusCode: 500}); ok {
		t.Error("hint without Retry-After")
	}
	if s := (&StatusError{StatusCode: 429}).Error(); s != "retry: HTTP 429 Too Many Requests" {
		t.Errorf("message %q", s)
	}
}

// The date in RFC 9110's example, seen two minutes before it.
func TestParseRetryAfterRFCDate(t *testing.T) {
	now := time.Date(1999, 12, 31, 23, 57, 59, 0, time.UTC)
	if d, ok := ParseRetryAfter("Fri, 31 Dec 1999 23:59:59 GMT", now); d != 2*time.Minute || !ok {
		t.Errorf("got %v %v", d, ok)
	}
}
