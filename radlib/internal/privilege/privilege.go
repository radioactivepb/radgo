// Package privilege answers two questions that several radlib packages
// ask without importing each other: does this process run with
// administrator rights, and was it started as a sys/elevate helper?
//
// app/install refuses to run elevated (SR0 I8), because that would
// make an elevated process read or write files the user can change.
// Helper mode (SR0 I4) lets packages that write to the user's folders
// refuse inside a sys/elevate helper.
package privilege

import "os"

// HelperArg is the first argument sys/elevate gives the helper. It is
// sys/elevate's HelperArg.
const HelperArg = "--radlib-elevated-helper"

// IsHelper reports whether args (os.Args) start a sys/elevate helper:
// args[1] is HelperArg.
func IsHelper(args []string) bool { return len(args) > 1 && args[1] == HelperArg }

// HelperMode is IsHelper(os.Args).
func HelperMode() bool { return IsHelper(os.Args) }

// Elevated reports whether this process has administrator rights:
// effective user ID 0 on Unix, an elevated token (TokenElevation) on
// Windows. When Windows cannot say, it reports true, so callers that
// refuse to run elevated fail closed. Elsewhere it reports false.
func Elevated() bool { return elevated() }
