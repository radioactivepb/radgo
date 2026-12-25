package retry

import (
	"bytes"
	"context"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

// scriptClock stands still and hands each Sleep to run, which may cancel.
type scriptClock struct {
	now time.Time
	run func(d time.Duration) error
}

func (c *scriptClock) Now() time.Time { return c.now }
func (c *scriptClock) Sleep(_ context.Context, d time.Duration) error {
	return c.run(d)
}

// A waiter that gives up must not hand back tokens that a waiter behind
// it was already scheduled around: the next one would be let through at
// the same moment as that waiter, two bursts at once.
func TestCancelBehindKeepsSchedule(t *testing.T) {
	clk := &scriptClock{now: time.Unix(0, 0)}
	l := NewLimiter(1, 10, &LimiterOptions{Clock: clk})
	ctx := context.Background()
	var waits []time.Duration
	clk.run = func(time.Duration) error { panic("the first call must not wait") }
	l.WaitN(ctx, 10)

	// A waits; while it does, B queues behind it, then A gives up.
	clk.run = func(d time.Duration) error {
		waits = append(waits, d) // A: 10 s
		clk.run = func(d time.Duration) error {
			waits = append(waits, d) // B: 20 s
			return nil
		}
		if err := l.WaitN(ctx, 10); err != nil {
			t.Fatal(err)
		}
		return context.Canceled
	}
	l.WaitN(ctx, 10)

	clk.run = func(d time.Duration) error {
		waits = append(waits, d) // C must come after B
		return nil
	}
	l.WaitN(ctx, 10)

	want := []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second}
	if !equalDurations(waits, want) {
		t.Errorf("waits %v, want %v", waits, want)
	}
}

// A burst that float64 cannot hold exactly must stay what it was.
func TestHugeBurst(t *testing.T) {
	l := NewLimiter(1, math.MaxInt, nil)
	if got := l.Burst(); got != math.MaxInt {
		t.Errorf("Burst() = %d, want %d", got, math.MaxInt)
	}
	var out bytes.Buffer
	n, err := io.Copy(&out, NewReader(context.Background(), strings.NewReader("abc"), l))
	if n != 3 || err != nil {
		t.Errorf("read %d %v", n, err)
	}
	if n, err := NewWriter(context.Background(), &out, l).Write([]byte("abc")); n != 3 || err != nil {
		t.Errorf("write %d %v", n, err)
	}
}

// The last waiter in the queue gives its tokens back, one after the other.
func TestCancelFromTheEnd(t *testing.T) {
	clk := &scriptClock{now: time.Unix(0, 0)}
	l := NewLimiter(1, 10, &LimiterOptions{Clock: clk})
	ctx := context.Background()
	l.WaitN(ctx, 10)
	var waits []time.Duration
	clk.run = func(d time.Duration) error {
		waits = append(waits, d) // A: 10 s
		clk.run = func(d time.Duration) error {
			waits = append(waits, d) // B: 20 s
			return context.Canceled
		}
		l.WaitN(ctx, 10)
		return context.Canceled // then A, now the last
	}
	l.WaitN(ctx, 10)
	clk.run = func(d time.Duration) error {
		waits = append(waits, d) // both were given back
		return nil
	}
	l.WaitN(ctx, 10)
	want := []time.Duration{10 * time.Second, 20 * time.Second, 10 * time.Second}
	if !equalDurations(waits, want) {
		t.Errorf("waits %v, want %v", waits, want)
	}
}
