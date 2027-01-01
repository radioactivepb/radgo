package widget_test

import (
	"fmt"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// cookbookT stands in for the *testing.T a test passes to
// widgettest.New; examples have none.
type cookbookT struct{ testing.TB }

func (cookbookT) Helper()                   {}
func (cookbookT) Fatalf(f string, a ...any) { panic(fmt.Sprintf(f, a...)) }

// A window holding a list and a line that names the chosen row. Pass the
// same content to RunApp to show it; here widgettest drives it without a
// window.
func Example_windowWithList() {
	names := []string{"Ada", "Grace", "Linus"}
	chosen := widget.NewLabel("Nothing chosen")
	list := widget.NewList(len(names), func(i int) string { return names[i] })
	list.OnSelect = func() { chosen.SetText("Chosen: " + names[list.SelectedIndex()]) }
	content := widget.Column(widget.Grow(list, 1), chosen)

	// In the app:
	//	widget.RunApp(ctx, &widget.AppOptions{Window: window.Options{Title: "People"}},
	//		func(*widget.Root) widget.Widget { return content })
	h := widgettest.New(cookbookT{}, content, &widgettest.Options{Width: 320, Height: 240})
	h.Root().SetFocus(list)
	h.Press(window.KeyDown, 0)
	h.Press(window.KeyDown, 0)
	fmt.Println(chosen.Text())
	// Output: Chosen: Grace
}

// Ask for a file with the desktop's own dialog, then read it or write
// it. The callback runs on the UI goroutine. A cancelled dialog and a
// desktop without dialogs both arrive as e.Err.
func Example_openAndSaveFile() {
	text := widget.NewTextArea()
	status := widget.NewLabel("")
	filters := []window.FileFilter{{Name: "Text", Patterns: []string{"*.txt"}}}

	open := func(root *widget.Root) {
		root.ShowFileDialog(window.FileDialog{Mode: window.OpenFile, Filters: filters},
			func(e window.FileDialogEvent) {
				if e.Err != nil {
					status.SetText(e.Err.Error())
					return
				}
				b, err := os.ReadFile(e.Paths[0])
				if err != nil {
					status.SetText(err.Error())
					return
				}
				text.SetText(string(b))
			})
	}
	save := func(root *widget.Root) {
		root.ShowFileDialog(window.FileDialog{Mode: window.SaveFile, Name: "note.txt", Filters: filters},
			func(e window.FileDialogEvent) {
				if e.Err != nil {
					status.SetText(e.Err.Error())
					return
				}
				// radlib/sys/atomicfile.WriteFile keeps the old file if this fails.
				if err := os.WriteFile(e.Paths[0], []byte(text.Text()), 0o644); err != nil {
					status.SetText(err.Error())
				}
			})
	}

	h := widgettest.New(cookbookT{}, widget.Column(text, status), nil)
	open(h.Root()) // widgettest has no desktop, so the answer is an error
	fmt.Println(status.Text())
	_ = save
	// Output: window: the desktop has no file dialog service
}

// Files dropped from a file manager onto a list arrive in Drag.Files.
func Example_dropFiles() {
	var files []string
	list := widget.NewList(0, func(i int) string { return files[i] })
	list.OnDragOver = func(d *widget.Drag, _ widget.DropAt) window.DragAction {
		return window.DragCopy
	}
	list.OnDrop = func(d *widget.Drag, _ widget.DropAt, _ window.DragAction) {
		files = append(files, d.Files...)
		list.SetCount(len(files))
	}

	// What the toolkit calls when two files are let go over the list:
	list.OnDrop(&widget.Drag{Files: []string{"/tmp/a.png", "/tmp/b.png"}}, widget.DropAt{}, window.DragCopy)
	fmt.Println(files)
	// Output: [/tmp/a.png /tmp/b.png]
}

// Copy text to the clipboard and read it back.
func Example_clipboard() {
	h := widgettest.New(cookbookT{}, widget.NewLabel("x"), nil)
	root := h.Root()
	root.SetClipboard("hello")
	fmt.Println(root.Clipboard())
	// Output: hello
}
