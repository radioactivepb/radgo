package terminal_test

import (
	"os/exec"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal"
)

// An Output shows a command's coloured output as it runs, with a find
// bar over it.
func ExampleNewOutput() {
	out := terminal.NewOutput(nil)
	view := widget.NewFindBar(out, nil) // put view in the window
	_ = view

	run := func() {
		cmd := exec.Command("go", "build", "./...")
		w := out.Writer()
		cmd.Stdout, cmd.Stderr = w, w
		go func() {
			err := cmd.Run()
			w.Close()
			_ = err // report it on the UI goroutine with Root.Post
		}()
	}
	_ = run
}
