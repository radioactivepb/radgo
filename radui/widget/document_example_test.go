package widget_test

import (
	"os"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// A plain-text editor's file handling: the title follows the file and
// its unsaved changes, closing the window asks to save them, the File
// commands have their usual shortcuts, and a second launch's file
// argument opens in the running copy.
func ExampleNewDocumentController() {
	var doc *widget.DocumentController
	opt := &widget.AppOptions{
		Window:         window.Options{Title: "Editor", AppID: "org.example.Editor"},
		SingleInstance: true,
		OnOpen: func(r *widget.Root, m *instance.Message) bool {
			doc.HandleArgs(m.Args, m.Dir)
			return true
		},
	}
	build := func(root *widget.Root) widget.Widget {
		area := widget.NewTextArea()
		doc = widget.NewDocumentController(root, &widget.DocumentOptions{
			AppName: "Editor",
			Filters: []window.FileFilter{{Name: "Text", Patterns: []string{"*.txt"}}},
			Load: func(path string) error {
				b, err := os.ReadFile(path)
				if err == nil {
					area.SetText(string(b))
				}
				return err
			},
			Save: func(path string) error {
				return os.WriteFile(path, []byte(area.Text()), 0o644)
			},
			New: func() { area.SetText("") },
		})
		doc.SetEditor(area) // follows its edits, and undo back to the saved text
		root.OnClose = doc.MayClose
		root.AddActions(doc.Actions()...)
		doc.HandleArgs(os.Args[1:], ".")
		return area
	}
	_, _ = opt, build // widget.RunApp(ctx, opt, build) in main
}
