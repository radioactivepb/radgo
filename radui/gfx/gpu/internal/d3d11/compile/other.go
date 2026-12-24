//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "compile: needs Windows, for d3dcompiler_47.dll")
	os.Exit(1)
}
