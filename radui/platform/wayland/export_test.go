//go:build unix

package wayland

import "os"

func osNewFile(fd int) *os.File { return os.NewFile(uintptr(fd), "sock") }
