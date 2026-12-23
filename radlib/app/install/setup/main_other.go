//go:build !windows

package setup

import (
	"fmt"
	"os"
)

// Main runs the setup program and exits. It works on Windows only.
//
// Experimental: new in 0.4.
func Main() {
	fmt.Fprintln(os.Stderr, "setup: this setup program is for Windows")
	os.Exit(exitFailed)
}
