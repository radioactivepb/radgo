// Package retry retries failing operations with exponential backoff and
// limits the rate of requests or bytes with a token bucket.
//
// [Do] calls a function until it succeeds, waiting between attempts for a
// delay that grows exponentially from [Options.Initial] up to
// [Options.Max], with full jitter (each delay is chosen uniformly between
// zero and the current ceiling, as in "Exponential Backoff And Jitter",
// AWS Architecture Blog, 2015), so many clients failing together spread
// out instead of retrying in step. It gives up after [Options.MaxAttempts]
// attempts or [Options.MaxElapsed], and returns promptly when the context
// is cancelled.
//
//	err := retry.Do(ctx, nil, func(ctx context.Context) error {
//		resp, err := client.Do(req.WithContext(ctx))
//		if err != nil {
//			return err // network errors are retried
//		}
//		if err := retry.ResponseError(resp); err != nil {
//			resp.Body.Close()
//			return err // 429, 503 and other transient statuses, honouring Retry-After
//		}
//		defer resp.Body.Close()
//		if resp.StatusCode != http.StatusOK {
//			return retry.Permanent(fmt.Errorf("unexpected status %d", resp.StatusCode))
//		}
//		return decode(resp.Body)
//	})
//
// Every error is retried except one wrapped with [Permanent]. An error
// wrapped with [After], or a [*StatusError] carrying a Retry-After delay,
// sets the next delay to what the server asked for instead of the backoff
// delay, up to [Options.MaxRetryAfter].
//
// Long-running loops that reconnect (chat clients, sync daemons, event
// streams) use a [Backoff] directly: [Backoff.Wait] after each failure and
// [Backoff.Reset] once a connection succeeds.
//
// [Limiter] is a token bucket for requests per second or, with [NewReader]
// and [NewWriter], bytes per second. It is deliberately small: a fixed
// rate and burst, blocking waits and a non-blocking check.
//
// Time and randomness can be replaced through [Clock] and [Options.Rand],
// so tests run without sleeping.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package retry

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"time"
)

// Defaults for [Options]. A zero field in Options means the matching value
// here.
const (
	// DefaultInitial is the ceiling of the first delay.
	DefaultInitial = 250 * time.Millisecond
	// DefaultMax is the largest ceiling any delay may have.
	DefaultMax = 30 * time.Second
	// DefaultMultiplier is the factor by which the ceiling grows after each
	// failure.
	DefaultMultiplier = 2.0
	// DefaultMaxAttempts is how many times [Do] calls its function before
	// it gives up.
	DefaultMaxAttempts = 10
	// DefaultMaxRetryAfter is the longest server-requested delay that is
	// honoured; a longer one ends the retries.
	DefaultMaxRetryAfter = 10 * time.Minute
)

// Errors returned by [Do], [Backoff.Next] and [Backoff.Wait].
var (
	// ErrExhausted is matched (with errors.Is) by the error returned when
	// the attempts, the elapsed time or the server-requested delay ran past
	// their limits. The returned error also wraps the last failure.
	ErrExhausted = errors.New("retry: gave up")
)

// Options configure a retry policy. A nil *Options means all defaults. The
// functions that take one copy it; changing it afterwards has no effect.
type Options struct {
	// Initial is the ceiling of the first delay. Zero or negative means
	// DefaultInitial.
	Initial time.Duration

	// Max caps the ceiling of every delay. Zero or negative means
	// DefaultMax. It does not cap a server-requested delay
	// (see MaxRetryAfter).
	Max time.Duration

	// Multiplier is the factor the ceiling grows by after each failure.
	// Zero means DefaultMultiplier; other values below 1 mean 1 (a
	// constant ceiling).
	Multiplier float64

	// MaxAttempts is the number of attempts (calls of the function given
	// to Do, or failures given to Backoff.Next) after which the retries
	// stop. Zero means DefaultMaxAttempts; a negative value means no
	// limit, leaving MaxElapsed and the context to stop the retries.
	MaxAttempts int

	// MaxElapsed stops the retries when the next delay would end more than
	// MaxElapsed after the first attempt began (for a Backoff, after
	// NewBackoff or the last Reset). Zero or negative means no limit.
	MaxElapsed time.Duration

	// MaxRetryAfter is the longest server-requested delay (from After or a
	// StatusError) that is waited for; a longer request ends the retries
	// with an error wrapping ErrExhausted. Zero means
	// DefaultMaxRetryAfter; a negative value means no limit.
	MaxRetryAfter time.Duration

	// OnRetry, if not nil, is called on the waiting goroutine before each
	// wait with the number of failures so far (1 for the first), the error
	// being retried (nil for a Backoff.Wait without one) and the delay.
	OnRetry func(attempt int, err error, delay time.Duration)

	// Clock supplies the time and the waits. Nil means the system clock.
	Clock Clock

	// Rand returns a number in [0, 1) used to choose each jittered delay.
	// Nil means math/rand/v2's Float64. Values outside [0, 1) are clamped.
	// It is called from the goroutine that uses the Backoff.
	Rand func() float64
}

