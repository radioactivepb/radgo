package elevate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// Server is the helper side: the fixed set of commands it answers.
type Server struct {
	// Commands are the only commands; any other ends the session. There
	// are no built-in commands.
	Commands map[string]Handler
	// MaxMessage caps a frame either way, in bytes. Zero or negative means
	// DefaultMaxMessage; at most 64 MiB.
	MaxMessage int
	// IdleTimeout ends the helper after this long without a call. Zero
	// or negative means DefaultIdleTimeout.
	IdleTimeout time.Duration
	// MaxLifetime: after this long the helper takes no new call. Zero
	// or negative means DefaultMaxLifetime.
	MaxLifetime time.Duration
	// CheckArgs checks the helper's arguments after HelperArg
	// (Options.Args), which any program the user runs can choose. Nil
	// means none are allowed. Serve first refuses more than 64, an empty
	// one, or one with a character other than printable ASCII without
	// space, as Start does.
	CheckArgs func(args []string) error
}

// Handler runs one command. Its error goes back to the caller as text
// only, at most 1 KiB, as a *RemoteError.
type Handler func(ctx context.Context, r *Request) (any, error)

// Request is one call. Use it only inside the Handler.
type Request struct {
	cmd    string
	id     uint64
	args   json.RawMessage
	caller Caller
	s      *session
	peer   int // the caller's frame limit for this call
	cancel context.CancelFunc

	mu   sync.Mutex
	last time.Time
	done bool
}

// Cmd returns the command's name.
func (r *Request) Cmd() string { return r.cmd }

