package widget_test

import (
	"context"
	"errors"
	"log"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/app/instance"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

// A document app that runs once per user: opening a file while it runs
// hands the file to the running copy, which opens it and comes to the
// front, and the second process exits.
func ExampleAppOptions_singleInstance() {
	list := widget.NewLabel("")
	open := func(paths ...string) { list.SetText(list.Text() + "\n" + filepath.Join(paths...)) }
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window:         window.Options{Title: "Notes", AppID: "org.example.Notes"},
		SingleInstance: true,
		OnOpen: func(r *widget.Root, m *instance.Message) bool {
			for _, a := range m.Args {
				if !filepath.IsAbs(a) {
					a = filepath.Join(m.Dir, a)
				}
				open(a)
			}
			return true // raise the window
		},
	}, func(r *widget.Root) widget.Widget { return list })
	if errors.Is(err, instance.ErrRunning) {
		return // the running copy has the files
	}
	if err != nil {
		log.Fatal(err)
	}
}
