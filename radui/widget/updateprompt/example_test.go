package updateprompt_test

import (
	"context"
	"errors"
	"log"

	"git.radon.win/radon/radgo/radlib/app/update"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/updateprompt"
	"git.radon.win/radon/radgo/radui/window"
)

var settings struct{ SkippedVersion string }

// Check for an update when the window opens and offer it in a dialog,
// unless the user skipped that version before.
func Example() {
	u := &update.Updater{
		ManifestURL: "https://example.com/notes/latest.json",
		PublicKey:   "RWQ...", // minisign -P value
		Version:     "1.3.2",
	}
	widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Notes"},
	}, func(root *widget.Root) widget.Widget {
		go func() {
			rel, err := u.Check(context.Background())
			if err != nil || rel == nil {
				return // offline, or up to date
			}
			root.Post(func() {
				if rel.Version == settings.SkippedVersion {
					return
				}
				f := updateprompt.New(root, rel, &updateprompt.Options{
					OnSkip: func(v string) { settings.SkippedVersion = v },
				})
				f.ShowDialog()
			})
		}()
		return widget.NewTextArea()
	})
}

// Offer the update in a banner above the content instead, which
// blocks nothing: Install, then "Restart now" once it is installed.
func ExampleFlow_Banner() {
	widget.RunApp(context.Background(), nil, func(root *widget.Root) widget.Widget {
		var rel *update.Release // from Updater.Check
		editor := widget.NewTextArea()
		if rel == nil {
			return editor
		}
		f := updateprompt.New(root, rel, &updateprompt.Options{
			Restart: func() error {
				// Save and unlock first: Restart replaces the process.
				return update.Restart()
			},
		})
		return widget.Column(f.Banner(), widget.Grow(editor, 1))
	})
}

// With an update.Checker: scheduled checks, Skip and Later remembered in
// the program's settings, the previous version kept until the new one
// works, and "What's new" after the restart.
func ExampleWatch() {
	var saved update.State // from the program's settings (app/settings)
	u := &update.Updater{
		ManifestURL: "https://example.com/notes/latest.json",
		PublicKey:   "RWQ...", // minisign -P value
		Version:     "1.3.2",
	}
	c := update.NewChecker(u, saved, func(st update.State) error {
		saved = st
		return nil // write the settings here, before returning
	})
	c.MaxStarts = 3
	c.OnError = func(err error) { log.Print(err) }
	trial := c.State().Trial // before Start, which may clear it
	if errors.Is(c.Start(), update.ErrRolledBack) {
		update.Restart() // into the previous version
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop() // ends the checks when the app quits
	widget.RunApp(ctx, nil, func(root *widget.Root) widget.Widget {
		root.Post(func() {
			c.Healthy() // the window is up: keep this version
			updateprompt.WhatsNew(root, trial, u.Version, nil)
			updateprompt.Watch(ctx, root, c, nil, nil)
		})
		return widget.NewTextArea()
	})
}
