package term_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/sys/pty"
	"git.radon.win/radon/radlib-go/v2/sys/term"
)

// A pty stands in for a terminal here; a program passes os.Stdout.
func ExampleSize() {
	ptm, tty, err := pty.Open()
	if err != nil {
		fmt.Println(err)
		return
	}
	defer ptm.Close()
	defer tty.Close()
	pty.SetSize(ptm, pty.Winsize{Col: 100, Row: 30})

	fmt.Println(term.IsTerminal(tty))
	ws, err := term.Size(tty)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(ws.Col, ws.Row)
	// Output:
	// true
	// 100 30
}
