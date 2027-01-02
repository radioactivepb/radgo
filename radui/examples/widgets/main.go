// Command widgets packs radui's widgets into tabs, for trying them by
// hand. examples/gallery shows each one with its code.
//
// Flags:
//
//	-dir rtl     lay the gallery out right to left (mirrored), as for Arabic or Hebrew
//	-dir locale  right to left when the locale (LANG, LC_ALL) is written right to left
//	-gpu         draw with the graphics card, where that works
//
// View > Right to left switches the direction while it runs.
package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	dir := flag.String("dir", "ltr", "layout direction: ltr, rtl, or locale (right to left for an Arabic, Hebrew, Persian or Urdu locale)")
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	flag.Parse()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(nil)
	}
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "radui-go widgets", AppID: "win.radon.radui.widgets", Width: 820, Height: 600, MinWidth: 480, MinHeight: 360, Renderer: card})
	if err != nil {
		log.Fatal(err)
	}
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Fatal(err)
	}
	root := widget.NewRoot(w, th)
	switch *dir {
	case "rtl":
		root.SetDirection(widget.DirRTL)
	case "locale":
		// What a translated app does: mirror for a right-to-left locale.
		root.SetDirection(widget.LocaleDirection(root.Locale()))
	case "ltr":
	default:
		log.Fatalf("-dir %q: want ltr, rtl or locale", *dir)
	}
	root.SetContent(build(root, th))
	// widget.Run(app, root) would do; naming the app for screen readers
	// takes an Access of our own, passed to RunWith.
	acc := widget.StartAccess(context.Background(), app, &widget.AccessOptions{AppName: "radui-go widgets"})
	err = widget.RunWith(context.Background(), app, &widget.RunOptions{Access: acc}, root)
	acc.Close()
	if err != nil {
		log.Fatal(err)
	}
}

