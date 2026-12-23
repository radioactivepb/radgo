package instance

import (
	"os"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/flock"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var errLocked = flock.ErrLocked

func tryLock(f *os.File) error { return flock.TryLock(f, flock.Exclusive) }

var procAllowSetForegroundWindow = win32.NewDLL("user32.dll").Proc("AllowSetForegroundWindow")

// allowRaise lets the running instance bring its window to the front.
// Windows allows that only to the program the user started last, which is
// this one, and to those it names. The lock file holds the instance's
// process ID. It is a courtesy: without it the task bar button flashes.
func allowRaise(lockPath string) {
	b, err := os.ReadFile(lockPath)
	if err != nil || len(b) > 32 {
		return
	}
	pid, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
	if err != nil || pid == 0 || procAllowSetForegroundWindow.Find() != nil {
		return
	}
	procAllowSetForegroundWindow.Call(uintptr(pid))
}
