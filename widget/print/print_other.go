//go:build !unix || darwin

package print

import (
	"context"
	"io"
)

// run: printing on Windows (PrintDlgEx) and macOS (NSPrintOperation)
// are later slices of radui #248.
func run(ctx context.Context, opt *Options, write func(*Setup, io.Writer) error) (*Setup, error) {
	return nil, ErrUnavailable
}