// build makes the gallery. It is separate from main so the test can
// render it offscreen.
func build(root *widget.Root, light *widget.Theme) widget.Widget {
	lk := &look{root: root, base: light, scheme: light.Scheme}
	status := widget.NewStatusBar(widget.NewLabel("radui-go"))
	status.SetText("Ready")
	say := func(s string) { status.SetText(s) }

	darkMode := false
	rtl := root.Direction() == widget.DirRTL
	bar := widget.NewMenuBar().
		AddMenu("File",
			&widget.MenuItem{Label: "New", Shortcut: "Primary+N", Action: func() { say("New") }},
			&widget.MenuItem{Label: "Open…", Shortcut: "Primary+O", Action: func() {
				root.ShowFileDialog(window.FileDialog{
					Mode: window.OpenFiles, Title: "Open",
					Filters: []window.FileFilter{
						{Name: "Text", Patterns: []string{"*.txt", "*.md"}, MIMEs: []string{"text/plain"}},
						{Name: "All files", Patterns: []string{"*"}},
					},
				}, func(e window.FileDialogEvent) {
					if e.Err != nil {
						say(e.Err.Error())
						return
					}
					say(fmt.Sprint("Open: ", e.Paths))
				})
			}},
			&widget.MenuItem{Label: "Save As…", Shortcut: "Primary+Shift+S", Action: func() {
				root.ShowFileDialog(window.FileDialog{Mode: window.SaveFile, Name: "untitled.txt"}, func(e window.FileDialogEvent) {
					if e.Err != nil {
						say(e.Err.Error())
						return
					}
					say("Save to " + e.Paths[0])
				})
			}},
			&widget.MenuItem{Label: "Recent", Submenu: []*widget.MenuItem{
				{Label: "notes.txt", Action: func() { say("notes.txt") }},
				{Label: "plan.md", Action: func() { say("plan.md") }},
			}},
			widget.Sep(),
			&widget.MenuItem{Label: "Quit", Shortcut: "Primary+Q", Action: func() {
				if w, ok := root.Host().(*window.Window); ok {
					w.Close()
				}
			}},
		).
		AddMenu("View",
			&widget.MenuItem{Label: "Dark mode", Checked: &darkMode, Action: func() {
				root.FollowSystem = false // chosen by hand from now on
				lk.scheme = widget.Light
				if root.Theme().Scheme != widget.Dark {
					lk.scheme = widget.Dark
				}
				lk.apply()
			}},
			&widget.MenuItem{Label: "Right to left", Checked: &rtl, Action: func() {
				rtl = !rtl
				if rtl {
					root.SetDirection(widget.DirRTL)
					say("Right to left: rows, forms, tabs, menus and scroll bars are mirrored")
				} else {
					root.SetDirection(widget.DirLTR)
					say("Left to right")
				}
			}},
		).
		AddMenu("Help",
			&widget.MenuItem{Label: "About", Action: func() {
				root.Alert("About", "radui-go: a pure-Go UI toolkit with no cgo and no dependencies outside the standard library and radlib-go.", nil)
			}},
		)

	// Toolbar under the menus: icon buttons, a search field and a
	// spacer pushing the last buttons to the right.
	search := widget.NewSearchField("Search", func(q string) { say("Search: " + q) })
	toolbar := widget.NewToolbar(
		widget.NewIconButton(icon.NewFile, "New", func() { say("New") }),
		widget.NewIconButton(icon.Folder, "Open", func() { say("Open") }),
		widget.NewIconButton(icon.Download, "Save", func() {
			root.ShowToast(widget.Toast{Text: "Saved", Icon: icon.Check})
		}),
		widget.NewSeparator(),
		widget.NewIconButton(icon.Undo, "Undo", func() { say("Undo") }),
		widget.NewIconButton(icon.Redo, "Redo", func() { say("Redo") }),
		widget.NewSeparator(),
		widget.NewIconButton(icon.Bold, "Bold", func() { say("Bold") }),
		widget.NewIconButton(icon.Italic, "Italic", func() { say("Italic") }),
		widget.NewIconButton(icon.Link, "Link", func() { say("Link") }),
		widget.NewSpacer(),
		search,
		widget.NewIconButton(icon.Delete, "Delete", func() {
			root.ShowToast(widget.Toast{Text: "Item deleted", Action: "Undo", OnAction: func() { say("Undone") }})
		}),
		widget.NewIconButton(icon.Settings, "Settings", func() { say("Settings") }),
	)

	// Controls page.
	slider := widget.NewSlider(0, 100, 40, nil)
	progress := widget.NewProgressBar(0.4)
	progress.AlignSelf = widget.AlignStretch
	sliderVal := widget.NewLabel("40")
	slider.OnChange = func(v float64) {
		sliderVal.SetText(strconv.Itoa(int(v)))
		progress.SetValue(v / 100)
	}
	group := widget.NewRadioGroup(func(i int) { say(fmt.Sprintf("Radio %d", i+1)) })
	group.Select(0)
	controls := widget.Column(
		widget.NewHeading("Buttons"),
		// The row's own tooltip shows between its buttons; Flat has another.
		widget.WithTooltip(widget.Row(
			widget.NewButton("Normal", func() { say("Normal clicked") }),
			widget.NewPrimaryButton("Primary", func() { say("Primary clicked") }),
			widget.WithTooltip(&widget.Button{Kind: widget.ButtonFlat, OnClick: func() { say("Flat clicked") }}, "A flat button"),
			disabled(widget.NewButton("Disabled", nil)),
			greenButton(say),
			widget.NewButton("Confirm…", func() {
				root.Confirm("Delete file?", "This cannot be undone.", "Delete", "", func(ok bool) { say(fmt.Sprint("Confirmed: ", ok)) })
			}),
		).WithAlign(widget.AlignCenter), "The button row"),
		widget.NewSeparator(),
		widget.NewHeading("Toggles"),
		widget.Row(
			widget.NewCheckbox("Check me", func(v bool) { say(fmt.Sprint("Checkbox: ", v)) }),
			widget.NewSwitch("Wi-Fi", func(v bool) { say(fmt.Sprint("Switch: ", v)) }),
			group.NewRadio("One"), group.NewRadio("Two"), group.NewRadio("Three"),
		).WithAlign(widget.AlignCenter),
		widget.NewSeparator(),
		widget.NewHeading("Values"),
		widget.Row(widget.Grow(slider, 1), sliderVal).WithAlign(widget.AlignCenter),
		progress,
		widget.Row(widget.NewLabel("Size:"), widget.NewDropdown([]string{"Small", "Medium", "Large"}, 1, func(i int) { say(fmt.Sprint("Dropdown: ", i)) })).WithAlign(widget.AlignCenter),
		widget.NewSeparator(),
		widget.NewHeading("Pickers"),
		widget.Row(widget.NewLabel("Due:"), widget.NewDatePicker(time.Now(), func(d time.Time) {
			say("Date: " + d.Format(time.DateOnly))
		}), widget.NewLabel("Colour:"), colorButton(say)).WithAlign(widget.AlignCenter),
		widget.Row(widget.NewLabel("At:"), widget.NewTimePicker(time.Now(), func(t time.Time) {
			say("Time: " + t.Format(time.TimeOnly))
		}), widget.NewLabel("Fruit:"), widget.NewComboBox([]string{"Apple", "Apricot", "Banana", "Blueberry", "Cherry", "Grape", "Mango"}, func(s string) {
			say("Combo box: " + s)
		})).WithAlign(widget.AlignCenter),
		widget.NewSeparator(),
		moreSection(say),
		widget.NewSeparator(),
		dndSection(say),
	).WithPadding(widget.Pad(16)).WithAlign(widget.AlignStart)
	setFlat(controls)

	// Text page.
	name := widget.NewTextField("Your name")
	name.OnSubmit = func(s string) { say("Hello, " + s) }
	pw := widget.NewPasswordField("Password")
	area := widget.NewTextArea()
	area.SetText("Type here. This area wraps long lines, scrolls, and supports selection with the mouse and keyboard, undo and redo, and the clipboard.\n\nשלום עולם — bidirectional text works too.")
	rich := widget.NewRichText(
		widget.Plain("Rich text mixes "), widget.B("bold"), widget.Plain(", "), widget.I("italic"),
		widget.Plain(", "), widget.Code("code"), widget.Plain(", "), widget.Span{Text: "sizes", Scale: 1.4},
		widget.Plain(", "), widget.Span{Text: "colours", Color: gfx.RGB(200, 60, 120)},
		widget.Plain(" and "), widget.Link("links", "https://example.com"),
		widget.Plain(", and pictures "), widget.Span{Text: "a green swatch", Image: &widget.InlineImage{Image: swatch("green")}},
		widget.Plain(" that flow with the words, in one wrapped paragraph. Select it and press Ctrl+C."))
	rich.Selectable = true
	rich.SetFocusable(true)
	rich.OnLink = func(target any) { say(fmt.Sprint("Link: ", target)) }
	textPage := widget.Column(
		widget.NewHeading("Text input"),
		widget.Row(widget.Grow(name, 1), widget.Grow(pw, 1)),
		widget.Grow(area, 1),
		rich,
	).WithPadding(widget.Pad(16))

	// Lists page.
	list := widget.NewList(100000, func(i int) string { return fmt.Sprintf("Row %d", i+1) })
	list.Multi = true
	list.OnSelect = func() { say(fmt.Sprintf("%d rows selected", len(list.Selected()))) }
	type node struct {
		name string
		kids []*node
	}
	mk := func(name string, kids ...*node) *node { return &node{name, kids} }
	tree := widget.NewTree([]*node{
		mk("src", mk("main.go"), mk("widget", mk("button.go"), mk("list.go"), mk("tree.go"))),
		mk("docs", mk("README.md"), mk("PLAN.md")),
		mk("go.mod"),
	}, func(n *node) []*node { return n.kids }, func(n *node) string { return n.name })
	// A short list the user can reorder by dragging or Alt+Up/Down.
	tasks := []string{"Write the plan", "Build the widgets", "Make the app", "Review", "Ship"}
	reorder := widget.NewList(len(tasks), func(i int) string { return fmt.Sprintf("%d. %s", i+1, tasks[i]) })
	reorder.Reorderable = true
	reorder.Multi = true
	reorder.OnMove = func(rows []int, to int) {
		widget.MoveRows(tasks, rows, to)
		say("Order: " + strings.Join(tasks, ", "))
	}
	listsPage := widget.Row(widget.Grow(list, 1), widget.Grow(tree, 1), widget.Grow(reorder, 1)).WithPadding(widget.Pad(16))

	// Data page: a sortable table beside a form, in a split view.
	type file struct {
		name string
		size int
		kind string
	}
	files := []file{}
	kinds := []string{"text", "image", "code", "archive"}
	for i := 0; i < 500; i++ {
		files = append(files, file{fmt.Sprintf("file-%03d.%s", i, []string{"txt", "png", "go", "zip"}[i%4]), (i*7919)%100000 + 1, kinds[i%4]})
	}
	table := widget.NewTable([]widget.TableColumn{
		{Title: "Name"},
		{Title: "Size", Width: 90, Align: text.AlignRight},
		{Title: "Kind", Width: 90},
	}, len(files), func(r, c int) string {
		f := files[r]
		return []string{f.name, fmt.Sprint(f.size), f.kind}[c]
	})
	table.OnSort = func(col int, asc bool) {
		// The table selects by row number: note the selected files, to
		// select them where the sort puts them.
		var picked []string
		for _, i := range table.List().Selected() {
			picked = append(picked, files[i].name)
		}
		sort.SliceStable(files, func(i, j int) bool {
			a, b := files[i], files[j]
			var c int
			switch col {
			case 0:
				c = strings.Compare(a.name, b.name)
			case 1:
				c = cmp.Compare(a.size, b.size)
			default:
				c = strings.Compare(a.kind, b.kind)
			}
			if !asc {
				c = -c
			}
			return c < 0
		})
		table.Refresh()
		var rows []int
		for i, f := range files {
			if slices.Contains(picked, f.name) {
				rows = append(rows, i)
			}
		}
		table.List().SetSelected(rows)
	}
	// Double-click a name (or press Enter or F2) to rename it in place;
	// Tab moves to the next editable cell. Size and Kind are read-only.
	table.Columns[1].ReadOnly, table.Columns[2].ReadOnly = true, true
	table.OnEdit = func(r, c int, s string) bool {
		if strings.TrimSpace(s) == "" {
			return false // a file needs a name
		}
		files[r].name = s
		say("Renamed to " + s)
		return true
	}
	// Kind is drawn as a badge; right-click the header to hide columns.
	table.PaintCell = func(p *widget.Painter, c widget.TableCell) bool {
		if c.Col != 2 {
			return false
		}
		c.PaintBadge(p, []widget.BadgeKind{widget.BadgeNeutral, widget.BadgeAccent, widget.BadgeSuccess, widget.BadgeWarning}[slices.Index(kinds, files[c.Row].kind)])
		return true
	}
	table.Columns[0].NoHide = true
	table.ColumnMenu = true
	table.List().OnSelect = func() {
		if i := table.List().SelectedIndex(); i >= 0 {
			say("Selected " + files[i].name)
		}
	}
	busy := widget.NewSpinner()
	busy.SetRunning(false)
	form := widget.Form(
		"Copies", widget.NewSpinBox(1, 99, 1, 1, func(v float64) { say(fmt.Sprint("Copies: ", v)) }),
		"Scale", func() widget.Widget {
			s := widget.NewSpinBox(10, 400, 100, 5, nil)
			s.Decimals = 0
			return s
		}(),
		"Working", widget.NewSwitch("", func(on bool) { busy.SetRunning(on) }),
		"", busy,
	)
	dataPage := widget.Padded(widget.Pad(16), widget.NewSplitView(widget.Horizontal, table,
		widget.Column(widget.NewHeading("Options"), form).WithPadding(widget.Pad(12))))

	more, moreTheme := morePage(root, say)
	code, codeTheme := codePage(say)
	tabs := widget.NewTabs().
		AddTab("Controls", widget.NewScrollView(controls)).
		AddTab("Text", textPage).
		AddTab("Lists", listsPage).
		AddTab("Data", dataPage).
		AddTab("Markdown", markdownPage(say)).
		AddTab("Code", code).
		AddTab("More", more).
		AddTab("Clipboard", clipboardPage(root, say)).
		AddTab("Emoji", emojiPage(say)).
		AddTab("SEA text", seaPage()).
		AddTab("Theme", themePage(lk, say))
	root.OnThemeChange = func(t *widget.Theme) {
		lk.scheme = t.Scheme
		darkMode = t.Scheme == widget.Dark
		for _, f := range lk.onChange {
			f()
		}
		moreTheme(t)
		codeTheme(t)
	}

	content := widget.Column(
		bar,
		toolbar,
		widget.Grow(tabs, 1),
		status,
	).WithGap(0)
	content.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Context menu item", Action: func() { say("Context menu") }}}
	}
	return content
}

