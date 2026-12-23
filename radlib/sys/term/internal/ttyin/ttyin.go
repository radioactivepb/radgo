// Package ttyin reads from a terminal with a read that a context or Close
// can stop. A terminal on standard input is not on Go's poller, so an
// os.File Read on it cannot be interrupted; this package waits for input
// with select (Unix) or WaitForMultipleObjects (Windows) on the terminal
// and a wake-up handle, and reads only when input is there. The terminal
// descriptor is never made non-blocking, since that flag is shared with
// the parent shell.
package ttyin

import "errors"

// ErrClosed is returned by Read after Close.
var ErrClosed = errors.New("ttyin: closed")

// ErrUnsupported is returned by New where a cancellable read is not
// possible: callers fall back to a plain read.
var ErrUnsupported = errors.New("ttyin: not supported for this file on this system")
