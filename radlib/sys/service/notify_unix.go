//go:build unix && !linux

package service

import (
	"os"
	"runtime"
)

// newNotifier reports a launchd job as managed (launchd is PID 1 and the
// parent of every job). launchd has no readiness protocol, so the
// Notifier's methods are no-ops.
func newNotifier() *Notifier {
	return &Notifier{managed: runtime.GOOS == "darwin" && os.Getppid() == 1}
}
