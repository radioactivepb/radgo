package widget_test

import (
	"context"
	"errors"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/tray"
	"git.radon.win/radon/radgo/radui/window"
)

// A tray program: it has no window, and asks a question from its tray
// menu in a window of the dialog's own.
func ExampleNewDialogRoot() {
	run := func() error {
		app := window.NewApp()
		defer app.Close()
		if err := app.Err(); err != nil {
			return err
		}
		app.SetKeepRunning(true) // no window keeps the loop going
		theme, err := widget.NewTheme(widget.Light)
		if err != nil {
			return err
		}
		root := widget.NewDialogRoot(app, theme)
		ctx, quit := context.WithCancel(context.Background())
		defer quit()
		icon, err := tray.New(ctx, root, &tray.Options{
			ID:    "org.example.Backup",
			Title: "Backup",
			Icon:  "drive-harddisk",
			Menu: []*widget.MenuItem{
				// The menu's actions run on the UI goroutine.
				{Label: "Remove Account", Action: func() {
					root.Confirm("Remove this account?", "Its backups stay on the server.", "Remove", "", func(ok bool) {
						if ok {
							root.Alert("Account removed", "Backups of this computer have stopped.", nil)
						}
					})
				}},
				{Label: "Quit", Action: quit},
			},
		})
		if err != nil {
			return err
		}
		defer icon.Close()
		if err := widget.RunWith(ctx, app, nil, root); !errors.Is(err, context.Canceled) {
			return err
		}
		return nil // Quit
	}
	_ = run
}
