//go:build !windows && (!unix || aix || (solaris && !illumos))

package flock

import "os"

// Systems with neither flock nor LockFileEx get no lock. fcntl record
// locks (all Solaris and AIX have) belong to the process and are dropped
// when any descriptor of the file closes, so they would not give the
// guarantees in the package doc.

func lock(*os.File, Mode, bool) error { return errUnsupported }
func unlock(*os.File) error           { return errUnsupported }