// Clock is a source of time and waits, replaceable in tests.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// Sleep waits for d, returning nil, or until ctx is done, returning
	// ctx.Err(). A d of zero or less returns at once.
	Sleep(ctx context.Context, d time.Duration) error
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Permanent marks err as not worth retrying: [Do] and [Backoff.Next]
// return it (still wrapped, so errors.Is and errors.As see the original)
// instead of waiting. Its Error is err's. Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err}
}

type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

// After marks err as retryable after exactly d, typically a delay the
// server asked for, instead of the backoff delay. A delay longer than
// [Options.MaxRetryAfter] ends the retries. Its Error is err's. After(nil,
// d) is nil; a negative d means zero.
func After(err error, d time.Duration) error {
	if err == nil {
		return nil
	}
	return &afterError{err, max(d, 0)}
}

type afterError struct {
	err error
	d   time.Duration
}

func (e *afterError) Error() string { return e.err.Error() }
func (e *afterError) Unwrap() error { return e.err }

// retryAfter reports the server-requested delay carried by err, if any.
func retryAfter(err error) (time.Duration, bool) {
	var ae *afterError
	if errors.As(err, &ae) {
		return ae.d, true
	}
	var se *StatusError
	if errors.As(err, &se) && se.RetryAfter > 0 {
		return se.RetryAfter, true
	}
	return 0, false
}

type exhaustedError struct {
	why string
	err error // last failure, may be nil
}

func (e *exhaustedError) Error() string {
	if e.err == nil {
		return "retry: gave up " + e.why
	}
	return "retry: gave up " + e.why + ": " + e.err.Error()
}

func (e *exhaustedError) Unwrap() []error {
	if e.err == nil {
		return []error{ErrExhausted}
	}
	return []error{ErrExhausted, e.err}
}

// Backoff tracks one run of failures and the delays between them. Create
// it with [NewBackoff]. A Backoff is for use by one goroutine at a time.
type Backoff struct {
	opt      Options
	failures int
	start    time.Time
}

// NewBackoff returns a Backoff for the policy in opt (nil means the
// defaults). The elapsed time counts from this call.
func NewBackoff(opt *Options) *Backoff {
	b := &Backoff{}
	if opt != nil {
		b.opt = *opt
	}
	o := &b.opt
	if o.Initial <= 0 {
		o.Initial = DefaultInitial
	}
	if o.Max <= 0 {
		o.Max = DefaultMax
	}
	if o.Multiplier == 0 {
		o.Multiplier = DefaultMultiplier
	} else if !(o.Multiplier >= 1) { // also NaN
		o.Multiplier = 1
	}
	if o.MaxAttempts == 0 {
		o.MaxAttempts = DefaultMaxAttempts
	}
	if o.MaxRetryAfter == 0 {
		o.MaxRetryAfter = DefaultMaxRetryAfter
	} else if o.MaxRetryAfter < 0 {
		o.MaxRetryAfter = math.MaxInt64
	}
	if o.Clock == nil {
		o.Clock = systemClock{}
	}
	if o.Rand == nil {
		o.Rand = rand.Float64
	}
	b.start = o.Clock.Now()
	return b
}

