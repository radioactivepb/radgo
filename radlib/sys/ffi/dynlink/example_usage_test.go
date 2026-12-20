//go:build linux && (amd64 || (386 && dynlink386))

package dynlink_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	_ "git.radon.win/radon/radgo/radlib/sys/ffi/dynlink" // gives sys/ffi a loader
)

// Opening a library that is not installed returns an error.
func Example_missingLibrary() {
	_, err := ffi.Open("libradlib-missing.so.0", ffi.RTLD_NOW)
	fmt.Println(err != nil)
	// Output: true
}
