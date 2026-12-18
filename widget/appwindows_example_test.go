package widget_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

// A "New window" button opens another window that runs in the same
// loop with the same theme; RunApp returns when the last one closes.
func ExampleApp_OpenWindow() {
	n := 0
	var page func(root *widget.Root) widget.Widget
	page = func(root *widget.Root) widget.Widget {
		n++
		newWindow := func() {
			_, err := root.App().OpenWindow(window.Options{Title: fmt.Sprintf("Window %d", n+1)}, page)
			if err != nil {
				root.Alert("New window", err.Error(), nil)
			}
		}
		return widget.Row(
			widget.NewButton("New window", newWindow),
			widget.NewButton("Close", root.Close),
			widget.NewButton("Quit", root.App().Quit),
		).WithPadding(widget.Pad(16))
	}
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Window 1", Width: 400, Height: 200},
	}, page)
	if err != nil {
		log.Print(err) // no display, or no UI font
	}
}

// A preferences window switches the theme of every open window.
func ExampleApp_SetTheme() {
	prefs := func(root *widget.Root) {
		app := root.App()
		app.OpenWindow(window.Options{Title: "Preferences"}, func(p *widget.Root) widget.Widget {
			setScheme := func(s widget.Scheme) {
				t, err := widget.NewTheme(s)
				if err != nil {
					p.Alert("Theme", err.Error(), nil)
					return
				}
				app.SetFollowSystem(false) // keep the chosen scheme
				app.SetTheme(t)
			}
			return widget.Row(
				widget.NewButton("Light", func() { setScheme(widget.Light) }),
				widget.NewButton("Dark", func() { setScheme(widget.Dark) }),
			).WithPadding(widget.Pad(16))
		})
	}
	err := widget.RunApp(context.Background(), nil, func(root *widget.Root) widget.Widget {
		return widget.NewButton("Preferences…", func() { prefs(root) })
	})
	if err != nil {
		log.Print(err)
	}
}
