package updateprompt_test

import (
	"context"

	"git.radon.win/radon/radlib-go/v2/app/update"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/updateprompt"
	"git.radon.win/radon/radui-go/v2/window"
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
