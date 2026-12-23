package pty_test

import (
	"fmt"
	"io"
	"os"
	"os/exec"

	"git.radon.win/radon/radgo/radlib/sys/pty"
)

// Run a command on a pty, copy what it writes to the terminal to
// standard output, and follow a window resize.
func Example() {
	c := exec.Command("/bin/sh", "-c", "stty size")
	ptm, err := pty.Start(c, &pty.Options{Size: pty.Winsize{Col: 80, Row: 24}})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer ptm.Close()
	// When the window changes size:
	pty.SetSize(ptm, pty.Winsize{Col: 100, Row: 30})
	io.Copy(os.Stdout, ptm) // ends with an error (EIO on Linux, none on Windows) when the program is done; treat EIO as EOF
	c.Wait()
}
