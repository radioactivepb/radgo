package cron

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
)

// Defaults for JobOptions.
const (
	// DefaultGrace is how late a run may start under CatchUpSkip when
	// JobOptions.Grace is zero.
	DefaultGrace = time.Minute
	// DefaultMaxCatchUp is how many missed runs CatchUpAll keeps when
	// JobOptions.MaxCatchUp is zero.
	DefaultMaxCatchUp = 100
)

// maxSleep bounds each wait, so the scheduler notices a wall clock that
// moved (a suspended machine, a clock set by hand) within this time.
const maxSleep = time.Minute

// Errors returned by the Scheduler.
var (
	// ErrExists means a job with the same name was already added.
	ErrExists = errors.New("cron: job name already in use")
	// ErrRunning means Run was called while it was already running.
	ErrRunning = errors.New("cron: scheduler already running")
)

// PanicError is passed to Options.OnError when a job panics. The
// scheduler recovers the panic and goes on running.
type PanicError struct {
	Value any    // the value passed to panic
	Stack []byte // the job goroutine's stack when it panicked
}

func (e *PanicError) Error() string { return fmt.Sprintf("cron: job panicked: %v", e.Value) }

// Clock is a source of time and waits, replaceable in tests. It has the
// same methods as net/retry's Clock, so one fake serves both.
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

// JobFunc is the work of a job. ctx is cancelled when Run's context is
// cancelled or the job is removed; scheduled is the run time it stands
// for (the latest one when missed runs were merged), which may be
// earlier than now.
type JobFunc func(ctx context.Context, scheduled time.Time) error

// Overlap says what happens when a job is due while an earlier run of
// it is still going.
type Overlap int

const (
	// OverlapSkip drops the new run (Options.OnSkip is called). This is
	// the default.
	OverlapSkip Overlap = iota
	// OverlapQueue runs it once the current run returns. At most one
	// run waits; further ones are dropped as with OverlapSkip.
	OverlapQueue
	// OverlapAllow starts it at once, alongside the current run.
	OverlapAllow
)

// CatchUp says what happens to run times that passed while the job
// could not run: the scheduler was not running yet (see
// JobOptions.Last), the machine was asleep, or the wall clock was moved
// forward.
type CatchUp int

const (
	// CatchUpOnce runs the job once, for the latest missed time. This
	// is the default, as anacron does for daily jobs.
	CatchUpOnce CatchUp = iota
	// CatchUpSkip drops runs that are more than JobOptions.Grace late
	// (Options.OnSkip is called once, with the latest of them).
	CatchUpSkip
	// CatchUpAll runs the job once for each missed time, oldest first
	// and one after another, keeping only the latest
	// JobOptions.MaxCatchUp of them. If a run of the job is still going
	// when they are found, Overlap applies to them as a whole:
	// OverlapSkip drops them all, OverlapQueue queues them all behind
	// it (more than one may then wait, but never more than MaxCatchUp
	// in all; later ones are dropped), and OverlapAllow starts the
	// oldest at once and queues the rest.
	CatchUpAll
)

// JobOptions control one job. The zero value, or nil, means all
// defaults.
type JobOptions struct {
	// Overlap is the policy for a run that is due while another is
	// still going. Zero is OverlapSkip.
	Overlap Overlap

	// CatchUp is the policy for runs that were missed. Zero is
	// CatchUpOnce.
	CatchUp CatchUp

	// Grace is how late a run may start before CatchUpSkip drops it.
	// Zero or negative means DefaultGrace.
	Grace time.Duration

	// MaxCatchUp is how many missed runs CatchUpAll keeps. Zero or negative
	// means DefaultMaxCatchUp.
	MaxCatchUp int

	// Last is the scheduled time of the job's last run, for programs
	// that keep it across restarts (from Entry.Last or the scheduled
	// argument of JobFunc). Run times after it that have already passed
	// are handled by CatchUp when the scheduler runs. Zero means the
	// first run is the first scheduled time after Add.
	Last time.Time
}

