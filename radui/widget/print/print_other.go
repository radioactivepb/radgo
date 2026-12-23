//go:build !unix && !windows

package print

import "context"

// run: no print service here.
func run(ctx context.Context, opt *Options, j job) (*Setup, error) {
	return nil, ErrUnavailable
}
