//go:build !unix

package shellenv

import (
	"context"
	"os"
	"runtime"
	"strings"
)

// No login shell to ask: the process already has the user's environment.
const loginShells = false

func envKeyEqual(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func load(ctx context.Context, o Options) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.Environ(), nil
}
