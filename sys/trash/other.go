//go:build !unix && !windows

package trash

import "context"

func move(_ context.Context, abs string) error { return ErrUnsupported }
