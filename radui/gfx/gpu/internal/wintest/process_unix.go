//go:build linux || darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// helpers returns the ids of this process's children.
func helpers() []int {
	var pids []int
	cmd := exec.Command("ps", "-A", "-o", "pid=,ppid=")
	out, _ := cmd.Output()
	for l := range strings.Lines(string(out)) {
		f := strings.Fields(l)
		if len(f) != 2 || f[1] != strconv.Itoa(os.Getpid()) {
			continue
		}
		if pid, err := strconv.Atoi(f[0]); err == nil && pid != cmd.Process.Pid {
			pids = append(pids, pid)
		}
	}
	return pids
}

// suspend stops a process as if it hung.
func suspend(pid int) error { return syscall.Kill(pid, syscall.SIGSTOP) }

// memory returns what a process has in use.
func memory(pid int) string {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	kb, err2 := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || err2 != nil {
		return "?"
	}
	return fmt.Sprintf("%.1f MB", float64(kb)/1024)
}
