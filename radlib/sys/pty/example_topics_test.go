//go:build linux || darwin

package pty_test

import (
	"fmt"
	"io"
	"log"
	"os/exec"

	"git.radon.win/radon/radlib-go/v2/sys/pty"
)

// Run a command in a pseudo-terminal and read what it prints.
func ExampleStart() {
	cmd := exec.Command("ls", "--color=auto")
	ptm, err := pty.Start(cmd, &pty.Options{Size: pty.Winsize{Row: 24, Col: 80}})
	if err != nil {
		log.Print(err)
		return
	}
	defer ptm.Close()
	out, _ := io.ReadAll(ptm) // returns an error at the end on Linux; ignore it
	_ = cmd.Wait()
	fmt.Printf("%d bytes\n", len(out))
}

// Tell the program inside the terminal when its window is resized.
func ExampleSetSize() {
	ptm, tty, err := pty.Open()
	if err != nil {
		log.Print(err)
		return
	}
	defer ptm.Close()
	defer tty.Close()
	if err := pty.SetSize(ptm, pty.Winsize{Row: 40, Col: 120}); err != nil {
		log.Print(err)
		return
	}
	ws, _ := pty.Size(ptm)
	fmt.Println(ws.Row, ws.Col)
}
