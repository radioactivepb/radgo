//go:build !windows && (!unix || aix || (solaris && !illumos))

package crash

import "os"

const lockAfterOpen = false

// lockOwn does nothing: this system has no lock this package uses.
func lockOwn(*os.File) error { return nil }

// claim opens the file; it cannot tell whether a run is still going.
func claim(path string) (*os.File, error) { return os.Open(path) }