// markdownPage is a live Markdown editor: source on the left, preview
// on the right.
func markdownPage(say func(string)) widget.Widget {
	const src = "# Markdown\n\nType on the left; the preview follows. **Bold**, *italic*, `code`, [links](https://example.com) and inline pictures ![a red swatch](swatch:red) ![a blue swatch](swatch:blue).\n\n- [x] Task lists\n- [ ] Tick a box: the source changes\n\n> Quotes\n\n| Table | Right |\n|-------|------:|\n| a     |     1 |\n\n```go\nfunc main() {}\n```\n"
	edit := widget.NewTextArea()
	edit.SetText(src)
	view := widget.NewMarkdownView("")
	// Pictures come from the app, never the network: this one draws
	// swatch:<colour> addresses and leaves the rest as alternative text.
	view.LoadImage = func(src any) image.Image {
		if s, ok := src.(string); ok && strings.HasPrefix(s, "swatch:") {
			return swatch(strings.TrimPrefix(s, "swatch:"))
		}
		return nil
	}
	view.SetMarkdown(src)
	view.OnLink = func(target any) { say(fmt.Sprint("Link: ", target)) }
	view.OnReplace = func(start, end int, s string) { edit.Replace(start, end, s) }
	edit.OnChange = func(s string) {
		if s != view.Markdown() {
			view.SetMarkdown(s)
		}
	}
	return widget.Padded(widget.Pad(16), widget.NewSplitView(widget.Horizontal, edit,
		widget.NewScrollView(widget.Padded(widget.PadXY(16, 4), view))))
}

