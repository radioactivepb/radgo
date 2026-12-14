//go:build linux

package pty_test

import (
	"fmt"
	"io"
	"os/exec"
	"strings"

	"git.radon.win/radon/radlib-go/sys/pty"
)

// Run a command on a pty and read what it writes to the terminal.
func Example() {
	c := exec.Command("/bin/sh", "-c", "echo hello")
	ptm, err := pty.Start(c, &pty.Winsize{Col: 80, Row: 24})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer ptm.Close()
	out, _ := io.ReadAll(ptm) // ends with EIO when the child closes its side
	c.Wait()
	fmt.Println(strings.TrimSpace(string(out)))
	// Output: hello
}
