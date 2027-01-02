package main

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/widget/syntax"
)

// gallery is the running program. Demos use its root for dialogs and
// menus, and say to report what happened.
type gallery struct {
	root    *widget.Root
	light   *widget.Theme // the fonts; every theme is made from it
	status  *widget.StatusBar
	nav     *widget.NavView
	content widget.Widget
	pages   []page
	columns []*widget.Flex    // one per page, empty until first shown
	codes   []*widget.DocView // the code blocks built so far
	recolor []func()          // for what else has colours of its own for light and dark
	grammar *highlight.Registry
}

// say shows s in the status bar.
func (g *gallery) say(s string) { g.status.SetText(s) }

// newGallery builds the program's widgets in root.
func newGallery(root *widget.Root, light *widget.Theme) *gallery {
	g := &gallery{root: root, light: light, grammar: grammars.Default(), pages: pages()}
	g.status = widget.NewStatusBar(widget.NewLabel("radui/examples/gallery"))
	g.status.SetText("Ready")

	g.nav = widget.NewNavView()
	g.nav.Label = "Pages"
	g.nav.Grow = 1
	section := ""
	for i, p := range g.pages {
		if p.section != section {
			section = p.section
			g.nav.AddSection(section)
		}
		col := widget.Column().WithPadding(widget.Pad(20))
		col.Gap = 16
		g.columns = append(g.columns, col)
		scroll := widget.NewScrollView(col)
		g.nav.AddItem(p.icon, p.title, scroll)
		if i == 0 {
			g.fill(0)
		}
	}
	g.nav.OnChange = g.fill

	// Code is coloured for the theme it is under.
	root.OnThemeChange = func(*widget.Theme) {
		for _, v := range g.codes {
			v.Rebuild()
		}
		for _, f := range g.recolor {
			f()
		}
	}

	column := widget.Column(g.switches(), widget.NewSeparator(), g.nav, g.status)
	column.Gap = 0
	g.content = column
	return g
}

// switches is the row at the top: theme, size and direction.
func (g *gallery) switches() widget.Widget {
	theme := widget.NewSegmentedControl(func(i int) {
		switch i {
		case 0:
			g.root.SetTheme(g.light)
			g.root.SetFollowSystem(true)
		case 1:
			g.root.FollowSystem = false
			g.root.SetTheme(g.light.WithScheme(widget.Light))
		case 2:
			g.root.FollowSystem = false
			g.root.SetTheme(g.light.WithScheme(widget.Dark))
		}
	}, "System", "Light", "Dark")
	theme.Label = "Theme"

	sizes := []float64{1, 1.25, 1.5, 2}
	size := widget.NewSegmentedControl(func(i int) { g.root.SetUIScale(sizes[i]) }, "100%", "125%", "150%", "200%")
	size.Label = "Size"

	direction := widget.NewSegmentedControl(func(i int) {
		g.root.SetDirection([]widget.Direction{widget.DirLTR, widget.DirRTL}[i])
	}, "Left to right", "Right to left")
	direction.Label = "Direction"
	if g.root.Direction() == widget.DirRTL {
		direction.Select(1)
	}

	row := widget.Row(theme, size, direction).WithPadding(widget.PadXY(12, 8))
	row.Gap = 16
	row.Wrap = true
	return row
}

// fill builds page i the first time it is shown.
func (g *gallery) fill(i int) {
	col := g.columns[i]
	if len(col.Children()) > 0 {
		return
	}
	p := g.pages[i]
	about := widget.NewParagraph(p.about)
	about.Muted = true
	col.Add(widget.NewHeading(p.title), about)
	for _, d := range p.demos {
		col.Add(g.card(d))
	}
}

// card shows one demo: the live widgets, and under them the code.
func (g *gallery) card(d demo) widget.Widget {
	live := d.build(g)
	code := sourceOf(d.build)

	view := widget.NewDocView()
	view.Highlight = func(text, lang string) []widget.Span {
		dark := g.root.Theme().Scheme == widget.Dark
		return syntax.CodeBlocks(g.grammar, themes.ForMode(dark))(text, lang)
	}
	view.SetBlocks([]widget.Block{{Kind: widget.BlockCode, Lang: "go", Code: code}})
	view.SetDirection(widget.DirLTR) // Go is written left to right
	view.Label = "Code for " + d.title
	view.Grow = 1
	view.Shrink = 1
	g.codes = append(g.codes, view)

	copyCode := widget.NewIconButton(icon.Copy, "Copy the code", func() {
		g.root.SetClipboard(code)
		g.say("Copied the code for " + d.title)
	})
	copyCode.AlignSelf = widget.AlignStart

	body := widget.Column(live, widget.NewSeparator(), widget.Row(view, copyCode))
	body.Gap = 12
	return widget.NewCard(d.title, d.note, body)
}

// titles lists the page names.
func (g *gallery) titles() []string {
	var s []string
	for _, p := range g.pages {
		s = append(s, p.title)
	}
	return s
}

// open shows the page called name, and reports whether there is one.
func (g *gallery) open(name string) bool {
	for i, p := range g.pages {
		if strings.EqualFold(p.title, name) {
			g.fill(i)
			g.nav.Select(i)
			return true
		}
	}
	return false
}