// swatch returns a 14×14 picture of a named colour (red, green or
// blue; grey otherwise) with a darker border.
func swatch(name string) image.Image {
	c := map[string]color.RGBA{"red": {220, 50, 47, 255}, "green": {60, 170, 80, 255}, "blue": {40, 110, 220, 255}}[name]
	if c.A == 0 {
		c = color.RGBA{128, 128, 128, 255}
	}
	m := image.NewRGBA(image.Rect(0, 0, 14, 14))
	for y := range 14 {
		for x := range 14 {
			p := c
			if x == 0 || y == 0 || x == 13 || y == 13 {
				p = color.RGBA{c.R / 2, c.G / 2, c.B / 2, 255}
			}
			m.SetRGBA(x, y, p)
		}
	}
	return m
}

// moreSection is an expander holding toast examples and the icon set.
func moreSection(say func(string)) *widget.Expander {
	var icons []widget.Widget
	for _, n := range icon.Names() {
		ic, _ := icon.Lookup(n)
		v := widget.NewIconView(ic, 20)
		v.Tooltip, v.Label = n, n
		icons = append(icons, v)
	}
	grid := widget.NewGrid(15, icons...)
	toast := widget.Row(
		widget.NewButton("Toast", func() {}),
		widget.NewButton("Toast with action", func() {}),
		widget.NewButton("Warning toast", func() {}),
	)
	kids := toast.Children()
	kids[0].(*widget.Button).OnClick = func() {
		kids[0].WidgetBase().ShowToast(widget.Toast{Text: "Copied to the clipboard", Icon: icon.Copy})
	}
	kids[1].(*widget.Button).OnClick = func() {
		kids[1].WidgetBase().ShowToast(widget.Toast{Text: "Note moved to the bin", Icon: icon.Delete,
			Action: "Undo", OnAction: func() { say("Undo") }})
	}
	kids[2].(*widget.Button).OnClick = func() {
		kids[2].WidgetBase().ShowToast(widget.Toast{Text: "Disk almost full: 2 GB left",
			Icon: icon.Warning, IconColor: gfx.RGB(240, 180, 40), Duration: -1})
	}
	x := widget.NewExpander("More: toasts and icons", widget.Column(toast, grid).WithPadding(widget.Insets{Top: 6, Left: 24}))
	x.SetTrailing(widget.NewLabel(fmt.Sprint(len(icons), " icons")))
	return x
}

