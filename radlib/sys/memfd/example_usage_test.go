//go:build linux

package memfd_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// Resize changes the size of a memory file and remaps Data; the prefix
// that fits in both sizes is kept.
func ExampleFile_Resize() {
	f, err := memfd.Create("log", 4096)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	copy(f.Data, "boot")

	if err := f.Resize(8192); err != nil {
		panic(err)
	}
	fmt.Println(len(f.Data), string(f.Data[:4]))
	// Output: 8192 boot
}