// Decode decodes the call's arguments into v: unknown fields and
// trailing data are refused. As encoding/json does, it matches names
// without regard to case and takes the last of two equal ones, so check
// the values in v, never the raw text. A call without arguments decodes as
// JSON null.
func (r *Request) Decode(v any) error {
	b := []byte(r.args)
	if len(b) == 0 {
		b = []byte("null")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("elevate: %s: arguments: %w", r.cmd, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("elevate: %s: arguments: trailing data", r.cmd)
	}
	return nil
}

// Progress reports progress to the caller. Reports closer together than
// 100 ms are dropped, except the last (done == total).
func (r *Request) Progress(done, total int64) {
	if done < 0 || total < 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.done || (now.Sub(r.last) < 100*time.Millisecond && done != total) {
		return
	}
	r.last = now
	r.s.send(&frame{Kind: kindProgress, ID: r.id, Done: done, Total: total})
}

// Caller returns who asked for the helper. Informational only; see Caller.
func (r *Request) Caller() Caller { return r.caller }

func (r *Request) finish() {
	r.mu.Lock()
	r.done = true
	r.mu.Unlock()
}

// session is one channel being served.
type session struct {
	w   io.Writer
	max int
	mu  sync.Mutex
	err error // first write error
}

func (s *session) send(f *frame) error { return s.sendMax(f, s.max) }

// sendMax sends f if it is at most max bytes (and s.max).
func (s *session) sendMax(f *frame, max int) error {
	max = min(max, s.max)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	// A caller that stops reading must not block the helper for good
	// (SR0 I6): the channel is pollable, so writes get a deadline.
	if dw, ok := s.w.(interface{ SetWriteDeadline(time.Time) error }); ok {
		dw.SetWriteDeadline(time.Now().Add(writeTimeout))
	}
	if err := writeFrame(s.w, f, max); err != nil {
		if err != ErrTooLarge {
			s.err = err
		}
		return err
	}
	return nil
}

type outcome struct {
	value any
	err   error
}

// serve answers calls on r and w until the caller closes the channel,
// the idle timeout or ctx ends it. exit is os.Exit, a hook for tests: it
// ends a process whose handler does not return within graceTimeout of
// the channel closing (SR0 I6).
func (s *Server) serve(ctx context.Context, r io.Reader, w io.Writer, caller Caller, exit func(int)) error {
	max := s.MaxMessage
	if max <= 0 {
		max = DefaultMaxMessage
	}
	if max > 64<<20 {
		return errors.New("elevate: Server.MaxMessage is over 64 MiB")
	}
	idle := s.IdleTimeout
	if idle <= 0 {
		idle = DefaultIdleTimeout
	}
	life := s.MaxLifetime
	if life <= 0 {
		life = DefaultMaxLifetime
	}
	// Error texts are capped at 1 KiB, less when frames are small, so a
	// result frame with one always fits.
	errCap := min(maxText, max-128)
	if errCap < 16 {
		return errors.New("elevate: Server.MaxMessage is too small")
	}
	start := time.Now()
	ss := &session{w: w, max: max}
	euid := sys.euid()
	if err := ss.send(&frame{Kind: kindHello, Version: protocolVersion, PID: os.Getpid(), EUID: &euid, Max: max}); err != nil {
		return err
	}

	// Read all the time, also while a handler runs (SR0 I6).
	frames := make(chan *frame)
	readErr := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			f, err := readFrame(r, max)
			if err != nil {
				readErr <- err
				return
			}
			select {
			case frames <- f:
			case <-stop:
				return
			}
		}
	}()

	ctx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()
	var (
		lastID  uint64
		running *Request
		done    = make(chan outcome, 1)
	)
	idleT := time.NewTimer(idle)
	defer idleT.Stop()

	// end stops a running handler: cancel, then wait graceTimeout for it
	// before exiting the process whatever it does.
	end := func(err error) error {
		if running != nil {
			running.cancel()
			select {
			case <-done:
			case <-time.After(graceTimeout):
				exit(2)
			}
		}
		return err
	}

	for {
		select {
		case f := <-frames:
			switch {
			case f.Kind != kindCall:
				return end(fmt.Errorf("%w: unexpected %s frame", errProtocol, f.Kind))
			case running != nil:
				return end(fmt.Errorf("%w: a second call before the result", errProtocol))
			case f.ID <= lastID:
				return end(fmt.Errorf("%w: call id %d after %d", errProtocol, f.ID, lastID))
			}
			lastID = f.ID
			h := s.Commands[f.Cmd]
			if h == nil {
				return end(fmt.Errorf("%w: unknown command %q", errProtocol, sanitize(f.Cmd, 64)))
			}
			if time.Since(start) > life {
				ss.send(&frame{Kind: kindResult, ID: f.ID, Error: "elevate: the helper reached its maximum lifetime"})
				return nil
			}
			idleT.Stop()
			req := &Request{cmd: f.Cmd, id: f.ID, args: f.Args, caller: caller, s: ss, peer: max}
			if f.Max > 0 {
				// The caller's own limit: a larger result would end its
				// session, so it gets an error result instead.
				req.peer = min(f.Max, max)
			}
			var hctx context.Context
			hctx, req.cancel = context.WithCancel(ctx)
			running = req
			go func() {
				var o outcome
				defer func() {
					if p := recover(); p != nil {
						o = outcome{err: fmt.Errorf("panic: %v", p)}
					}
					done <- o
				}()
				o.value, o.err = h(hctx, req)
			}()

		case o := <-done:
			req := running
			running = nil
			req.cancel()
			req.finish()
			res := &frame{Kind: kindResult, ID: req.id}
			if o.err != nil {
				res.Error = sanitize(o.err.Error(), errCap)
				if res.Error == "" {
					res.Error = "error"
				}
			} else if o.value != nil {
				b, err := json.Marshal(o.value)
				if err != nil {
					res.Error = sanitize("elevate: encoding the result: "+err.Error(), errCap)
				} else {
					res.Value = b
				}
			}
			if err := ss.sendMax(res, req.peer); err == ErrTooLarge {
				err = ss.send(&frame{Kind: kindResult, ID: req.id, Error: "elevate: the result is too large"})
				if err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			idleT.Reset(idle)

		case err := <-readErr:
			if errors.Is(err, io.EOF) {
				err = nil // the caller closed the channel or exited
			}
			return end(err)

		case <-idleT.C:
			if running == nil {
				return nil
			}

		case <-ctx.Done():
			return end(ctx.Err())
		}
	}
}
