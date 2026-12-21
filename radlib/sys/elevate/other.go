//go:build !linux

package elevate

import (
	"context"
	"io"
)

// Windows (slice 2) and macOS (slice 3) are not built yet.

func start(ctx context.Context, o *Options) (*Helper, error) { return nil, ErrUnsupported }

func prepare() (Caller, error) { return Caller{UID: -1}, ErrUnsupported }

func channel() (io.Reader, io.Writer, error) { return nil, nil, ErrUnsupported }
