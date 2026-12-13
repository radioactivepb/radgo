package widget_test

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

// RunApp opens one window and runs it: the whole startup in one call.
// The Root it passes to build closes the window from a button, and
// shows a dialog whose buttons close it themselves.
func ExampleRunApp() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Hello", Width: 400, Height: 200},
	}, func(root *widget.Root) widget.Widget {
		name := widget.NewTextField("Your name")
		greet := func() {
			d := widget.NewDialog("Hello", widget.NewLabel("Hello, "+name.Text()))
			d.AddButton("OK", widget.ButtonPrimary, nil)
			d.OnCancel = d.Close // Escape closes it too
			root.ShowDialog(d)
		}
		return widget.Column(
			name,
			widget.Row(
				widget.NewPrimaryButton("Greet", greet),
				widget.NewButton("Quit", root.Close),
			),
		).WithPadding(widget.Pad(16))
	})
	if err != nil {
		log.Print(err) // no display, or no UI font
	}
}

// RunWith stops when its context is done, here on Ctrl-C, and leaves
// the window open for the caller to close.
func ExampleRunWith() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Hello"})
	if err != nil {
		log.Print(err) // no display
		return
	}
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Print(err)
		return
	}
	root := widget.NewRoot(w, th)
	root.SetContent(widget.NewLabel("Hello"))
	err = widget.RunWith(ctx, app, nil, root)
	if errors.Is(err, context.Canceled) {
		w.Close()
	} else if err != nil {
		log.Print(err)
	}
}

// An app that owns its loop calls Step for each event and once after
// each poll, and makes its root accessible with an Access.
func ExampleRoot_Step() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Own loop"})
	if err != nil {
		log.Print(err)
		return
	}
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Print(err)
		return
	}
	root := widget.NewRoot(w, th)
	root.SetContent(widget.NewLabel("Hello"))

	acc := widget.StartAccess(context.Background(), app, nil)
	defer acc.Close()
	acc.Add(root)
	for app.Running() {
		for ev := range app.PollTimeout(root.Deadline()) {
			root.Step(ev) // handle only
		}
		if err := root.Step(nil); err != nil { // the frame
			log.Print(err)
			return
		}
	}
}

// OpenAccess waits until the accessibility service is ready; without
// one the app carries on without accessibility.
func ExampleOpenAccess() {
	app := window.NewApp()
	defer app.Close()
	acc, err := widget.OpenAccess(context.Background(), app, &widget.AccessOptions{AppName: "Notes"})
	if errors.Is(err, a11y.ErrUnsupported) {
		return // no accessibility service here
	} else if err != nil {
		log.Print(err)
		return
	}
	defer acc.Close()
	// acc.Add(root) for each root, then RunWith with RunOptions.Access,
	// or Root.Step in a loop of one's own.
}

// StartAccess names the app for assistive technologies without making
// the first frame wait for the bus. RunWith uses the Access it is given
// and leaves closing it to the caller.
func ExampleStartAccess() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Notes"})
	if err != nil {
		log.Print(err)
		return
	}
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Print(err)
		return
	}
	root := widget.NewRoot(w, th)
	acc := widget.StartAccess(context.Background(), app, &widget.AccessOptions{AppName: "Notes"})
	defer acc.Close()
	if err := widget.RunWith(context.Background(), app, &widget.RunOptions{Access: acc}, root); err != nil {
		log.Print(err)
	}
}
