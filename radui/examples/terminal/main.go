// Command terminal shows the two widgets of package widget/terminal: a
// View running the user's shell (PowerShell on Windows) with a find bar
// (Primary+Shift+F), and an Output pane below it where "Run go version"
// shows a command's coloured output. Ctrl+click (Command+click on
// macOS) on an OSC 8 link prints its URI to the log; the example opens
// nothing.
//
//	go run ./examples/terminal
//	go run ./examples/terminal -gpu   # drawn by the graphics card, where that works
//	go run ./examples/terminal -bidi  # right-to-left text in the order it is read in
//
// It is the program the 0.3 smoke items for radgo #43 run.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal"
	"git.radon.win/radon/radgo/radui/window"
)

// shell returns the command the View runs.
func shell() *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("powershell.exe", "-NoLogo")
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	return exec.Command(sh, "-l")
}

func main() {
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	bidi := flag.Bool("bidi", false, "draw right-to-left text in the order it is read in")
	flag.Parse()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(nil)
	}
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Terminal", Width: 900, Height: 640, Renderer: card},
	}, func(r *widget.Root) widget.Widget {
		onLink := func(uri string) { log.Printf("link clicked: %q", uri) }
		view := terminal.NewView(&terminal.Options{OnLink: onLink, Bidi: *bidi})
		out := terminal.NewOutput(&terminal.Options{OnLink: onLink, Bidi: *bidi})
		status := widget.NewLabel("")

		view.OnTitle = func(t string) { r.Window().SetTitle(t) }
		view.OnBell = func() { log.Print("bell") }
		view.OnNotify = func(n vt.Notification) { log.Printf("notification: %q %q", n.Title, n.Body) }
		view.OnClipboard = func(text string) bool {
			log.Printf("program set the clipboard (%d bytes)", len(text))
			return true
		}
		view.OnExit = func(err error) {
			out.WriteString(fmt.Sprintf("\x1b[33mshell exited: %v\x1b[0m\n", err))
			status.SetText("exited")
		}
		if err := view.Start(shell()); err != nil {
			status.SetText("could not start the shell: " + err.Error())
		}

		run := widget.NewButton("Run go version", func() {
			cmd := exec.Command("go", "version", "-m", os.Args[0])
			w := out.Writer()
			cmd.Stdout, cmd.Stderr = w, w
			out.WriteString("\x1b[1;34m$ go version -m " + os.Args[0] + "\x1b[0m\n")
			go func() {
				err := cmd.Run()
				w.Close()
				r.Post(func() {
					if err != nil {
						out.WriteString(fmt.Sprintf("\x1b[31m%v\x1b[0m\n", err))
					} else {
						out.WriteString("\x1b[32mdone\x1b[0m\n")
					}
				})
			}()
		})
		clear := widget.NewButton("Clear", out.Clear)
		out.OnFollow = func(on bool) {
			if on {
				status.SetText("following")
			} else {
				status.SetText("scroll lock")
			}
		}
		bottom := widget.Column(widget.Row(run, clear, status), widget.NewFindBar(out, nil))
		split := widget.NewSplitView(widget.Vertical, widget.NewFindBar(view, nil), bottom)
		r.Post(view.Focus) // once it is in the window
		return split
	})
	if err != nil {
		log.Fatal(err)
	}
}
