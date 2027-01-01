//go:build !linux && !darwin && !(windows && go1.25)

package elevate

import (
	"context"
	"io"
)

// Windows needs Go 1.25, whose
// os.NewFile takes overlapped pipe handles (deadlines, Close during a read).

func start(ctx context.Context, o *Options) (*Helper, error) { return nil, ErrUnsupported }

func checkPath(string) error { return ErrUnsupported }

func checkFolder(string) error { return ErrUnsupported }

func prepare() (Caller, error) { return Caller{UID: -1}, ErrUnsupported }

func splitArgs(args []string) (string, []string, error) { return "", args[2:], nil }

func channel(string, *Caller) (io.Reader, io.Writer, error) { return nil, nil, ErrUnsupported }