// Reset forgets the failures so far and restarts the elapsed time, as
// after a successful connection.
func (b *Backoff) Reset() {
	b.failures = 0
	b.start = b.opt.Clock.Now()
}

// Attempts returns the number of failures recorded by [Backoff.Next] since
// [NewBackoff] or the last [Backoff.Reset].
func (b *Backoff) Attempts() int { return b.failures }

// ceiling returns the ceiling of the delay after failure n (1-based).
func (b *Backoff) ceiling(n int) time.Duration {
	c := float64(b.opt.Initial) * math.Pow(b.opt.Multiplier, float64(n-1))
	if !(c < float64(b.opt.Max)) { // also +Inf and NaN
		return b.opt.Max
	}
	return time.Duration(c)
}

// Next records a failure and returns how long to wait before the next
// attempt. err is the failure (it may be nil). Next returns a non-nil
// error instead of a delay when err is [Permanent] (err itself) or when a
// limit of the policy is reached (an error wrapping [ErrExhausted] and
// err); Next then records nothing.
func (b *Backoff) Next(err error) (time.Duration, error) {
	var pe *permanentError
	if err != nil && errors.As(err, &pe) {
		return 0, err
	}
	n := b.failures + 1
	if b.opt.MaxAttempts > 0 && n >= b.opt.MaxAttempts {
		return 0, &exhaustedError{fmt.Sprintf("after %d attempts", n), err}
	}
	d, hinted := retryAfter(err)
	if hinted {
		if d > b.opt.MaxRetryAfter {
			return 0, &exhaustedError{fmt.Sprintf("(server asked to wait %v, more than %v)", d, b.opt.MaxRetryAfter), err}
		}
	} else {
		r := b.opt.Rand()
		if !(r >= 0) { // also NaN
			r = 0
		} else if r >= 1 {
			r = math.Nextafter(1, 0)
		}
		d = time.Duration(r * float64(b.ceiling(n)))
	}
	if b.opt.MaxElapsed > 0 && b.opt.Clock.Now().Add(d).Sub(b.start) > b.opt.MaxElapsed {
		return 0, &exhaustedError{fmt.Sprintf("after %d attempts (time limit %v)", n, b.opt.MaxElapsed), err}
	}
	b.failures = n
	return d, nil
}

// Wait calls [Backoff.Next] for err and waits for the delay it returns.
// It returns nil when it is time for the next attempt, Next's error when
// the retries should stop, or an error wrapping ctx.Err() (and err) when
// ctx is done first. [Options.OnRetry] is called before waiting.
func (b *Backoff) Wait(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return ctxError(cerr, err)
	}
	d, nerr := b.Next(err)
	if nerr != nil {
		return nerr
	}
	if b.opt.OnRetry != nil {
		b.opt.OnRetry(b.failures, err, d)
	}
	if serr := b.opt.Clock.Sleep(ctx, d); serr != nil {
		return ctxError(serr, err)
	}
	return nil
}

func ctxError(cerr, last error) error {
	if last == nil || errors.Is(last, cerr) {
		if last != nil {
			return last
		}
		return fmt.Errorf("retry: %w", cerr)
	}
	return fmt.Errorf("retry: %w (last error: %w)", cerr, last)
}

// Do calls fn until it returns nil, waiting between attempts as the policy
// in opt says (nil means the defaults). fn gets ctx. Do returns nil on
// success; the error of fn when it is [Permanent]; an error wrapping
// [ErrExhausted] and fn's last error when a limit is reached; or an error
// wrapping ctx.Err() (and fn's last error) when ctx is done. When fn's
// error already wraps ctx.Err(), that error is returned as it is.
//
// opt comes before fn, against API.md's options-last order, so the
// function literal can close the call.
func Do(ctx context.Context, opt *Options, fn func(ctx context.Context) error) error {
	b := NewBackoff(opt)
	for {
		if cerr := ctx.Err(); cerr != nil {
			return fmt.Errorf("retry: %w", cerr)
		}
		err := fn(ctx)
		if err == nil {
			return nil
		}
		if werr := b.Wait(ctx, err); werr != nil {
			return werr
		}
	}
}
