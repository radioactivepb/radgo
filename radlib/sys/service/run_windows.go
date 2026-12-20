package service

import (
	"context"
	"os"
	"syscall"
)

// run is the console path until the SCM dispatcher lands (#14 slice 3).
func run(main func(context.Context, *Notifier) error, o *RunOptions) error {
	return runSignals(main, o, &Notifier{}, []os.Signal{os.Interrupt, syscall.SIGTERM}, nil)
}
