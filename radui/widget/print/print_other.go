//go:build (!unix && !windows) || darwin

package print

import "context"

// run: printing on macOS (NSPrintOperation) is a later slice of radui
// #248.
func run(ctx context.Context, opt *Options, j job) (*Setup, error) {
	return nil, ErrUnavailable
}