// Options control a Scheduler. The zero value, or nil, means all
// defaults.
type Options struct {
	// Clock supplies the time and the waits. Nil means the system clock.
	Clock Clock

	// OnError, if not nil, is called with the job's name, the run's
	// scheduled time and the error when a job returns an error or
	// panics (as a *PanicError). It is called on the job's goroutine
	// and must be safe for concurrent use.
	OnError func(name string, scheduled time.Time, err error)

	// OnSkip, if not nil, is called with the job's name and scheduled
	// time when a run is dropped by OverlapSkip, OverlapQueue or
	// CatchUpSkip. It is called with the scheduler's lock held, from
	// Run's goroutine: it must not call the Scheduler's methods.
	OnSkip func(name string, scheduled time.Time)
}

// Entry describes a job, as returned by Scheduler.Entries.
type Entry struct {
	Name     string
	Schedule *Schedule
	Next     time.Time // the next scheduled run; zero if there is none
	Last     time.Time // the scheduled time of the last run started; zero if none
	Running  int       // runs in progress
}

// Scheduler runs jobs at the times of their Schedules. Create one with
// New, add jobs with Add, and call Run, which runs them until its
// context is cancelled. Its methods are safe for concurrent use; jobs
// may be added and removed while it runs.
//
// The scheduler waits for the earliest next run, but never longer than
// a minute at a time, so it notices when the machine was suspended or
// the wall clock changed; runs that were missed are then handled by
// JobOptions.CatchUp. A wall clock moved backwards delays runs and does
// not repeat them.
type Scheduler struct {
	clock   Clock
	onError func(string, time.Time, error)
	onSkip  func(string, time.Time)

	mu      sync.Mutex
	jobs    []*job
	running bool
	runCtx  context.Context
	wake    context.CancelFunc
	wg      sync.WaitGroup
}

type job struct {
	name   string
	sched  *Schedule
	fn     JobFunc
	opt    JobOptions
	next   time.Time
	last   time.Time
	active int
	queue  []time.Time
	ctx    context.Context
	cancel context.CancelFunc
}

// New returns a Scheduler with no jobs.
func New(opt *Options) *Scheduler {
	s := &Scheduler{clock: systemClock{}}
	if opt != nil {
		if opt.Clock != nil {
			s.clock = opt.Clock
		}
		s.onError = opt.OnError
		s.onSkip = opt.OnSkip
	}
	return s
}

// Add adds a job. Its first run is the first time of sched after now,
// or after opt.Last when that is set. Add returns ErrExists if a job
// with the same name was already added. It panics if sched or fn is
// nil.
func (s *Scheduler) Add(name string, sched *Schedule, fn JobFunc, opt *JobOptions) error {
	if sched == nil || fn == nil {
		panic("cron: Add with nil schedule or function")
	}
	j := &job{name: name, sched: sched, fn: fn}
	if opt != nil {
		j.opt = *opt
	}
	if j.opt.Grace <= 0 {
		j.opt.Grace = DefaultGrace
	}
	if j.opt.MaxCatchUp <= 0 {
		j.opt.MaxCatchUp = DefaultMaxCatchUp
	}
	base := s.clock.Now()
	if !j.opt.Last.IsZero() {
		base = j.opt.Last
	}
	j.next = sched.Next(base)
	j.last = j.opt.Last

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.find(name) >= 0 {
		return fmt.Errorf("%w: %q", ErrExists, name)
	}
	if s.running {
		j.ctx, j.cancel = context.WithCancel(s.runCtx)
	}
	s.jobs = append(s.jobs, j)
	s.wakeLocked()
	return nil
}

// Remove removes the job with the given name and reports whether there
// was one. Runs waiting in its queue are dropped and the contexts of
// runs in progress are cancelled; Remove does not wait for them.
func (s *Scheduler) Remove(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(name)
	if i < 0 {
		return false
	}
	j := s.jobs[i]
	j.queue = nil
	if j.cancel != nil {
		j.cancel()
	}
	s.jobs = slices.Delete(s.jobs, i, i+1)
	s.wakeLocked()
	return true
}

// Entries returns the jobs, sorted by name.
func (s *Scheduler) Entries() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, Entry{Name: j.name, Schedule: j.sched, Next: j.next, Last: j.last, Running: j.active})
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (s *Scheduler) find(name string) int {
	return slices.IndexFunc(s.jobs, func(j *job) bool { return j.name == name })
}

func (s *Scheduler) wakeLocked() {
	if s.wake != nil {
		s.wake()
	}
}

