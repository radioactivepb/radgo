//go:build linux || darwin

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// helpers returns the ids of this process's children, if it can know. It
// starts no ps: Apple's App Sandbox forbids that. The sandbox also refuses
// to list processes, so that none are found there.
func helpers() []int {
	list, err := proc.List(context.Background())
	if err != nil {
		log.Print("the helper can't be found: ", err)
		return nil
	}
	var pids []int
	for _, p := range list {
		if p.PPID == os.Getpid() && !p.Zombie {
			pids = append(pids, p.PID)
		}
	}
	return pids
}

// suspend stops a process as if it hung.
func suspend(pid int) error { return syscall.Kill(pid, syscall.SIGSTOP) }

// memory returns what a process has in use.
func memory(pid int) string {
	p, err := proc.Find(pid)
	if err != nil || p.RSS == 0 {
		return "?"
	}
	return fmt.Sprintf("%.1f MB", float64(p.RSS)/(1<<20))
}
