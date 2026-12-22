//go:build !linux && !(windows && go1.25)

package elevate

import (
	"context"
	"io"
)

// macOS (slice 3) is not built yet. Windows needs Go 1.25, whose
// os.NewFile takes overlapped pipe handles (deadlines, Close during a read).

func start(ctx context.Context, o *Options) (*Helper, error) { return nil, ErrUnsupported }

func prepare() (Caller, error) { return Caller{UID: -1}, ErrUnsupported }

func splitArgs(args []string) (string, []string, error) { return "", args[2:], nil }

func channel(string, *Caller) (io.Reader, io.Writer, error) { return nil, nil, ErrUnsupported }
