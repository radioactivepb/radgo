package widget_test

import (
	"context"
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/window"
)

// One action shown in a menu and run; disabling it greys the item out
// and stops it from running.
func ExampleAction() {
	saves := 0
	save := widget.NewAction("file.save", "Save", func() { saves++ })
	save.SetShortcuts("Primary+S") // Command-S on macOS, Ctrl+S elsewhere

	item := save.MenuItem()
	item.Action() // what choosing the item does
	save.SetEnabled(false)
	save.Run() // does nothing while disabled

	wrap := widget.NewAction("view.wrap", "Word Wrap", nil)
	wrap.SetCheckable(true)
	wrap.Run() // a checkable action flips Checked
	fmt.Println(item.Label, saves, wrap.Checked())
	// Output: Save 1 true
}

// An app's commands as actions, each shown in the menu bar, the
// toolbar and the command palette, with shortcuts that work in the
// whole window, also for the one that is in no menu.
func ExampleRoot_AddActions() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Notes"},
	}, func(root *widget.Root) widget.Widget {
		save := widget.NewAction("file.save", "Save", func() { /* save */ })
		save.SetShortcuts("Primary+S")
		save.SetIcon(icon.Download)
		wrap := widget.NewAction("view.wrap", "Word Wrap", func() { /* rewrap */ })
		wrap.SetCheckable(true)
		palette := widget.NewAction("view.palette", "Command Palette", nil)
		palette.SetShortcuts("Primary+Shift+P")
		palette.OnRun = func() {
			root.ShowCommandPalette(widget.NewCommandPalette(widget.ActionCommands(root.Actions()...)))
		}
		root.AddActions(save, wrap, palette)

		bar := widget.NewMenuBar().
			AddMenu("File", save.MenuItem()).
			AddMenu("View", wrap.MenuItem())
		tools := widget.NewToolbar(save.ToolButton(), wrap.ToolButton())
		return widget.Column(bar, tools, widget.NewTextArea())
	})
	if err != nil {
		fmt.Println(err)
	}
}

// history is a tiny undo stack: what UpdateUndo needs of one.
type history struct{ steps, undone []string }

func (h *history) CanUndo() bool { return len(h.steps) > 0 }
func (h *history) CanRedo() bool { return len(h.undone) > 0 }
func (h *history) UndoLabel() string {
	if len(h.steps) == 0 {
		return ""
	}
	return h.steps[len(h.steps)-1]
}
func (h *history) RedoLabel() string {
	if len(h.undone) == 0 {
		return ""
	}
	return h.undone[len(h.undone)-1]
}

// Undo and Redo actions kept in step with an undo stack.
func ExampleUpdateUndo() {
	h := &history{}
	undo := widget.NewAction("edit.undo", "Undo", nil)
	redo := widget.NewAction("edit.redo", "Redo", nil)
	undo.SetShortcuts("Primary+Z")
	redo.SetShortcuts("Primary+Shift+Z")
	undo.OnRun = func() {
		n := len(h.steps) - 1
		h.undone, h.steps = append(h.undone, h.steps[n]), h.steps[:n]
		widget.UpdateUndo(undo, redo, h)
	}

	h.steps = append(h.steps, "Rename")
	widget.UpdateUndo(undo, redo, h)
	fmt.Println(undo.Label(), undo.Enabled(), "/", redo.Label(), redo.Enabled())
	undo.Run()
	fmt.Println(undo.Label(), undo.Enabled(), "/", redo.Label(), redo.Enabled())
	// Output:
	// Undo Rename true / Redo false
	// Undo false / Redo Rename true
}
