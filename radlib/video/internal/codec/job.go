package codec

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
)

// Progress counts the finished superblocks of a row.
type Progress struct{ n atomic.Int32 }

// Job ties together the goroutines that decode a frame. When one
// fails, the others stop at the next superblock they wait for or row they
// start.
type Job struct {
	mu      sync.Mutex
	cond    sync.Cond
	waiting int
	failed  atomic.Bool
	failure any // what the first one to fail panicked with
}

// NewJob returns a job that nothing works on yet.
func NewJob() *Job {
	j := new(Job)
	j.cond.L = &j.mu
	return j
}

// DebugPanics makes Run pass on the runtime errors of the goroutines, for a
// trace of where they happened.
var DebugPanics = false

// Failed reports whether a goroutine of the job has failed.
func (j *Job) Failed() bool { return j.failed.Load() }

// Failure is what the first goroutine to fail panicked with, nil if none did.
func (j *Job) Failure() any {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.failure
}

// ErrStopped stops a goroutine because of another one's failure.
var ErrStopped = errors.New("video: stopped")

// Wait waits until p has reached n.
func (j *Job) Wait(p *Progress, n int) {
	if int(p.n.Load()) >= n {
		return
	}
	j.mu.Lock()
	j.waiting++
	for int(p.n.Load()) < n && !j.failed.Load() {
		j.cond.Wait()
	}
	j.waiting--
	j.mu.Unlock()
	if j.failed.Load() {
		panic(ErrStopped)
	}
}

// Reached waits until p has reached n. It returns false if the job fails before.
func (j *Job) Reached(p *Progress, n int) bool {
	if int(p.n.Load()) >= n {
		return true
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.waiting++
	for int(p.n.Load()) < n && !j.failed.Load() {
		j.cond.Wait()
	}
	j.waiting--
	return int(p.n.Load()) >= n
}

// Done says that p has reached n.
func (j *Job) Done(p *Progress, n int) {
	p.n.Store(int32(n))
	j.mu.Lock()
	if j.waiting > 0 {
		j.cond.Broadcast()
	}
	j.mu.Unlock()
}

// Raise is Done unless p is further than n already.
func (j *Job) Raise(p *Progress, n int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if int(p.n.Load()) < n {
		p.n.Store(int32(n))
		j.cond.Broadcast()
	}
}

// Count says that p is one further. Unlike Done, several goroutines may do so
// for the same p.
func (j *Job) Count(p *Progress) {
	p.n.Add(1)
	j.mu.Lock()
	if j.waiting > 0 {
		j.cond.Broadcast()
	}
	j.mu.Unlock()
}

// Run calls f and keeps the panic it ends with, if any.
func (j *Job) Run(f func()) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, ok := r.(runtime.Error); ok && DebugPanics {
			panic(r)
		}
		j.Stop(r)
	}()
	f()
}

// Stop makes the goroutines of the job stop, because of a failure.
func (j *Job) Stop(failure any) {
	j.mu.Lock()
	if !j.failed.Load() {
		j.failure = failure
		j.failed.Store(true)
	}
	j.cond.Broadcast()
	j.mu.Unlock()
}

// Parallel calls f for 0 to n-1 on up to threads goroutines. start gives each
// of them what f gets, and end takes it back.
func Parallel[S any](threads, n int, start func() S, end func(S), f func(i int, s S)) {
	workers := min(threads, n)
	if workers <= 1 {
		s := start()
		for i := 0; i < n; i++ {
			f(i, s)
		}
		end(s)
		return
	}
	job := NewJob()
	var next atomic.Int32
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job.Run(func() {
				s := start()
				for {
					i := int(next.Add(1)) - 1
					if i >= n || job.Failed() {
						break
					}
					f(i, s)
				}
				end(s)
			})
		}()
	}
	wg.Wait()
	if failure := job.Failure(); failure != nil {
		panic(failure)
	}
}
