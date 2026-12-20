//go:build !linux

package testutil

import "os/exec"

// dieWithParent does nothing outside Linux, which has no parent-death
// signal; Cleanup still stops the daemon.
func dieWithParent(*exec.Cmd) {}
