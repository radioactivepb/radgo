//go:build !unix && !windows

package launcher

import "context"

func newBackend(context.Context, *Options) (backend, error) { return nil, ErrUnavailable }
