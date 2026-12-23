package widget_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/app/settings"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// An app keeps its window and layout in its settings file (radlib's
// app/settings) and restores them at the next launch. A real app opens
// the store with dirs.Default().AppID(...) and no Path; this example
// uses a temporary folder.
func ExampleStateKeeper() {
	type Prefs struct {
		Theme  string            `toml:"theme"`
		Layout widget.SavedState `toml:"layout"`
	}
	dir, _ := os.MkdirTemp("", "keepstate")
	defer os.RemoveAll(dir)
	opt := &settings.Options{Path: filepath.Join(dir, "settings.toml"), System: []string{}}

	launch := func(userMoves func(*widget.SplitView, *widget.Tabs)) {
		st, err := settings.Open(dirs.App{}, Prefs{Theme: "light"}, opt)
		if st == nil {
			fmt.Println(err)
			return
		}
		defer st.Close()

		layout := st.Get().Layout
		k := widget.NewStateKeeper(layout)
		wo := window.Options{Title: "Files"}
		layout.Window.Apply(&wo) // app.NewWindow(wo) opens at the saved size

		split := widget.NewSplitView(widget.Horizontal, widget.NewLabel("files"), widget.NewLabel("preview"))
		tabs := widget.NewTabs().AddTab("General", widget.NewLabel("…")).AddTab("Advanced", widget.NewLabel("…"))
		k.Split("main", split)
		k.Tabs("settings", tabs)
		// With a Root: k.Window(root), and save in root.OnClose.
		fmt.Printf("ratio %.2f, tab %d\n", split.Ratio, tabs.Selected())

		if userMoves != nil {
			userMoves(split, tabs)
		}
		st.Update(func(p *Prefs) { p.Layout = k.State() })
	}

	launch(func(s *widget.SplitView, t *widget.Tabs) { s.SetRatio(0.3); t.Select(1) })
	launch(nil)
	// Output:
	// ratio 0.50, tab 0
	// ratio 0.30, tab 1
}

// With RunApp: open the window at the saved size, restore the rest once
// the Root exists, and save when the window closes.
func ExampleStateKeeper_runApp() {
	type Prefs struct {
		Layout widget.SavedState `toml:"layout"`
	}
	st, err := settings.Open(dirs.Default().AppID("org.example.Files", "files"), Prefs{}, nil)
	if st == nil {
		fmt.Println(err)
		return
	}
	defer st.Close() // writes what is pending

	layout := st.Get().Layout
	k := widget.NewStateKeeper(layout)
	opt := &widget.AppOptions{Window: window.Options{Title: "Files", Width: 900, Height: 600}}
	layout.Window.Apply(&opt.Window)

	widget.RunApp(context.Background(), opt, func(r *widget.Root) widget.Widget {
		split := widget.NewSplitView(widget.Horizontal, widget.NewLabel("folders"), widget.NewLabel("files"))
		k.Window(r)
		k.Split("main", split)
		r.OnClose = func() bool {
			st.Update(func(p *Prefs) { p.Layout = k.State() })
			return true
		}
		return split
	})
}
