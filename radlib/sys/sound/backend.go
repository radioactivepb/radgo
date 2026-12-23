package sound

import (
	"context"
	"sync/atomic"
)

// backend is one open output on one system. The Stream calls it with its
// lock held, so one call at a time, except drain, which runs without the
// lock while the others may be called. No method may block for the
// playing of sound, again except drain.
type backend interface {
	// room returns how many frames write takes now.
	room() (int, error)
	// write queues whole frames, at most room().
	write(p []float32) error
	// queued estimates how many frames are written and not heard yet.
	queued() int
	// run starts or pauses the playing. A new backend is paused. Where
	// starting a device can take long, run does not wait for it.
	run(on bool) error
	// flush drops what is queued. The backend is paused.
	flush() error
	// drain waits until everything written has been heard, or stop is
	// closed first, which gives errStopped. The backend is running, and
	// may have stopped by itself after a full drain. Another error means
	// the device failed.
	drain(stop <-chan struct{}) error
	// close stops the sound and frees everything. It is called once and
	// not during another call, except that drain may still be running
	// with its stop closed.
	close()
}

// events is how a backend reports to its Stream. The methods may be
// called from any goroutine and never block or take the Stream's lock.
type events struct {
	wakeCh    chan struct{} // there may be room, or something failed
	underruns atomic.Int64
	quiet     atomic.Bool // running dry is expected now
	dry       atomic.Bool // an underrun that the Stream has not dealt with
	failed    atomic.Pointer[error]
	lostCh    chan struct{} // closed with the first lost
}

func newEvents() *events {
	return &events{wakeCh: make(chan struct{}, 1), lostCh: make(chan struct{})}
}

// wake says that there may be room.
func (e *events) wake() {
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

// underrun says that the device ran out of sound.
func (e *events) underrun() {
	if !e.quiet.Load() {
		e.underruns.Add(1)
		e.dry.Store(true)
	}
}

// lost says that the backend does not work any more.
func (e *events) lost(err error) {
	if e.failed.CompareAndSwap(nil, &err) {
		close(e.lostCh)
	}
	e.wake()
}

// err returns the error given to lost, or nil.
func (e *events) err() error {
	if p := e.failed.Load(); p != nil {
		return *p
	}
	return nil
}

// openFunc opens a backend; tests replace it.
type openFunc func(ctx context.Context, c config, ev *events) (backend, error)
