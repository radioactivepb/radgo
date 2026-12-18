//go:build windows && go1.25

package pty_test

import (
	"io"
	"log"
	"os"
	"os/exec"

	"git.radon.win/radon/radlib-go/v2/sys/pty"
)

// Run an interactive shell on a Windows pseudo console: type into it,
// follow a resize, and copy its screen output until it exits.
func ExampleStart_windows() {
	c := exec.Command("cmd.exe", "/q", "/k")
	ptm, err := pty.Start(c, &pty.Options{Size: pty.Winsize{Col: 80, Row: 24}})
	if err != nil {
		log.Print(err)
		return
	}
	defer ptm.Close()
	pty.SetSize(ptm, pty.Winsize{Col: 120, Row: 40}) // when the window changes size
	io.WriteString(ptm, "dir\r\nexit\r\n")
	io.Copy(os.Stdout, ptm) // UTF-8 text and VT sequences; ends with io.EOF once cmd.exe exits
	c.Wait()
}
