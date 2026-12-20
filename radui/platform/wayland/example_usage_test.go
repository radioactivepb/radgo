//go:build unix

package wayland_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Fixed is the 24.8 fixed-point number the protocol uses for positions
// and axis values; it has 1/256 resolution.
func ExampleFixedFrom() {
	f := wayland.FixedFrom(10.5)
	fmt.Println(int32(f), f.Float())
	// Output: 2688 10.5
}
