package main

import (
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/window"
)

func demoTabs(g *gallery) widget.Widget {
	tabs := widget.NewTabs().
		AddTab("General", widget.NewLabel("General settings")).
		AddTab("Network", widget.NewLabel("Network settings")).
		AddTab("About", widget.NewLabel("Version 1.5"))
	tabs.OnChange = func(i int) { g.say("Tab " + tabs.Title(i)) }
	tabs.MinH = 110

	sides := []widget.TabSide{widget.TabsTop, widget.TabsBottom, widget.TabsStart, widget.TabsEnd}
	side := widget.NewSegmentedControl(func(i int) {
		tabs.Side = sides[i]
		tabs.Relayout()
	}, "Top", "Bottom", "Start", "End")
	side.Label = "Tab side"
	side.AlignSelf = widget.AlignStart
	return widget.Column(side, tabs)
}

func demoDocTabs(g *gallery) widget.Widget {
	page := func(name string) widget.Widget {
		area := widget.NewTextArea()
		area.Placeholder = "Text of " + name
		return area
	}
	docs := widget.NewDocTabs()
	docs.Add("notes.txt", page("notes.txt"))
	docs.Add("plan.md", page("plan.md"))
	n := 0
	docs.OnNew = func() (string, widget.Widget) { // the "+" button
		n++
		name := fmt.Sprintf("untitled %d", n)
		return name, page(name)
	}
	docs.OnClose = func(i int) bool { return docs.Len() > 1 }
	docs.Bar().Reorderable = true
	docs.MinH, docs.MaxH = 150, 150
	return docs
}

func demoTabBar(g *gallery) widget.Widget {
	bar := widget.NewTabBar()
	for _, name := range []string{"main.go", "go.mod", "README.md"} {
		bar.Add(name)
	}
	bar.SetIcon(0, icon.Code)
	bar.SetModified(1, true) // unsaved
	bar.OnSelect = func(i int) { g.say("Show " + bar.Title(i)) }
	bar.OnClose = func(i int) { bar.Remove(i) }
	return bar
}

func demoNavView(g *gallery) widget.Widget {
	nav := widget.NewNavView().
		AddItem(icon.Home, "Home", widget.Centered(widget.NewLabel("Home"))).
		AddItem(icon.Mail, "Mail", widget.Centered(widget.NewLabel("Mail"))).
		AddSection("More").
		AddItem(icon.Settings, "Settings", widget.Centered(widget.NewLabel("Settings")))
	nav.SetBadge(1, "4")
	nav.SidebarWidth = 160
	nav.NoAdapt = true // keep the labels in this small space
	nav.MinH, nav.MaxH = 220, 220
	return nav
}

func demoPageStack(g *gallery) widget.Widget {
	var stack *widget.PageStack
	var open func(depth int) widget.Widget
	open = func(depth int) widget.Widget {
		next := widget.NewButton("Open the next level", func() {
			stack.Push(fmt.Sprintf("Level %d", depth+1), open(depth+1))
		})
		return widget.Centered(next)
	}
	stack = widget.NewPageStack("Level 1", open(1))
	stack.MinH, stack.MaxH = 160, 160
	return stack
}

func demoBreadcrumb(g *gallery) widget.Widget {
	path := widget.NewBreadcrumb("Home", "Projects", "radgo", "radui")
	path.SetIcon(0, icon.Home)
	path.OnSelect = func(i int) {
		path.SetSegments(slices.Clone(path.Segments()[:i+1])...)
	}
	path.OnSubmit = func(text string) { g.say("Go to " + text) }
	reset := widget.NewButton("Reset", func() {
		path.SetSegments("Home", "Projects", "radgo", "radui")
	})
	reset.AlignSelf = widget.AlignStart
	return widget.Column(path, reset)
}

func demoWizard(g *gallery) widget.Widget {
	wizard := func() *widget.Wizard {
		name := widget.NewTextField("")
		name.Validate = func(s string) error {
			if s == "" {
				return errors.New("The project needs a name")
			}
			return nil
		}
		accept := widget.NewCheckbox("I accept the terms", nil)
		w := widget.NewWizard(
			widget.WizardPage{Title: "Name", Content: widget.Form("Project name", name)},
			widget.WizardPage{Title: "Terms", Content: accept, Validate: func() error {
				if !accept.Checked() {
					return errors.New("not accepted")
				}
				return nil
			}},
			widget.WizardPage{Title: "Done", Content: widget.NewLabel("Ready to create.")},
		)
		w.OnFinish = func() { g.say("Created " + name.Text()) }
		return w
	}
	open := widget.NewButton("New project…", func() {
		g.root.ShowWizard("New project", wizard())
	})
	open.AlignSelf = widget.AlignStart
	return open
}

func demoMenuBar(g *gallery) widget.Widget {
	wrap := false
	bar := widget.NewMenuBar().
		AddMenu("File",
			&widget.MenuItem{Label: "New", Icon: icon.Add, Action: func() { g.say("New") }},
			&widget.MenuItem{Label: "Recent", Submenu: []*widget.MenuItem{
				{Label: "notes.txt", Action: func() { g.say("notes.txt") }},
			}},
			widget.Sep(),
			&widget.MenuItem{Label: "Close", Disabled: true},
		).
		AddMenu("View",
			&widget.MenuItem{Label: "Wrap lines", Checked: &wrap, Action: func() {
				wrap = !wrap
				g.say(fmt.Sprint("Wrap: ", wrap))
			}},
		)
	// SetText is the message at the start; the rest stays at the end.
	status := widget.NewStatusBar(widget.NewLabel("12 files"), widget.NewLabel("UTF-8"))
	status.SetText("Ready")
	return widget.Column(bar, widget.NewParagraph("The window's content."), status)
}

func demoTitleBar(g *gallery) widget.Widget {
	title := widget.NewLabel("My program")
	search := widget.NewSearchField("Search", nil)
	search.Grow = 1
	bar := widget.NewTitleBar(
		widget.NewIconButton(icon.Menu, "Menu", func() { g.say("Menu") }),
		title,
		search,
	)
	// No window buttons here: they would act on the gallery's window.
	bar.Buttons = []window.TitleButton{}
	return bar
}
