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

// With Options.AutoHide, panels can be unpinned to strips along the
// dock's sides; their Layout keeps the place to pin them back to.
func ExampleDock_AutoHide() {
	d := dock.New([]*dock.Panel{
		{ID: "files", Title: "Files", Content: widget.NewLabel("files")},
	}, dock.Layout{Root: dock.Node{Axis: widget.Horizontal, Children: []dock.Node{
		{Panels: []string{"files"}},
		{Center: true, Fill: true},
	}}}, &dock.Options{Center: widget.NewCodeEditor(), AutoHide: true})

	d.AutoHide("files") // onto the strip at the start, the nearest side
	n := d.Layout().Root.Children[0]
	fmt.Println(d.AutoHidden("files"), n.Unpinned, n.Edge)
	d.Pin("files") // back where it was
	fmt.Println(d.AutoHidden("files"), d.Layout().Root.Children[0].Panels)
	// Output:
	// true [files] Start
	// false [files]
}

// Floating needs a window: in a Dock that is in no window's Root,
// Float reports false and the panel stays docked.
func ExampleDock_Float() {
	d := dock.New([]*dock.Panel{{ID: "files", Title: "Files"}}, dock.Layout{Root: dock.Node{Panels: []string{"files"}}}, nil)
	fmt.Println(d.Float("files"), d.Floating("files"), d.Shown("files"))
	// Output:
	// false false true
}

// An IDE's editor area: with Options.Documents the center holds
// documents as panels, added and removed while the app runs. NewPanel
// makes the documents of a saved layout again at the next start.
func ExampleDock_AddPanel() {
	document := func(id string) *dock.Panel {
		return &dock.Panel{ID: id, Title: id, Content: widget.NewCodeEditor(), Document: true}
	}
	options := &dock.Options{
		Documents: true,
		Center:    widget.NewLabel("Open a file to edit it."), // while none is open
		NewPanel:  document,
	}
	def := dock.Layout{Root: dock.Node{Center: true}}
	d := dock.New(nil, def, options)
	for _, name := range []string{"main.go", "dock.go", "doc.go"} {
		if err := d.AddPanel(document(name)); err != nil {
			fmt.Println(err)
		}
	}
	d.Move("doc.go", "main.go", dock.End) // a second document group
	d.SetModified("doc.go", true)
	saved := d.Layout() // keep it with the app's settings

	next := dock.New(nil, def, options) // the next start
	if err := next.SetLayout(saved); err != nil {
		fmt.Println(err)
		return
	}
	for _, group := range next.Layout().Root.Children {
		fmt.Println(group.Panels)
	}
	next.Close("doc.go") // removes the document
	fmt.Println(next.Panel("doc.go") == nil, next.Layout().Root.Panels)
	// Output:
	// [main.go dock.go]
	// [doc.go]
	// true [main.go dock.go]
}
