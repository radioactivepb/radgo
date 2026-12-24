// Command dockwindows shows linked docks (widget/dock, dock.Group): two
// windows, "Project" and "Tools", whose panels move between them. Drag a
// tab or a group's grip from one window onto the other, or pick "Move to
// Tools" (or "Move to Project") in a group's "⋯" menu. Closing the
// Tools window sends the panels it borrowed back home; closing the Project
// window ends the program with every panel in place. The layouts of both are kept
// in windows.toml in the user's config directory, so the next start
// puts every panel in the window it was in.
//
//	go run ./radui/examples/dockwindows
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/dock"
	"git.radon.win/radon/radgo/radui/window"
)

// settings is what the example keeps between runs: one Layout for each
// window's Dock.
type settings struct {
	Project dock.Layout `toml:"project"`
	Tools   dock.Layout `toml:"tools"`
}

// docks are the two linked docks.
type docks struct {
	project, tools *dock.Dock
}

// build makes the two docks, linked, and restores what path holds. Both
// are made before either is restored, so each finds the other's panels.
// From then on every change of either saves both.
func build(path string) *docks {
	group := &dock.Group{}
	list := func(label string, items ...string) widget.Widget {
		l := widget.NewList(len(items), func(i int) string { return items[i] })
		l.SetLabel(label)
		return l
	}
	editor := widget.NewCodeEditor()
	editor.SetLabel("Editor")
	editor.SetText("package main\n\nfunc main() {}\n")
	notes := widget.NewTextField("Type here, then move the panel")
	notes.SetLabel("Notes")

	a := &docks{}
	a.project = dock.New([]*dock.Panel{
		{ID: "files", Title: "Files", Content: list("Files", "main.go", "README.md")},
		{ID: "outline", Title: "Outline", Content: list("Outline", "func main()")},
	}, dock.Layout{Root: dock.Node{Children: []dock.Node{
		{Panels: []string{"files", "outline"}},
		{Center: true, Fill: true},
	}}}, &dock.Options{Center: editor, AutoHide: true, Group: group})
	a.tools = dock.New([]*dock.Panel{
		{ID: "notes", Title: "Notes", Content: notes},
		{ID: "problems", Title: "Problems", Content: list("Problems", "none")},
	}, dock.Layout{Root: dock.Node{Axis: widget.Vertical, Children: []dock.Node{
		{Panels: []string{"notes"}, Fill: true},
		{Panels: []string{"problems"}, Size: 160},
	}}}, &dock.Options{AutoHide: true, Group: group})

	if s := load(path); s != nil {
		if err := a.project.SetLayout(s.Project); err != nil {
			log.Printf("saved layout: %v (using the default)", err)
		}
		if err := a.tools.SetLayout(s.Tools); err != nil {
			log.Printf("saved layout: %v (using the default)", err)
		}
	}
	save := func() {
		if err := store(path, settings{Project: a.project.Layout(), Tools: a.tools.Layout()}); err != nil {
			log.Printf("saving the layout: %v", err)
		}
	}
	a.project.OnChange, a.tools.OnChange = save, save
	return a
}

// settingsPath is where the layouts are kept, or "" without a config
// directory.
func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "radgo-dock-example", "windows.toml")
}

// load reads the saved settings; nil when there are none or they cannot
// be read.
func load(path string) *settings {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var s settings
	if err := toml.Unmarshal(b, &s); err != nil {
		log.Printf("%s: %v", path, err)
		return nil
	}
	return &s
}

// store writes s to path.
func store(path string, s settings) error {
	if path == "" {
		return nil
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func main() {
	a := build(settingsPath())
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Project", Width: 760, Height: 560},
	}, func(r *widget.Root) widget.Widget {
		// Quit, not two windows closing one after the other, each sending
		// its borrowed panels home first.
		r.OnClose = func() bool { r.App().Quit(); return true }
		var tools *widget.Root
		openTools := func() {
			if tools != nil && !tools.Window().Closed() {
				return
			}
			var err error
			tools, err = r.App().OpenWindow(window.Options{Title: "Tools", Width: 480, Height: 480},
				func(*widget.Root) widget.Widget { return a.tools })
			if err != nil {
				log.Printf("opening the Tools window: %v", err)
			}
		}
		openTools()
		bar := widget.Row(
			widget.NewButton("Tools window", openTools),
			widget.NewButton("Reset layout", func() {
				a.project.ResetLayout()
				a.tools.ResetLayout()
				a.project.OnChange()
			}),
		).WithGap(8).WithPadding(widget.Pad(6))
		return widget.Column(bar, widget.Grow(a.project, 1))
	})
	if err != nil {
		log.Fatal(err)
	}
}
