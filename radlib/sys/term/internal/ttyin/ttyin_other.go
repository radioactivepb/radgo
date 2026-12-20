//go:build !linux && !darwin && !windows

package ttyin

import (
	"context"
	"os"
)

// Reader reads from a terminal; on this system it is not supported.
type Reader struct{}

// New returns ErrUnsupported on this system.
func New(f *os.File) (*Reader, error) { return nil, ErrUnsupported }

// Read is never reached: New fails.
func (r *Reader) Read(ctx context.Context, p []byte) (int, error) { return 0, ErrUnsupported }

// Close does nothing.
func (r *Reader) Close() error { return nil }

// Discard does nothing on this system.
func (r *Reader) Discard() {}
