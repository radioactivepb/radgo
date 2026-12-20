//go:build !unix && !windows

package service

import (
	"context"
	"os"
)

func run(main func(context.Context, *Notifier) error, o *RunOptions) error {
	return runSignals(main, o, &Notifier{}, []os.Signal{os.Interrupt}, nil)
}
