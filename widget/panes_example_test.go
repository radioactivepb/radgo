package widget_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/icon"
)

// A code editor's layout: a file sidebar and an outline at the sides,
// keeping their width as the window is resized, and an editor that
// takes the rest above a bottom panel.
func ExampleNewPanes() {
	files := widget.NewLabel("files")
	editor := widget.NewLabel("editor")
	terminal := widget.NewLabel("terminal")
	outline := widget.NewLabel("outline")

	center := widget.NewPanes(widget.Vertical,
		widget.Pane{Widget: editor, Fill: true, Min: 100},
		widget.Pane{Widget: terminal, Size: 180, Min: 60, Collapsible: true},
	)
	body := widget.NewPanes(widget.Horizontal,
		widget.Pane{Widget: files, Size: 240, Min: 120, Collapsible: true},
		widget.Pane{Widget: center, Fill: true, Min: 200},
		widget.Pane{Widget: outline, Size: 200, Min: 120, Collapsible: true, Collapsed: true},
	)
	fmt.Println(body.Len(), body.Sizes(), body.Collapsed(2))
	// Output:
	// 3 [240 1 200] true
}

// A sidebar with a toolbar button that shows and hides it. It comes
// back at the width the user last dragged it to.
func ExamplePanes_ToggleCollapsed() {
	sidebar := widget.NewLabel("places")
	body := widget.NewPanes(widget.Horizontal,
		widget.Pane{Widget: sidebar, Size: 220, Min: 120, Collapsible: true},
		widget.Pane{Widget: widget.NewLabel("files"), Fill: true},
	)
	toggle := widget.NewIconButton(icon.Sidebar, "Show or hide the sidebar", func() { body.ToggleCollapsed(0) })
	_ = widget.Column(widget.Row(toggle), widget.Grow(body, 1))

	body.SetSizes([]float64{300, 1}) // as if the user dragged it
	body.ToggleCollapsed(0)
	fmt.Println(body.Collapsed(0), body.Sizes()[0])
	body.ToggleCollapsed(0)
	fmt.Println(body.Collapsed(0), body.Sizes()[0])
	// Output:
	// true 300
	// false 300
}

// A StateKeeper keeps a Panes' sizes and collapsed panes between
// launches, in SavedState.Panes.
func ExampleStateKeeper_Panes() {
	saved := widget.SavedState{Panes: map[string]widget.SavedPanes{
		"main": {Sizes: []float64{280, 1}, Collapsed: []bool{true, false}},
	}}
	k := widget.NewStateKeeper(saved)
	body := widget.NewPanes(widget.Horizontal,
		widget.Pane{Widget: widget.NewLabel("mailboxes"), Size: 200, Collapsible: true},
		widget.Pane{Widget: widget.NewLabel("messages"), Fill: true},
	)
	k.Panes("main", body)
	fmt.Println(body.Sizes(), body.Collapsed(0))

	body.ToggleCollapsed(0)
	fmt.Println(k.State().Panes["main"])
	// Output:
	// [280 1] true
	// {[280 1] [false false]}
}
