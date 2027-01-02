package widget_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/window"
)

// MoveRows applies a reorderable list's OnMove to the slice behind it.
func ExampleMoveRows() {
	items := []string{"a", "b", "c", "d", "e"}
	// The user dragged rows 0 and 2 ("a" and "c") to before row 4 ("e").
	items = widget.MoveRows(items, []int{0, 2}, 4)
	fmt.Println(items)
	// Output: [b d a c e]
}

// Tags that flow onto as many lines as the width needs.
func ExampleFlex_WithWrap() {
	var tags []widget.Widget
	for _, t := range []string{"work", "ideas", "reading list", "travel", "recipes"} {
		tags = append(tags, widget.NewButton(t, nil))
	}
	_ = widget.Row(tags...).WithWrap(true).WithAlign(widget.AlignStart)
}

// A toolbar that moves the buttons that do not fit a narrow window
// into a "More" menu.
func ExampleToolbar_SetOverflow() {
	toolbar := widget.NewToolbar(
		widget.NewIconButton(icon.Bold, "Bold", func() {}),
		widget.NewIconButton(icon.Italic, "Italic", func() {}),
		widget.NewSeparator(),
		widget.NewIconButton(icon.Undo, "Undo", func() {}),
		widget.NewIconButton(icon.Redo, "Redo", func() {}),
	)
	toolbar.SetOverflow(true)
	_ = widget.Column(toolbar, widget.Grow(widget.NewTextArea(), 1)).WithGap(0)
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

// A window mirrored for a right-to-left language, with a phone number
// kept left to right.
func ExampleLocaleDirection() {
	ar, _ := locale.Parse("ar-EG")
	fmt.Println(widget.LocaleDirection(ar))

	var root *widget.Root // the window's root
	phone := widget.Row(widget.NewLabel("+20"), widget.NewLabel("2 1234 5678"))
	phone.SetDirection(widget.DirLTR)
	form := widget.Form("Name", widget.NewTextField(""), "Phone", phone)
	if root != nil {
		root.SetDirection(widget.LocaleDirection(ar))
		root.SetContent(form)
	}
	// Output: rtl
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

// A dialog whose buttons close it themselves: no variable declared
// before the buttons. Save keeps the dialog open while the name is
// empty; Cancel and Escape close it.
func ExampleDialog_AddButton() {
	var root *widget.Root // the window's root
	rename := func(name string) {}
	show := func() {
		field := widget.NewTextField("Name")
		d := widget.NewDialog("Rename", field)
		d.AddCancelButton("", nil)
		d.AddButton("Save", widget.ButtonPrimary, func() bool {
			if field.Text() == "" {
				return false // keep the dialog open
			}
			rename(field.Text())
			return true
		})
		root.ShowDialog(d)
		root.SetFocus(field)
	}
	_ = show
}

// A View menu's "Use the desktop's colours" item, and the light and
// dark items that turn it off and choose a scheme.
func ExampleRoot_SetFollowSystem() {
	var root *widget.Root // the window's root
	// Turning it on applies the desktop's look at once.
	followDesktop := func() { root.SetFollowSystem(true) }
	choose := func(s widget.Scheme) {
		root.SetFollowSystem(false) // or the desktop's next change undoes the choice
		root.SetTheme(root.Theme().WithScheme(s))
	}
	_, _ = followDesktop, choose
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

// A Markdown preview that writes ticked task boxes back to the source.
func ExampleNewMarkdownView() {
	src := "# Groceries\n\n- [ ] milk\n- [x] bread\n"
	view := widget.NewMarkdownView(src)
	view.OnEdit = func(newSrc string) {
		src = newSrc // save the note
	}
	view.OnLink = func(target any) { fmt.Println("open", target) }
	_ = widget.NewScrollView(view)
	fmt.Println(len(view.Blocks()), "blocks")
	// Output: 2 blocks
}

// DocView renders blocks from any markup, here built by hand.
func ExampleNewDocView() {
	d := widget.NewDocView(
		widget.Block{Kind: widget.BlockHeading, Level: 2, Spans: []widget.Span{widget.Plain("Status")}},
		widget.Block{Kind: widget.BlockParagraph, Spans: []widget.Span{widget.Plain("All "), widget.B("green"), widget.Plain(".")}},
		widget.Block{Kind: widget.BlockCode, Lang: "sh", Code: "go test ./...\n"},
	)
	d.Highlight = func(code, lang string) []widget.Span {
		return []widget.Span{{Text: code, Color: gfx.RGB(30, 130, 60)}}
	}
	d.Rebuild() // hooks that shape widgets apply on the next build
}

// Document tabs over one shared editor: the application keeps the
// documents and shows the selected one.
func ExampleNewTabBar() {
	docs := []string{"Shopping", "Plan"}
	tabs := widget.NewTabBar()
	for _, d := range docs {
		tabs.Add(d)
	}
	tabs.OnSelect = func(i int) { fmt.Println("show", docs[i]) }
	tabs.OnClose = func(i int) {
		docs = append(docs[:i], docs[i+1:]...)
		tabs.Remove(i)
	}
	tabs.SetModified(1, true) // unsaved changes in "Plan"
	tabs.OnClose(0)
	fmt.Println(tabs.Len(), tabs.Title(tabs.Selected()), tabs.Modified(tabs.Selected()))
	// Output: 1 Plan true
}

// The bands of an equalizer: upright sliders, as tall as the row.
func ExampleSlider_vertical() {
	var bands []widget.Widget
	for _, hz := range []string{"60 Hz", "1 kHz", "12 kHz"} {
		s := widget.NewSlider(-12, 12, 0, func(db float64) { fmt.Println(hz, db) })
		s.Axis = widget.Vertical
		s.Step = 1
		s.Label = hz
		bands = append(bands, widget.Column(s, widget.NewLabel(hz)))
		s.Grow = 1
	}
	row := widget.Row(bands...)
	fmt.Println(len(row.Children()), "bands")
	// Output: 3 bands
}

// A sign-in button in the middle of the window.
func ExampleCentered() {
	signIn := widget.NewButton("Sign in", nil)
	page := widget.Column(widget.NewHeading("Welcome"), widget.Centered(signIn))
	fmt.Println(len(page.Children()), signIn.AlignSelf == widget.AlignCenter)
	// Output: 2 true
}

// A saved mark that pulses twice: TweenRepeat plays the fade there and
// back. With RepeatForever it goes on until stop is called.
func ExampleRoot_TweenRepeat() {
	var root *widget.Root // the window's, as widget.NewRoot returns it
	pulse := func(mark *widget.Label) (stop func()) {
		return root.TweenRepeat(300*time.Millisecond, widget.EaseInOut,
			widget.Repeat{Times: 4, Reverse: true},
			func(t float64) {
				mark.Color = widget.Mix(gfx.RGB(128, 128, 128), gfx.RGB(0, 150, 0), t)
				mark.Invalidate()
			})
	}
	_ = pulse // called once the window is up
}

// A number shown on a progress bar and in a label, and typed into a
// text field. Bind takes any widget with a setter, and hands back the
// function to call when the user edits; no formatting is built in, so
// strconv or fmt say how the number reads.
func ExampleBind_number() {
	progress := widget.NewValue(0.25)

	bar := widget.NewProgressBar(0)
	widget.Bind(progress, bar.SetValue)

	percent := widget.NewLabel("")
	widget.Bind(progress, func(v float64) { percent.SetText(fmt.Sprintf("%.0f%%", v*100)) })

	field := widget.NewTextField("0 to 1")
	edited, _ := widget.Bind(progress, func(v float64) { field.SetText(strconv.FormatFloat(v, 'f', -1, 64)) })
	field.OnChange = func(s string) {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v >= 0 && v <= 1 {
			edited(v) // the others follow; the field keeps what was typed
		}
	}

	progress.Set(0.5)
	fmt.Println(percent.Text(), field.Text())
	field.OnChange("0.80") // as if typed
	fmt.Println(percent.Text(), progress.Get())
	// Output:
	// 50% 0.5
	// 80% 0.8
}

// Design tokens restyle every widget, in light and dark: a few seed
// colours and sizes become the whole palette and all metrics.
func ExampleTheme_WithTokens() {
	theme := widget.NewThemeFonts(widget.Light, nil, nil, nil) // NewTheme loads the system fonts
	brand := theme.WithTokens(widget.Tokens{
		Accent:   gfx.RGB(0, 150, 136), // teal
		Radius:   8,
		Density:  -1, // compact
		FontSize: 15,
	})
	fmt.Println(brand.Accent == gfx.RGB(0, 150, 136), brand.Radius, brand.ControlHeight, brand.TypeSize(widget.TypeTitle))

	// The tokens survive a scheme switch: the dark palette is restyled too.
	dark := brand.WithScheme(widget.Dark)
	fmt.Println(dark.Accent == brand.Accent, dark.Window == widget.DarkPalette.Window, dark.Radius)
	// Output:
	// true 8 26 19.5
	// true true 8
}

// The type scale sets the size and style of each kind of text; labels
// pick a role and follow it.
func ExampleTypeScale() {
	theme := *widget.NewThemeFonts(widget.Light, nil, nil, nil)
	theme.Type[widget.TypeTitle] = widget.TypeSpec{Scale: 1.6, Style: widget.Bold}
	title := widget.NewHeading("Settings") // Role TypeTitle
	note := widget.NewLabel("Changes apply at once")
	note.Role = widget.TypeCaption
	_, _ = title, note
	fmt.Println(theme.TypeSize(widget.TypeTitle), theme.TypeSize(widget.TypeCaption))
	// Output: 22.4 12
}

// Tokens load from (and save to) theme files: colours are CSS hex text,
// and a file lists only the tokens it changes.
func ExampleTokens_themeFile() {
	file := `{"accent": "#009688", "neutral": "#967046", "radius": 8, "density": -1}`
	var tk widget.Tokens
	if err := json.Unmarshal([]byte(file), &tk); err != nil {
		panic(err)
	}
	fmt.Println(tk.Accent, tk.Radius, tk.FontSize == 0)
	// Then: root.SetTheme(theme.WithTokens(tk))

	tk.Square = true
	out, _ := json.Marshal(tk)
	fmt.Println(string(out))
	// Output:
	// #009688 8 true
	// {"accent":"#009688","neutral":"#967046","radius":8,"square":true,"density":-1}
}

// Clamped brings token values from a theme file or a slider into range:
// sizes that can't be drawn mean "default", the rest are limited.
func ExampleTokens_Clamped() {
	tk := widget.Tokens{FontSize: 200, Radius: -3, Density: 5, TypeRatio: 0.8}.Clamped()
	fmt.Println(tk.FontSize, tk.Radius, tk.Density, tk.TypeRatio)
	// Output: 96 0 1 0
}

// A menu bar item's Shortcut binds the key: in a Root, a press that no
// focused widget and no Root.OnKey used runs the item. MenuBar.Shortcut
// is the same match, for menus shown some other way. "Primary" is
// Command on macOS and Control elsewhere; the menu shows "⇧⌘S" or
// "Ctrl+Shift+S".
func ExampleMenuBar_Shortcut() {
	bar := widget.NewMenuBar().AddMenu("File",
		&widget.MenuItem{Label: "Save", Shortcut: "Primary+S", Action: func() { fmt.Println("save") }},
		&widget.MenuItem{Label: "Save As…", Shortcut: "Primary+Shift+S", Action: func() { fmt.Println("save as") }},
	)
	bar.Shortcut(&widget.KeyEvent{Key: window.KeyS, Mods: window.ModPrimary | window.ModShift, Pressed: true})
	fmt.Println(bar.Shortcut(&widget.KeyEvent{Key: window.KeyQ, Mods: window.ModPrimary, Pressed: true}))
	// Output:
	// save as
	// false
}

// A plain-text editor: no soft wrap, a status line that follows the
// caret, and an Edit menu driven by the TextArea's methods.
func ExampleTextArea_SetWrap() {
	ed := widget.NewTextArea()
	ed.SetWrap(false)
	pos := widget.NewLabel("Ln 1, Col 1")
	ed.OnSelect = func(start, _ int) {
		line := strings.Count(ed.Text()[:start], "\n") + 1
		col := start - strings.LastIndexByte(ed.Text()[:start], '\n')
		pos.SetText(fmt.Sprintf("Ln %d, Col %d", line, col))
	}
	_ = widget.NewMenuBar().AddMenu("Edit",
		&widget.MenuItem{Label: "Undo", Shortcut: "Primary+Z", Action: ed.Undo},
		&widget.MenuItem{Label: "Select All", Shortcut: "Primary+A", Action: ed.SelectAll},
	)
	_ = widget.Column(widget.Grow(ed, 1), widget.NewStatusBar(pos))
}

// A find bar that highlights every match in the editor, on top of
// whatever styler (syntax colours) the editor already has.
func ExampleMatchStyler() {
	ed := widget.NewTextArea()
	ed.SetText("the cat sat on the mat")
	matches := &widget.MatchStyler{}
	ed.SetStyler(widget.CombineStylers(ed.Styler(), matches))
	find := widget.NewTextField("Find")
	find.OnChange = func(q string) {
		matches.Pattern = nil
		if q != "" {
			matches.Pattern = regexp.MustCompile("(?i)" + regexp.QuoteMeta(q))
		}
		ed.Restyle()
	}
	_ = widget.Column(find, widget.Grow(ed, 1))
}

// A code editor: edits go to its text buffer, which is also the cheap
// way to read a large text back (Pos, Line, WriteTo).
func ExampleNewCodeEditor() {
	code := widget.NewCodeEditor()
	code.UseTabs = true
	code.SetText("func main() {\n\tprintln(\"hi\")\n}\n")
	code.OnSelect = func(start, end int) {
		p := code.Buffer().Pos(end)
		fmt.Printf("Ln %d, Col %d\n", p.Line+1, p.Col+1)
	}
	code.Select(15, 15)
	fmt.Println(code.Buffer().LineCount(), string(code.Buffer().Line(1)))
	// Output:
	// Ln 2, Col 2
	// 4 	println("hi")
}

// A find bar steps through the matches of what the user typed with
// Find, wrapping at the end, and marks them all with a MatchStyler.
func ExampleCodeEditor_Find() {
	code := widget.NewCodeEditor()
	code.SetText("let x = 1\nlet y = x + 1\n")
	re := regexp.MustCompile(regexp.QuoteMeta("x"))
	code.SetStyler(&widget.MatchStyler{Pattern: re})
	next := func() {
		_, from := code.Selection()
		start, end, ok := code.Find(re, from, false)
		if !ok { // wrap around
			start, end, ok = code.Find(re, 0, false)
		}
		if ok {
			code.Select(start, end)
			fmt.Println("match at", code.Buffer().Pos(start))
		}
	}
	next()
	next()
	next()
	fmt.Println(code.ReplaceAll(re, "z"), "replaced:", strings.ReplaceAll(code.Text(), "\n", " | "))
	// Output:
	// match at {0 4}
	// match at {1 8}
	// match at {0 4}
	// 2 replaced: let z = 1 | let y = z + 1 |
}

// A banner above an editor saying the file changed on disk, with a
// Reload action that also closes it.
func ExampleNewBanner() {
	editor := widget.NewTextArea()
	b := widget.NewBanner(widget.BannerWarning, "This file changed on disk.")
	b.AddAction("Reload", func() {
		// read the file again, then:
		b.Close()
	}).Kind = widget.ButtonPrimary
	b.AddAction("Keep mine", b.Close)
	b.OnClose = func() { fmt.Println("closed") }
	_ = widget.Column(b, widget.Grow(editor, 1))

	b.Close() // as the close button, Escape or either action does
	fmt.Println(b.Hidden(), b.Kind())
	// Output:
	// closed
	// true warning
}

// A banner the user cannot close, shown while a state lasts and hidden
// by the app when it ends.
func ExampleBanner_SetClosable() {
	b := widget.NewBanner(widget.BannerInfo, "Merge in progress")
	b.SetClosable(false)
	b.AddAction("Abort merge", func() {})
	mergeDone := func() { b.SetHidden(true) }
	mergeDone()
	fmt.Println(b.Closable(), b.Hidden())
	// Output: false true
}

// A German app translates the strings radui shows: the editors' context
// menus, dialog buttons and accessibility names. Fields left empty stay
// English.
func ExampleRoot_SetStrings() {
	var root *widget.Root // the window's root
	// radui has no Catalan table: the app brings its own. Fields left
	// empty stay in the locale's table, here English.
	catalan := widget.Strings{
		Cancel: "Cancel·la", Close: "Tanca",
		Undo: "Desfés", Redo: "Refés", Cut: "Retalla",
		Copy: "Copia", Paste: "Enganxa", SelectAll: "Selecciona-ho tot",
	}
	if root != nil && root.Locale().Language == "ca" {
		root.SetStrings(catalan)
	}
	fmt.Println(root.Strings().Cancel) // a nil Root gives English
	// Output: Cancel
}

// radui's own table for a locale, as a Root with that Locale shows it.
// The count fields are MessageFormat patterns.
func ExampleStringsFor() {
	de, _ := locale.Parse("de-AT")
	s := widget.StringsFor(de)
	fmt.Println(s.Undo, "/", s.SelectAll)
	fmt.Println(s.FindPosition)
	// Output:
	// Rückgängig / Alles auswählen
	// {current, number} von {total, number}{more}
}

// An app that keeps its translations in an intl/message catalog fills
// the table from it, so radui's text comes from the same files.
func ExampleStrings_catalog() {
	cat, err := message.NewCatalog("en")
	if err == nil {
		err = cat.Add("de", map[string]string{"cancel": "Abbrechen", "undo": "Rückgängig"})
	}
	if err != nil {
		panic(err)
	}
	p := cat.Printer("de")
	s := widget.Strings{Cancel: p.T("cancel", nil), Undo: p.T("undo", nil)}
	fmt.Println(s.Cancel, s.Undo)
	// Output: Abbrechen Rückgängig
}

// A list of notes the user renames in place, with F2, a slow second
// click, or a Rename menu item that calls BeginEdit. Typing a note's
// first letters selects it (type-ahead needs no setup).
func ExampleList_BeginEdit() {
	notes := []string{"Groceries", "Ideas", "Recipes"}
	list := widget.NewList(len(notes), func(i int) string { return notes[i] })
	list.OnRename = func(i int, name string) {
		if strings.TrimSpace(name) == "" {
			return // reject: the row keeps its old name
		}
		notes[i] = name
		list.Refresh()
	}
	list.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Rename", Action: func() { list.BeginEdit(list.SelectedIndex()) }}}
	}
}
