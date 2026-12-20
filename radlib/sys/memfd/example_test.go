//go:build linux

package memfd_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// A memory file is shared memory with a file descriptor: Wayland clients
// hand one to the compositor for wl_shm buffers.
func Example() {
	f, err := memfd.Create("buffer", 4096)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	copy(f.Data, "pixels")
	fmt.Println(len(f.Data), f.FD > 0, string(f.Data[:6]))
	// Output: 4096 true pixels
}
