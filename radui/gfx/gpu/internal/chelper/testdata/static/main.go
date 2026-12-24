// Command static asks the C library for its version, for TestStatic.
package main

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/chelper"
)

func main() {
	p, err := chelper.Start(chelper.Options{})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	defer p.Close()
	if _, err := p.Open("libc.so.6"); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
