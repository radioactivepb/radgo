package elevate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"
)

// Helper is a running helper. It is safe for concurrent use; calls run
// one at a time.
type Helper struct {
	call sync.Mutex // one call at a time

	w      io.WriteCloser
	max    int
	frames chan *frame
	quit   chan struct{} // closed by Close: the reader stops
	pid    int
	euid   int                               // as hello reported it; -1 when it did not
	wait   func(timeout time.Duration) error // reaps the process

	mu     sync.Mutex
	nextID uint64
	broken error
	closed bool
	status error
}

// handshake reads the helper's hello (SR0 M8: the first frame, exact
// version) and starts the reader.
func handshake(r io.Reader, w io.WriteCloser, max int, wait func(time.Duration) error) (*Helper, error) {
	f, err := readFrame(r, max)
	if err != nil {
		return nil, err
	}
	if f.Kind != kindHello {
		return nil, fmt.Errorf("%w: first frame is %s, not hello", errProtocol, f.Kind)
	}
	h := &Helper{w: w, max: max, frames: make(chan *frame), quit: make(chan struct{}), pid: f.PID, euid: -1, wait: wait}
	if f.EUID != nil {
		h.euid = *f.EUID
	}
	go h.read(r)
	return h, nil
}

// read passes frames to Call; a read error closes frames.
func (h *Helper) read(r io.Reader) {
	defer close(h.frames)
	for {
		f, err := readFrame(r, h.max)
		if err != nil {
			h.fail(err)
			return
		}
		select {
		case h.frames <- f:
		case <-h.quit:
			return
		}
	}
}

func (h *Helper) fail(err error) {
	h.mu.Lock()
	if h.broken == nil {
		if isClosed(err) {
			err = ErrClosed
		}
		h.broken = err
	}
	h.mu.Unlock()
}

// isClosed reports the errors of a channel whose other end has gone.
func isClosed(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EPIPE)
}

func (h *Helper) err() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrClosed
	}
	return h.broken
}

// PID returns the helper's process ID, as its hello reported it.
func (h *Helper) PID() int { return h.pid }

// Call sends command cmd with args (JSON-encoded; nil sends none) and
// decodes the result into reply (may be nil). progress, if not nil, is
// called on Call's goroutine for each progress report. A command's own
// failure comes back as *RemoteError. When ctx ends during a call, the
// session ends: the helper is told nothing more and exits, and later
// calls return ErrClosed.
func (h *Helper) Call(ctx context.Context, cmd string, args, reply any, progress func(done, total int64)) error {
	h.call.Lock()
	defer h.call.Unlock()
	if err := h.err(); err != nil {
		return err
	}
	f := &frame{Kind: kindCall, Cmd: cmd}
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return fmt.Errorf("elevate: encoding %s arguments: %w", cmd, err)
		}
		f.Args = b
	}
	if err := f.checkCall(); err != nil {
		return err
	}
	h.mu.Lock()
	h.nextID++
	f.ID = h.nextID
	h.mu.Unlock()
	if err := writeFrame(h.w, f, h.max); err != nil {
		if err == ErrTooLarge {
			return err
		}
		h.fail(err)
		return h.err()
	}
	for {
		select {
		case <-ctx.Done():
			h.fail(fmt.Errorf("%w (a call's context ended: %w)", ErrClosed, ctx.Err()))
			h.w.Close() // the helper sees EOF and exits (SR0 I6)
			return ctx.Err()
		case r, ok := <-h.frames:
			if !ok {
				return h.err()
			}
			if r.ID != f.ID || (r.Kind != kindProgress && r.Kind != kindResult) {
				err := fmt.Errorf("%w: unexpected %s frame for id %d", errProtocol, r.Kind, r.ID)
				h.fail(err)
				h.w.Close()
				return err
			}
			if r.Kind == kindProgress {
				if progress != nil {
					progress(r.Done, r.Total)
				}
				continue
			}
			if r.Error != "" {
				return &RemoteError{Cmd: sanitize(cmd, 64), Msg: sanitize(r.Error, maxText)}
			}
			if reply != nil && len(r.Value) > 0 {
				if err := json.Unmarshal(r.Value, reply); err != nil {
					return fmt.Errorf("elevate: decoding %s result: %w", cmd, err)
				}
			}
			return nil
		}
	}
}

func (f *frame) checkCall() error {
	if f.Cmd == "" || len(f.Cmd) > 256 {
		return errors.New("elevate: a command name is 1 to 256 bytes")
	}
	return nil
}

// Close ends the channel; the helper exits. Close waits at most 5 s for
// it, then returns its exit status (nil for 0). Calling it again returns
// the same.
func (h *Helper) Close() error {
	h.mu.Lock()
	if h.closed {
		defer h.mu.Unlock()
		return h.status
	}
	h.closed = true
	h.mu.Unlock()
	close(h.quit)
	h.w.Close()
	var err error
	if h.wait != nil {
		err = h.wait(graceTimeout)
	}
	h.mu.Lock()
	h.status = err
	h.mu.Unlock()
	return err
}
