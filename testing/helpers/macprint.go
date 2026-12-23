//go:build ignore

// macprint opens the macOS print panel from a window, to try Escape after
// "Save as PDF" (radgo #50). The smoke runner builds it inside radui of the
// checkout under test. Click the right third of the window to open the
// panel. It prints what the print call returned and what the app itself
// gets. It makes a one-page empty PDF: never press Print in the panel.
package main

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/print"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "click the right third to print", Width: 720, Height: 520})
	if err != nil {
		panic(err)
	}
	for app.Running() {
		for ev := range app.PollTimeout(20 * time.Millisecond) {
			switch e := ev.(type) {
			case window.CloseEvent:
				e.Window.Close()
			case window.KeyEvent:
				fmt.Printf("%T %+v\n", e, e)
			case window.ButtonEvent:
				if !e.Pressed || e.X < 480 {
					continue
				}
				parent := print.ParentOf(w)
				go func() {
					var b bytes.Buffer
					d := pdf.NewWriter(&b, nil)
					d.NewPage(pdf.A4)
					d.Close()
					_, err := print.PDF(context.Background(), &b, &print.Options{Parent: parent, Title: "escape check"})
					fmt.Println("print:", err)
				}()
			}
		}
		if !w.Closed() && !w.FramePending() {
			w.Framebuffer().Clear(gfx.RGB(200, 220, 255))
			w.Present()
		}
	}
}
