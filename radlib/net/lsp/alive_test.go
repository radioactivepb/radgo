package lsp

import (
	"bytes"
	"fmt"
	"os"
	"runtime"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// alive reports whether a process runs (a zombie does not count).
func alive(pid int) bool {
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return false
		}
		i := bytes.LastIndexByte(b, ')')
		return i < 0 || i+2 >= len(b) || b[i+2] != 'Z'
	}
	_, err := proc.Find(pid)
	return err == nil
}
