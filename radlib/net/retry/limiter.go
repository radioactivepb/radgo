package retry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"
)

// ErrExceedsBurst is returned by [Limiter.WaitN] when n is larger than the
// limiter's burst, so it could never be allowed.
var ErrExceedsBurst = errors.New("retry: n exceeds the limiter's burst")

// LimiterOptions configure a [Limiter]. A nil *LimiterOptions means all
// defaults.
type LimiterOptions struct {
	// Clock supplies the time and the waits. Nil means the system clock.
	Clock Clock
}

// Limiter is a token bucket: it holds up to burst tokens, gains rate tokens
// per second, and each event (a request, or a byte with [NewReader] and
// [NewWriter]) takes one. The bucket starts full. Waiters are served in
// the order they arrive: a waiter takes its tokens at once, leaving the
// bucket in debt, so a large request is not starved by small ones.
//
// Create it with [NewLimiter]. A Limiter is safe for concurrent use.
type Limiter struct {
	rate  float64 // tokens per second, may be +Inf
	burst float64
	size  int // burst, exact where float64 cannot hold it
	clock Clock

	mu     sync.Mutex
	tokens float64 // may be negative while waiters are pending
	last   time.Time
	tail   time.Time // when the last waiter in the queue may go on
}

// NewLimiter returns a Limiter allowing rate events per second on average
// and bursts of up to burst events. A rate of math.Inf(1) allows every
// event at once. NewLimiter panics if rate is not positive (or is NaN) or
// burst is less than 1.
func NewLimiter(rate float64, burst int, opt *LimiterOptions) *Limiter {
	if !(rate > 0) || burst < 1 {
		panic(fmt.Sprintf("retry: NewLimiter(%v, %d): rate must be > 0 and burst >= 1", rate, burst))
	}
	l := &Limiter{rate: rate, burst: float64(burst), size: burst, clock: systemClock{}}
	if opt != nil && opt.Clock != nil {
		l.clock = opt.Clock
	}
	l.tokens = l.burst
	l.last = l.clock.Now()
	return l
}

// Rate returns the limiter's rate in events per second.
func (l *Limiter) Rate() float64 { return l.rate }

// Burst returns the limiter's burst size in events.
func (l *Limiter) Burst() int { return l.size }

// refill adds the tokens earned since the last call. l.mu must be held.
func (l *Limiter) refill(now time.Time) {
	if dt := now.Sub(l.last); dt > 0 {
		l.tokens = min(l.burst, l.tokens+dt.Seconds()*l.rate)
		l.last = now
	}
}

// chunk returns the most bytes a reader or writer handles at once.
func (l *Limiter) chunk() int {
	if math.IsInf(l.rate, 1) {
		return math.MaxInt
	}
	return l.size
}

// Allow is AllowN(1).
func (l *Limiter) Allow() bool { return l.AllowN(1) }

// AllowN takes n tokens and reports true if they are available now, or
// takes nothing and reports false. It never waits. n <= 0 reports true.
func (l *Limiter) AllowN(n int) bool {
	if n <= 0 || math.IsInf(l.rate, 1) {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refill(l.clock.Now())
	if l.tokens < float64(n) {
		return false
	}
	l.tokens -= float64(n)
	return true
}

// Wait is WaitN(ctx, 1).
func (l *Limiter) Wait(ctx context.Context) error { return l.WaitN(ctx, 1) }

// WaitN waits until n tokens are available and takes them. It returns
// [ErrExceedsBurst] if n is larger than the burst, or ctx.Err() if ctx is
// done before the tokens are. The tokens of a wait that ctx ended are
// given back when nobody has queued behind it. Otherwise those behind
// keep their times and the tokens are lost: handing them to a later
// caller could let more through than rate and burst allow.
// n <= 0 returns at once (with ctx.Err() if ctx is done).
func (l *Limiter) WaitN(ctx context.Context, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if n <= 0 || math.IsInf(l.rate, 1) {
		return nil
	}
	if n > l.size {
		return ErrExceedsBurst
	}
	l.mu.Lock()
	now := l.clock.Now()
	l.refill(now)
	l.tokens -= float64(n)
	debt := -l.tokens
	if debt <= 0 {
		l.mu.Unlock()
		return nil
	}
	wait := l.duration(debt)
	at, ahead := now.Add(wait), l.tail
	l.tail = at
	l.mu.Unlock()
	if err := l.clock.Sleep(ctx, wait); err != nil {
		l.cancel(n, at, ahead)
		return err
	}
	return nil
}

// duration returns how long it takes to earn tokens.
func (l *Limiter) duration(tokens float64) time.Duration {
	if d := math.Ceil(tokens / l.rate * float64(time.Second)); d < math.MaxInt64 {
		return time.Duration(d)
	}
	return math.MaxInt64
}

// cancel gives back the n tokens of the waiter that was to go on at at,
// behind the one at ahead, if it is still the last in the queue.
func (l *Limiter) cancel(n int, at, ahead time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !at.Equal(l.tail) {
		return
	}
	l.refill(l.clock.Now())
	l.tokens = min(l.burst, l.tokens+float64(n))
	l.tail = ahead
}

// NewReader returns a reader that reads from r no faster than l allows,
// taking one token per byte. Each Read reads at most l.Burst() bytes
// (any number when the rate is infinite), then
// waits for the tokens of the bytes it got, so the data is returned even
// when the wait fails; the error is then ctx.Err().
//
// ctx is kept for the reader's waits, against API.md's rule that contexts
// are not stored, because io.Reader has no per-call context; cancel it to
// stop a reader that is waiting. The reader is for use by one goroutine.
func NewReader(ctx context.Context, r io.Reader, l *Limiter) io.Reader {
	return &reader{ctx, r, l}
}

type reader struct {
	ctx context.Context
	r   io.Reader
	l   *Limiter
}

func (r *reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if b := r.l.chunk(); len(p) > b {
		p = p[:b]
	}
	n, err := r.r.Read(p)
	if n > 0 {
		if werr := r.l.WaitN(r.ctx, n); werr != nil {
			return n, werr
		}
	}
	return n, err
}

// NewWriter returns a writer that writes to w no faster than l allows,
// taking one token per byte. It waits before writing each piece of at
// most l.Burst() bytes; when a wait fails, Write returns the bytes written
// so far and ctx.Err().
//
// ctx is kept for the writer's waits, as for [NewReader]. The writer is
// for use by one goroutine.
func NewWriter(ctx context.Context, w io.Writer, l *Limiter) io.Writer {
	return &writer{ctx, w, l}
}

type writer struct {
	ctx context.Context
	w   io.Writer
	l   *Limiter
}

func (w *writer) Write(p []byte) (int, error) {
	done := 0
	b := w.l.chunk()
	for done < len(p) {
		chunk := p[done:]
		if len(chunk) > b {
			chunk = chunk[:b]
		}
		if err := w.l.WaitN(w.ctx, len(chunk)); err != nil {
			return done, err
		}
		n, err := w.w.Write(chunk)
		done += n
		if err != nil {
			return done, err
		}
		if n < len(chunk) {
			return done, io.ErrShortWrite
		}
	}
	return done, nil
}
