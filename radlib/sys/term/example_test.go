package term_test

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"git.radon.win/radon/radgo/radlib/sys/term"
)

// A key-at-a-time loop, as a line editor or a game has: raw mode, keys
// read as bytes, the mode restored on the way out.
func ExampleMakeRaw() {
	if !term.IsTerminal(os.Stdin) {
		fmt.Println("standard input is not a terminal")
		return
	}
	old, err := term.MakeRaw(os.Stdin)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer term.Restore(os.Stdin, old)
	term.EnableVT(os.Stdout) // Windows: make the console understand escape sequences

	fmt.Print("press keys, q to quit\r\n")
	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n > 0 && buf[0] == 'q' {
			return
		}
		fmt.Printf("%q\r\n", buf[:n]) // raw mode: "\r\n" ends a line
	}
}

func ExampleReadPassword() {
	fmt.Fprint(os.Stderr, "Password: ")
	pw, err := term.ReadPassword(os.Stdin)
	fmt.Fprintln(os.Stderr) // the Enter that was typed is not echoed
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	defer clear(pw)
	// Use pw.
}

// Redraw on every resize until interrupted.
func ExampleWatchSize() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	sizes, err := term.WatchSize(ctx, os.Stdout)
	if err != nil {
		fmt.Println(err)
		return
	}
	for ws := range sizes {
		fmt.Printf("\x1b[2J\x1b[H%d columns, %d rows\n", ws.Col, ws.Row)
	}
}

// A log writer picks its colours once, at start.
func ExampleDetectColor() {
	switch term.DetectColor(os.Stderr) {
	case term.ColorTrue:
		fmt.Fprint(os.Stderr, "\x1b[38;2;255;128;0mwarning\x1b[0m\n")
	case term.Color256:
		fmt.Fprint(os.Stderr, "\x1b[38;5;208mwarning\x1b[0m\n")
	case term.Color16:
		fmt.Fprint(os.Stderr, "\x1b[33mwarning\x1b[0m\n")
	default:
		fmt.Fprint(os.Stderr, "warning\n")
	}
}

func ExampleColorLevel() {
	for _, l := range []term.ColorLevel{term.ColorNone, term.Color16, term.Color256, term.ColorTrue} {
		fmt.Println(l, l >= term.Color256)
	}
	// Output:
	// none false
	// 16 false
	// 256 true
	// truecolor true
}
