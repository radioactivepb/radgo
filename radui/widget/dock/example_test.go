package dock_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/dock"
)

// A Dock with Files left of an editor and Terminal below both. The
// user's moves change its Layout, which the app saves with its
// settings (here as TOML) and gives back to SetLayout at the next
// start.
func ExampleNew() {
	editor := widget.NewCodeEditor()
	d := dock.New([]*dock.Panel{
		{ID: "files", Title: "Files", Content: widget.NewLabel("files")},
		{ID: "terminal", Title: "Terminal", Content: widget.NewLabel("terminal")},
	}, dock.Layout{Root: dock.Node{Axis: widget.Vertical, Children: []dock.Node{
		{Axis: widget.Horizontal, Fill: true, Children: []dock.Node{
			{Panels: []string{"files"}, Size: 240},
			{Center: true, Fill: true},
		}},
		{Panels: []string{"terminal"}, Size: 200},
	}}}, &dock.Options{Center: editor})
	d.OnChange = func() { /* save d.Layout() with the app's settings */ }

	d.Move("terminal", "files", dock.Tab) // as a tab after Files
	b, err := toml.Marshal(d.Layout())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(string(b))

	var saved dock.Layout
	if err := toml.Unmarshal(b, &saved); err == nil {
		fmt.Println(d.SetLayout(saved))
	}
	// Output:
	// version = 1
	//
	// [[root.children]]
	// panels = ["files", "terminal"]
	// selected = "terminal"
	// size = 240.0
	//
	// [[root.children]]
	// center = true
	// size = 1.0
	// fill = true
	// <nil>
}

// Floating needs a window: in a Dock that is in no window's Root,
// Float reports false and the panel stays docked.
func ExampleDock_Float() {
	d := dock.New([]*dock.Panel{{ID: "files", Title: "Files"}}, dock.Layout{Root: dock.Node{Panels: []string{"files"}}}, nil)
	fmt.Println(d.Float("files"), d.Floating("files"), d.Shown("files"))
	// Output:
	// false false true
}
