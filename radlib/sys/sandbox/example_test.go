package sandbox_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/sandbox"
)

func ExampleAny() {
	if sandbox.Any() {
		fmt.Println("go through the desktop's portals")
		return
	}
	fmt.Println("use the system directly")
}
