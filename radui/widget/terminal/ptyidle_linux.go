package terminal

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// pselects is the numbers of pselect6 (and of pselect6_time64).
var pselects = map[string][]int64{
	"386": {308, 413}, "arm": {335, 413}, "amd64": {270},
	"arm64": {72}, "riscv64": {72}, "loong64": {72}, "ppc64le": {280}, "s390x": {301},
}[runtime.GOARCH]

// waitsForKey reports whether the shell with process id pid sleeps until a
// key or a signal comes, with no time limit, as readline does at the prompt,
// and no new size is still to be delivered to it. It has done then
// all it will do by itself. sleeps numbers its sleeps: while it is the same
// the shell has not woken. ok is false too when the system doesn't say.
func waitsForKey(pid int) (sleeps string, ok bool) {
	dir := "/proc/" + strconv.Itoa(pid)
	call, err := os.ReadFile(dir + "/syscall")
	if err != nil {
		return "", false
	}
	// The number, the six arguments, the stack and the program counter.
	f := strings.Fields(string(call))
	if len(f) != 9 || f[5] != "0x0" {
		return "", false // "running", or there is a time limit
	}
	nr, err := strconv.ParseInt(f[0], 10, 64)
	found := false
	for _, n := range pselects {
		found = found || err == nil && nr == n
	}
	if !found {
		return "", false
	}
	status, err := os.ReadFile(dir + "/status")
	if err != nil {
		return "", false
	}
	asleep, seen := false, 0
	for l := range strings.Lines(string(status)) {
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "State":
			asleep = strings.HasPrefix(v, "S")
		case "SigPnd", "ShdPnd":
			set, err := strconv.ParseUint(v, 16, 64)
			if err != nil || set&(1<<(syscall.SIGWINCH-1)) != 0 {
				return "", false
			}
			seen++
		case "voluntary_ctxt_switches":
			sleeps = v
		}
	}
	return sleeps, asleep && seen == 2 && sleeps != ""
}

// signalSize tells the process group pg that the size has changed, as the
// kernel does when it is set to another.
func signalSize(pg int) error {
	if pg <= 1 {
		return fmt.Errorf("terminal: no process group %d", pg)
	}
	return syscall.Kill(-pg, syscall.SIGWINCH)
}
