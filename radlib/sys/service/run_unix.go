//go:build unix

package service

import (
	"context"
	"os"
	"syscall"
)

func run(main func(context.Context, *Notifier) error, o *RunOptions) error {
	return runSignals(main, o, newNotifier(), []os.Signal{syscall.SIGTERM, syscall.SIGINT}, syscall.SIGHUP)
}