// Run runs the jobs until ctx is cancelled, then cancels the contexts
// of runs in progress, waits for them to return, and returns ctx.Err().
// It returns ErrRunning at once if it is already running. Run may be
// called again after it returns.
func (s *Scheduler) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return ErrRunning
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.running = true
	s.runCtx = runCtx
	for _, j := range s.jobs {
		j.ctx, j.cancel = context.WithCancel(runCtx)
	}
	s.mu.Unlock()

	defer func() {
		cancel()
		s.wg.Wait()
		s.mu.Lock()
		s.running = false
		s.runCtx, s.wake = nil, nil
		for _, j := range s.jobs {
			j.queue = nil
			j.ctx, j.cancel = nil, nil
		}
		s.mu.Unlock()
	}()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := s.clock.Now()
		s.mu.Lock()
		var earliest time.Time
		for _, j := range s.jobs {
			if !j.next.IsZero() && !j.next.After(now) {
				s.dueLocked(j, now)
			}
			if !j.next.IsZero() && (earliest.IsZero() || j.next.Before(earliest)) {
				earliest = j.next
			}
		}
		sleepCtx, wake := context.WithCancel(runCtx)
		s.wake = wake
		s.mu.Unlock()

		d := maxSleep
		if !earliest.IsZero() {
			if w := earliest.Sub(now); w < d {
				d = w
			}
		}
		_ = s.clock.Sleep(sleepCtx, d)
		wake()
	}
}

// dueLocked handles a job whose next run time is at or before now.
func (s *Scheduler) dueLocked(j *job, now time.Time) {
	latest := j.sched.Prev(now.Add(1))
	if latest.Before(j.next) {
		latest = j.next
	}
	first := j.next
	j.next = j.sched.Next(now)

	switch j.opt.CatchUp {
	case CatchUpSkip:
		if now.Sub(latest) > j.opt.Grace {
			s.skipLocked(j, latest)
			return
		}
		s.fireLocked(j, latest)
	case CatchUpAll:
		// Collect the missed times, newest first, back to the first one
		// that was due.
		times := []time.Time{latest}
		for len(times) < j.opt.MaxCatchUp {
			p := j.sched.Prev(times[len(times)-1])
			if p.IsZero() || p.Before(first) {
				break
			}
			times = append(times, p)
		}
		slices.Reverse(times)
		if len(times) == 1 {
			s.fireLocked(j, times[0])
			return
		}
		// Missed runs found while a run is going: Overlap decides for
		// the whole batch (see CatchUpAll).
		busy := j.active > 0 || len(j.queue) > 0
		if busy && j.opt.Overlap == OverlapSkip {
			for _, t := range times {
				s.skipLocked(j, t)
			}
			return
		}
		if !busy || j.opt.Overlap == OverlapAllow {
			s.startLocked(j, times[0])
			times = times[1:]
		}
		for _, t := range times {
			if len(j.queue) >= j.opt.MaxCatchUp {
				s.skipLocked(j, t)
				continue
			}
			j.queue = append(j.queue, t)
		}
	default:
		s.fireLocked(j, latest)
	}
}

// fireLocked starts a run for scheduled time t, or queues or drops it
// by the job's Overlap policy.
func (s *Scheduler) fireLocked(j *job, t time.Time) {
	if j.active > 0 || len(j.queue) > 0 {
		switch j.opt.Overlap {
		case OverlapAllow:
		case OverlapQueue:
			if len(j.queue) == 0 {
				j.queue = append(j.queue, t)
				return
			}
			s.skipLocked(j, t)
			return
		default:
			s.skipLocked(j, t)
			return
		}
	}
	s.startLocked(j, t)
}

func (s *Scheduler) skipLocked(j *job, t time.Time) {
	if s.onSkip != nil {
		s.onSkip(j.name, t)
	}
}

func (s *Scheduler) startLocked(j *job, t time.Time) {
	j.active++
	j.last = t
	ctx := j.ctx
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		err := call(ctx, j.fn, t)
		if err != nil && s.onError != nil {
			s.onError(j.name, t, err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		j.active--
		if len(j.queue) > 0 && ctx.Err() == nil {
			next := j.queue[0]
			j.queue = j.queue[1:]
			s.startLocked(j, next)
		}
	}()
}

func call(ctx context.Context, fn JobFunc, t time.Time) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = &PanicError{Value: v, Stack: debug.Stack()}
		}
	}()
	return fn(ctx, t)
}
