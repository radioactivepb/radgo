//go:build !linux

package service

import (
	"fmt"
	"os"
)

func testChild(mode string) int {
	fmt.Fprintln(os.Stderr, "unknown child mode", mode)
	return 2
}
