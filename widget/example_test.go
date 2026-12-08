package widget_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/widget"
	"git.radon.win/radon/radui-go/widget/icon"
)

// MoveRows applies a reorderable list's OnMove to the slice behind it.
func ExampleMoveRows() {
	items := []string{"a", "b", "c", "d", "e"}
	// The user dragged rows 0 and 2 ("a" and "c") to before row 4 ("e").
	items = widget.MoveRows(items, []int{0, 2}, 4)
	fmt.Println(items)
	// Output: [b d a c e]
}

// A toolbar of icon buttons with a search field pushed to the right.
func ExampleNewToolbar() {
	newNote := func() {}
	filter := func(query string) {}
	toolbar := widget.NewToolbar(
		widget.NewIconButton(icon.NewFile, "New note", newNote),
		widget.NewSeparator(), // stands upright in a toolbar
		widget.NewIconButton(icon.Bold, "Bold", func() {}),
		widget.NewIconButton(icon.Italic, "Italic", func() {}),
		widget.NewSpacer(),
		widget.NewSearchField("Search notes", filter),
	)
	status := widget.NewStatusBar(widget.NewLabel("Ln 1, Col 1"))
	status.SetText("Saved")
	_ = widget.Column(toolbar, widget.Grow(widget.NewTextArea(), 1), status).WithGap(0)
}

// A toast with an Undo action, shown after deleting something.
func ExampleRoot_ShowToast() {
	var root *widget.Root // the window's root
	restore := func() {}
	show := func() {
		root.ShowToast(widget.Toast{
			Text:     "Note moved to the bin",
			Icon:     icon.Delete,
			Action:   "Undo",
			OnAction: restore,
		})
	}
	_ = show
}

// Any function with the Icon signature is an icon: here a filled dot,
// used for an "unsaved changes" marker.
func ExampleIcon() {
	dot := widget.Icon(func(p *widget.Painter, r gfx.Rect, c gfx.Color) {
		p.FillRound(r.Inset(r.W/4), r.W/4, c)
	})
	_ = widget.NewIconButton(dot, "Unsaved changes", nil)
	_ = &widget.MenuItem{Label: "Delete", Icon: widget.TintIcon(icon.Delete, gfx.RGB(204, 46, 46))}
}

// An expander whose header carries an add button.
func ExampleNewExpander() {
	tags := widget.NewList(0, func(int) string { return "" })
	x := widget.NewExpander("Tags", tags)
	x.SetTrailing(widget.NewIconButton(icon.Add, "New tag", func() {}))
	x.SetExpanded(true)
}
