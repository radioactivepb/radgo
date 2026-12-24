// Command dock shows package widget/dock as an IDE-style window: Files
// and Outline on the left, an editor in the center, Terminal and
// Problems at the bottom. Drag a tab to move a panel, drag it out of
// the window (or pick Float in the group's "⋯" menu) to float it, and
// drag it back to dock it. Auto-hide, in the same menu, unpins a panel
// to a strip along the window's side; click its title there to slide it
// out, and the pin to put it back. Ctrl+S (Cmd+S on a Mac) saves: the status
// line says "Saved", from the main window or a floating one, except
// while the Terminal panel's terminal has the focus (on Linux and
// Windows it sends Ctrl+S to the shell; click a tab first). The layout
// is kept in layout.toml in the user's config directory, so the next
// start puts every panel, docked or floating, where it was.
//
//	go run ./radui/examples/dock
//	go run ./radui/examples/dock -documents   # files open as panels in the center
//	go run ./radui/examples/dock -gpu   # drawn by the graphics card, where that works
//
// It is the program the 0.3 smoke items for radgo #42 run.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/dock"
	"git.radon.win/radon/radgo/radui/widget/terminal"
	"git.radon.win/radon/radgo/radui/window"
)

// settings is what the example keeps between runs.
type settings struct {
	Dock dock.Layout `toml:"dock"`
}

// defaultLayout puts Files and Outline left of the editor, and Terminal
// and Problems as tabs below both.
func defaultLayout() dock.Layout {
	return dock.Layout{Root: dock.Node{Axis: widget.Vertical, Children: []dock.Node{
		{Axis: widget.Horizontal, Fill: true, Children: []dock.Node{
			{Panels: []string{"files", "outline"}, Size: 240},
			{Center: true, Fill: true},
		}},
		{Panels: []string{"terminal", "problems"}, Size: 220},
	}}}
}

// app is the example's content: the dock, a bar above it and the
// status line below.
type app struct {
	dock   *dock.Dock
	status *widget.Label
	term   *terminal.View
	ui     widget.Widget
	root   *widget.Root
}

var files = []string{"main.go", "dock.go", "float.go", "layout.go", "README.md"}

// build makes the window's content laid out as saved (the default
// layout where saved is nil or refused). startShell runs a shell in
// the Terminal panel; documents opens the files as documents.
func build(r *widget.Root, saved *dock.Layout, startShell, documents bool) *app {
	a := &app{status: widget.NewLabel("Ready"), root: r}
	editor := widget.NewCodeEditor()
	editor.SetLabel("Editor")
	editor.SetText("package main\n\nfunc main() {\n\tprintln(\"hello, dock\")\n}\n")

	fileList := widget.NewList(len(files), func(i int) string { return files[i] })
	fileList.SetLabel("Files")
	outline := widget.NewList(2, func(i int) string { return []string{"package main", "func main()"}[i] })
	outline.SetLabel("Outline")
	problems := widget.NewList(1, func(int) string { return "main.go:4: println is for debugging" })
	problems.SetLabel("Problems")
	a.term = terminal.NewView(nil)
	a.term.SetLabel("Terminal")
	if startShell {
		if err := a.term.Start(shell()); err != nil {
			a.status.SetText("could not start the shell: " + err.Error())
		}
	}

	opt := &dock.Options{Center: editor, AutoHide: true}
	if documents {
		fileList.OnActivate = func(i int) { a.openFile(files[i]) }
		opt = &dock.Options{Center: widget.NewLabel("Double-click a file, or press Enter on it, to open it."),
			Documents: true, NewPanel: a.documentFor, AutoHide: true}
	}
	a.dock = dock.New([]*dock.Panel{
		{ID: "files", Title: "Files", Content: fileList},
		{ID: "outline", Title: "Outline", Content: outline},
		{ID: "terminal", Title: "Terminal", Content: a.term},
		{ID: "problems", Title: "Problems", Content: problems},
	}, defaultLayout(), opt)
	if saved != nil {
		if err := a.dock.SetLayout(*saved); err != nil {
			log.Printf("saved layout: %v (using the default)", err)
		}
	}

	save := widget.NewAction("save", "Save", func() {
		if documents {
			a.status.SetText(a.saveDocument())
			return
		}
		a.status.SetText("Saved at " + time.Now().Format("15:04:05"))
	})
	save.SetShortcuts("Primary+S")
	r.AddActions(save)

	var bar []widget.Widget
	for _, id := range []string{"files", "outline", "terminal", "problems"} {
		p := a.dock.Panel(id)
		bar = append(bar, widget.NewButton(p.Title, func() { a.dock.Show(id) }))
	}
	bar = append(bar, widget.NewButton("Reset layout", a.dock.ResetLayout))
	a.ui = widget.Column(
		widget.Row(bar...).WithGap(8).WithPadding(widget.Pad(6)),
		widget.Grow(a.dock, 1),
		widget.Row(a.status).WithPadding(widget.Pad(6)),
	)
	return a
}

// shell is the program the Terminal panel runs.
func shell() *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("powershell.exe", "-NoLogo")
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	return exec.Command(sh, "-l")
}

// settingsPath is where the layout is kept, or "" without a config
// directory.
func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "radgo-dock-example", "layout.toml")
}

// load reads the saved layout; nil when there is none or it cannot be
// read.
func load(path string) *dock.Layout {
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
	return &s.Dock
}

// store writes l to path.
func store(path string, l dock.Layout) error {
	if path == "" {
		return nil
	}
	b, err := toml.Marshal(settings{Dock: l})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func main() {
	documents := flag.Bool("documents", false, "open the files as documents in the center")
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	flag.Parse()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(nil)
	}
	path := settingsPath()
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Dock", Width: 1100, Height: 760, Renderer: card},
	}, func(r *widget.Root) widget.Widget {
		a := build(r, load(path), true, *documents)
		r.OnClose = func() bool {
			if err := store(path, a.dock.Layout()); err != nil {
				log.Printf("saving the layout: %v", err)
			}
			return true
		}
		a.term.OnExit = func(err error) { a.status.SetText(fmt.Sprintf("shell exited: %v", err)) }
		return a.ui
	})
	if err != nil {
		log.Fatal(err)
	}
}