func disabled(b *widget.Button) *widget.Button { b.SetDisabled(true); return b }

// colorButton opens a colour picker with a few swatches.
func colorButton(say func(string)) *widget.ColorButton {
	b := widget.NewColorButton(gfx.RGB(38, 112, 222), func(c gfx.Color) {
		say(fmt.Sprintf("Colour: #%02x%02x%02x%02x", c.R, c.G, c.B, c.A))
	})
	b.Picker().SetSwatches([]gfx.Color{
		gfx.RGB(204, 46, 46), gfx.RGB(230, 140, 30), gfx.RGB(240, 200, 40), gfx.RGB(60, 170, 80),
		gfx.RGB(38, 112, 222), gfx.RGB(130, 80, 200), gfx.RGB(40, 40, 40), gfx.RGBA(255, 255, 255, 0),
	})
	return b
}

// greenButton shows a per-widget theme: a primary button with its own
// accent, which still follows light and dark switches.
func greenButton(say func(string)) *widget.Button {
	b := widget.NewPrimaryButton("Themed", func() { say("Themed clicked") })
	b.SetThemeFunc(func(t *widget.Theme) *widget.Theme { return t.WithAccent(gfx.RGB(30, 150, 80)) })
	return b
}

// setFlat gives the flat button in the gallery its label (the struct
// literal above leaves it empty).
func setFlat(w widget.Widget) {
	widget.Walk(w, func(x widget.Widget) bool {
		if b, ok := x.(*widget.Button); ok && b.Kind == widget.ButtonFlat && b.Text() == "" && b.Icon == nil {
			b.SetText("Flat")
			b.SetFocusable(true)
		}
		return true
	})
}
