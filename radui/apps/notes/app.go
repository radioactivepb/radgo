package main

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"runtime"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/window"
)

// App is the notes window: a sidebar with search and the notes tree,
// an editor and a live preview, a toolbar and a status bar.
type App struct {
	// closeWindow closes the window when Command-W finds no tab to close
	// (macOS, where HandleCloseKey hands the key to the app). Tests stub it.
	closeWindow func()
	// noTabCloses makes Command-W with no tab open close the window, as
	// Mac apps do; set on macOS.
	noTabCloses bool

	root    *widget.Root
	store   *Store
	index   *Index
	tree    *Tree
	set     Settings
	setPath string // "" in tests: settings are not saved

	content     *widget.Flex
	sidebarTree *widget.Tree[string]
	results     *widget.List
	hits        []Hit
	search      *widget.SearchField
	sidebarBox  *widget.Flex
	body        *widget.SplitView // sidebar | main
	mainArea    *widget.Flex      // holds the tabs and the editor, preview or both
	tabs        *widget.TabBar
	tabPaths    []string          // the note of each tab
	carets      map[string][2]int // selection in notes open in tabs
	editor      *widget.TextArea
	preview     *widget.MarkdownView
	previewView *widget.ScrollView
	status      *widget.StatusBar
	counts      *widget.Label
	noteTitle   *widget.Label

	cur       string    // the open note, "" for none
	saved     string    // its text as last read or written
	conflict  *conflict // the open note's, while it waits for an answer
	mods      map[string]time.Time
	saveTimer func()
	prevTimer func()
	scanTimer func()
	saveErr   error

	setTimer   func()
	images     map[string]cachedImage
	syntax     *highlighting // nil if the grammars did not load
	spell      *spelling     // nil without a dictionary
	styled     styling       // the editor styling applied
	lookAccent gfx.Color     // the accent of the [look] settings last applied

	darkMenu, monoMenu, sidebarMenu, syncMenu, hlMenu, spellMenu bool
	syncing                                                      bool      // applying a scroll sync
	lastEdit                                                     time.Time // the last keystroke

	// Desktop hooks, set by main (nil in tests).
	openURL  func(url string)         // show a web link in the browser
	onFolder func(dir string)         // the notes folder changed
	notify   func(title, body string) // a desktop notification
	closing  func()                   // the window is about to close (#326)
}

// newApp builds the window's widgets over store. setPath, if not
// empty, is where settings are saved.
func newApp(root *widget.Root, store *Store, set Settings, setPath string) *App {
	a := &App{root: root, store: store, index: NewIndex(), set: set, setPath: setPath,
		mods: map[string]time.Time{}, carets: map[string][2]int{}, noTabCloses: runtime.GOOS == "darwin"}
	a.closeWindow = a.quit
	if h, err := loadHighlighting(); err == nil {
		a.syntax = h
	}
	a.build()
	root.OnThemeChange = a.applyStyling
	a.rescan()
	a.applySettings()
	for _, rel := range a.set.Tabs {
		if a.index.Has(rel) && a.tabIndex(rel) < 0 {
			a.tabPaths = append(a.tabPaths, rel)
			a.tabs.Add(Title(rel))
		}
	}
	a.tabs.SetHidden(len(a.tabPaths) == 0)
	if a.set.LastNote != "" && a.index.Has(a.set.LastNote) {
		a.open(a.set.LastNote)
	} else if len(a.tree.Notes) > 0 {
		a.open(a.tree.Notes[0])
	} else {
		a.showEmpty()
	}
	return a
}

func (a *App) build() {
	// Sidebar: search, then the tree or the search results.
	a.search = widget.NewSearchField("Search notes", a.runSearch)
	a.search.Delay = 150 * time.Millisecond
	a.search.OnSubmit = func(string) {
		if len(a.hits) > 0 {
			a.open(a.hits[0].Path)
			a.editor.Focus()
		}
	}
	a.sidebarTree = widget.NewTree[string](nil,
		func(n string) []string { return a.tree.Children[n] },
		func(n string) string {
			if a.tree.Dirs[n] {
				return path.Base(n)
			}
			return Title(n)
		})
	a.sidebarTree.HasChildren = func(n string) bool { return a.tree.Dirs[n] }
	a.sidebarTree.Icon = func(n string) widget.Icon {
		if a.tree.Dirs[n] {
			return icon.Folder
		}
		return icon.FileText
	}
	a.sidebarTree.OnSelect = func() {
		if sel := a.sidebarTree.SelectedNodes(); len(sel) == 1 && !a.tree.Dirs[sel[0]] && sel[0] != a.cur {
			a.open(sel[0])
		}
	}
	a.sidebarTree.ContextMenu = a.treeMenu
	a.sidebarTree.SetLabel("Notes")

	a.results = widget.NewList(0, func(i int) string { return a.hits[i].Title })
	a.results.RowHeight = 48
	a.results.PaintRow = a.paintHit
	a.results.OnSelect = func() {
		if i := a.results.SelectedIndex(); i >= 0 && i < len(a.hits) {
			a.open(a.hits[i].Path)
		}
	}
	a.results.Label = "Search results"
	a.results.SetHidden(true)

	searchBox := widget.Padded(widget.Insets{Top: 8, Right: 8, Bottom: 6, Left: 8}, a.search)
	a.sidebarBox = widget.Column(searchBox, widget.Grow(a.sidebarTree, 1), widget.Grow(a.results, 1)).WithGap(0)

	// Editor and preview.
	a.editor = widget.NewTextArea()
	a.editor.Placeholder = "Write in Markdown…"
	a.editor.Label = "Note"
	a.editor.OnChange = a.edited
	a.preview = widget.NewMarkdownView("")
	a.preview.OnLink = a.followLink
	a.preview.OnReplace = a.previewReplaced
	a.preview.LoadImage = a.loadImage
	a.previewView = widget.NewScrollView(widget.Padded(widget.PadXY(24, 16), a.preview))
	a.editor.OnScroll = func(gfx.Point) { a.syncPreview() }
	a.previewView.OnScroll = func(gfx.Point) { a.syncEditor() }
	a.mainArea = widget.Column().WithGap(0)
	a.tabs = widget.NewTabBar()
	a.tabs.SetLabel("Open notes")
	a.tabs.OnSelect = func(i int) { a.open(a.tabPaths[i]) }
	a.tabs.OnClose = a.closeTab

	a.body = widget.NewSplitView(widget.Horizontal, a.sidebarBox, a.mainArea)
	a.body.MinFirst, a.body.MinSecond = 160, 320
	a.body.OnChange = func(r float64) { a.set.SidebarRatio = r; a.saveSettingsSoon() }

	a.noteTitle = widget.NewLabel("")
	a.noteTitle.Style = widget.Bold
	a.noteTitle.Shrink = 1
	toolbar := widget.NewToolbar(
		widget.NewIconButton(icon.Sidebar, "Show or hide the sidebar (Ctrl+\\)", a.toggleSidebar),
		widget.NewIconButton(icon.NewFile, "New note (Ctrl+N)", func() { a.newNote() }),
		widget.NewIconButton(icon.Folder, "New folder (Ctrl+Shift+N)", a.newFolder),
		widget.NewSeparator(),
		widget.NewIconButton(icon.Bold, "Bold (Ctrl+B)", func() { a.wrap("**", "**", "bold") }),
		widget.NewIconButton(icon.Italic, "Italic (Ctrl+I)", func() { a.wrap("*", "*", "italic") }),
		widget.NewIconButton(icon.Heading, "Heading", func() { a.linePrefix("# ") }),
		widget.NewIconButton(icon.List, "List", func() { a.linePrefix("- ") }),
		widget.NewIconButton(icon.Check, "Task", func() { a.linePrefix("- [ ] ") }),
		widget.NewIconButton(icon.Code, "Code", func() { a.wrap("`", "`", "code") }),
		widget.NewIconButton(icon.Link, "Link (Ctrl+K)", a.link),
		widget.NewSeparator(),
		widget.Padded(widget.PadXY(8, 0), a.noteTitle),
		widget.NewSpacer(),
		widget.NewIconButton(icon.Edit, "Editor only", func() { a.setView("editor") }),
		widget.NewIconButton(icon.Copy, "Editor and preview", func() { a.setView("split") }),
		widget.NewIconButton(icon.Eye, "Preview only", func() { a.setView("preview") }),
		widget.NewSeparator(),
		widget.NewIconButton(icon.Delete, "Move the note to the bin", a.deleteCurrent),
	)

	a.counts = widget.NewLabel("")
	a.counts.Muted = true
	a.status = widget.NewStatusBar(a.counts)

	a.content = widget.Column(a.menuBar(), toolbar, widget.Grow(a.body, 1), a.status).WithGap(0)
	a.root.SetContent(a.content)
	a.root.OnKey = a.key
	a.root.OnClose = a.mayClose
}

func (a *App) menuBar() *widget.MenuBar {
	return widget.NewMenuBar().
		AddMenu("File",
			&widget.MenuItem{Label: "New Note", Shortcut: "Primary+N", Icon: icon.NewFile, Action: func() { a.newNote() }},
			&widget.MenuItem{Label: "New Folder", Shortcut: "Primary+Shift+N", Icon: icon.Folder, Action: a.newFolder},
			widget.Sep(),
			&widget.MenuItem{Label: "Rename…", Shortcut: "F2", Action: a.renameSelected},
			&widget.MenuItem{Label: "Move to Bin", Icon: icon.Delete, Action: a.deleteCurrent},
			widget.Sep(),
			&widget.MenuItem{Label: "Choose Notes Folder…", Action: a.chooseFolder},
			&widget.MenuItem{Label: "Save", Shortcut: "Primary+S", Icon: icon.Download, Action: a.flush},
			&widget.MenuItem{Label: "Export as PDF…", Shortcut: "Primary+Shift+E", Icon: icon.Upload, Action: a.chooseExport},
			&widget.MenuItem{Label: "Close Tab", Shortcut: "Primary+W", Icon: icon.Close, Action: func() { a.closeTab(a.tabs.Selected()) }},
			widget.Sep(),
			&widget.MenuItem{Label: "Quit", Shortcut: "Primary+Q", Action: a.quit},
		).
		AddMenu("Format",
			&widget.MenuItem{Label: "Bold", Shortcut: "Primary+B", Icon: icon.Bold, Action: func() { a.wrap("**", "**", "bold") }},
			&widget.MenuItem{Label: "Italic", Shortcut: "Primary+I", Icon: icon.Italic, Action: func() { a.wrap("*", "*", "italic") }},
			&widget.MenuItem{Label: "Code", Icon: icon.Code, Action: func() { a.wrap("`", "`", "code") }},
			&widget.MenuItem{Label: "Link", Shortcut: "Primary+K", Icon: icon.Link, Action: a.link},
			widget.Sep(),
			&widget.MenuItem{Label: "Heading", Icon: icon.Heading, Action: func() { a.linePrefix("# ") }},
			&widget.MenuItem{Label: "Bulleted List", Icon: icon.List, Action: func() { a.linePrefix("- ") }},
			&widget.MenuItem{Label: "Task", Icon: icon.Check, Action: func() { a.linePrefix("- [ ] ") }},
			&widget.MenuItem{Label: "Quote", Action: func() { a.linePrefix("> ") }},
		).
		AddMenu("View",
			&widget.MenuItem{Label: "Sidebar", Shortcut: "Primary+\\", Checked: &a.sidebarMenu, Action: a.toggleSidebar},
			&widget.MenuItem{Label: "Editor Only", Action: func() { a.setView("editor") }},
			&widget.MenuItem{Label: "Editor and Preview", Shortcut: "Primary+E", Action: func() { a.setView("split") }},
			&widget.MenuItem{Label: "Preview Only", Action: func() { a.setView("preview") }},
			widget.Sep(),
			&widget.MenuItem{Label: "Next Tab", Shortcut: "Ctrl+Tab", Action: func() { a.cycleTab(1) }},
			&widget.MenuItem{Label: "Previous Tab", Shortcut: "Ctrl+Shift+Tab", Action: func() { a.cycleTab(-1) }},
			widget.Sep(),
			&widget.MenuItem{Label: "Syntax Highlighting", Checked: &a.hlMenu, Action: func() {
				a.set.Highlight = !a.set.Highlight
				a.applySettings()
				a.saveSettingsSoon()
			}},
			&widget.MenuItem{Label: "Check Spelling", Checked: &a.spellMenu, Action: func() {
				if a.spell == nil {
					a.noDictionary()
					return
				}
				a.set.SpellCheck = !a.set.SpellCheck
				a.applySettings()
				a.saveSettingsSoon()
			}},
			&widget.MenuItem{Label: "Sync Scrolling", Checked: &a.syncMenu, Action: func() {
				a.set.ScrollSync = !a.set.ScrollSync
				a.applySettings()
				a.saveSettingsSoon()
			}},
			&widget.MenuItem{Label: "Monospace Editor", Checked: &a.monoMenu, Action: func() {
				a.set.EditorMonospace = !a.set.EditorMonospace
				a.applySettings()
				a.saveSettingsSoon()
			}},
			&widget.MenuItem{Label: "Dark Mode", Checked: &a.darkMenu, Action: func() {
				if a.root.Theme().Scheme == widget.Dark {
					a.set.Theme = "light"
				} else {
					a.set.Theme = "dark"
				}
				a.applySettings()
				a.saveSettingsSoon()
			}},
		).
		AddMenu("Help",
			&widget.MenuItem{Label: "Markdown Guide", Action: a.openGuide},
			&widget.MenuItem{Label: "Keyboard Shortcuts", Shortcut: "Primary+/", Action: a.showShortcuts},
			&widget.MenuItem{Label: "About Notes", Action: func() {
				a.root.Alert("Notes", "A Markdown notes app built on radui-go and radlib-go: pure Go, no cgo. Notes are plain .md files in "+a.store.Root+".", nil)
			}},
		)
}

// applySettings brings the widgets in line with a.set.
func (a *App) applySettings() {
	a.sidebarMenu = a.set.Sidebar
	a.monoMenu = a.set.EditorMonospace
	a.syncMenu = a.set.ScrollSync
	a.hlMenu = a.set.Highlight
	a.spellMenu = a.set.SpellCheck
	a.editor.SetMono(a.set.EditorMonospace)
	a.body.SetRatio(a.set.SidebarRatio)
	a.sidebarBox.SetHidden(!a.set.Sidebar)
	if !a.set.Sidebar {
		a.body.SetRatio(0)
	}
	if base := a.root.Theme(); base != nil {
		look := a.set.Look
		look.FontSize = a.set.FontSize
		a.root.KeepAccent = look.Accent != (gfx.Color{})
		s := base.Scheme
		switch a.set.Theme {
		case "light":
			a.root.FollowSystem, s = false, widget.Light
		case "dark":
			a.root.FollowSystem, s = false, widget.Dark
		default:
			a.root.FollowSystem = true
		}
		if look != base.Tokens() || s != base.Scheme {
			if acc := base.Tokens().Accent; !a.root.KeepAccent && a.root.FollowSystem && acc != a.lookAccent {
				look.Accent = acc // the desktop's, applied by the root
			}
			a.root.SetTheme(base.WithScheme(s).WithTokens(look))
		}
		a.lookAccent = a.set.Look.Accent
		a.darkMenu = a.root.Theme().Scheme == widget.Dark
	}
	a.applyStyling(a.root.Theme())
	a.setView(a.set.View)
}

func (a *App) setView(v string) {
	a.set.View = v
	var w widget.Widget
	switch v {
	case "editor":
		w = a.editor
	case "preview":
		w = a.previewView
	default:
		sp := widget.NewSplitView(widget.Horizontal, a.editor, a.previewView)
		sp.SetRatio(a.set.SplitRatio)
		sp.OnChange = func(r float64) { a.set.SplitRatio = r; a.saveSettingsSoon() }
		w = sp
	}
	a.mainArea.SetChildren(a.tabs, widget.Grow(w, 1))
	a.saveSettingsSoon()
}

func (a *App) toggleSidebar() {
	a.set.Sidebar = !a.set.Sidebar
	a.applySettings()
	a.saveSettingsSoon()
}

// key handles the app's shortcuts.
func (a *App) key(e *widget.KeyEvent) bool {
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	cmd := m == window.ModPrimary
	shiftCmd := m == window.ModPrimary|window.ModShift
	switch {
	case cmd && e.Key == window.KeyN:
		a.newNote()
	case shiftCmd && e.Key == window.KeyN:
		a.newFolder()
	case cmd && e.Key == window.KeyS:
		a.flush()
	case cmd && e.Key == window.KeyF:
		a.search.Focus()
		a.search.Select(0, len(a.search.Text()))
	case cmd && e.Key == window.KeyB:
		a.wrap("**", "**", "bold")
	case cmd && e.Key == window.KeyI:
		a.wrap("*", "*", "italic")
	case cmd && e.Key == window.KeyK:
		a.link()
	case shiftCmd && e.Key == window.KeyE:
		a.chooseExport()
	case cmd && e.Key == window.KeyE:
		next := map[string]string{"split": "editor", "editor": "preview", "preview": "split"}
		a.setView(next[a.set.View])
	case cmd && e.Key == window.KeyBackslash:
		a.toggleSidebar()
	case cmd && e.Key == window.KeyQ:
		a.quit()
	case cmd && e.Key == window.KeyW:
		if i := a.tabs.Selected(); i >= 0 || !a.noTabCloses {
			a.closeTab(i)
		} else {
			// HandleCloseKey took Command-W from the window's Close
			// item, so with no tab left the key closes the window here.
			a.closeWindow()
		}
	case m == window.ModCtrl && (e.Key == window.KeyTab || e.Key == window.KeyPageDown):
		a.cycleTab(1)
	case m == window.ModCtrl|window.ModShift && e.Key == window.KeyTab, m == window.ModCtrl && e.Key == window.KeyPageUp:
		a.cycleTab(-1)
	case cmd && e.Key == window.KeySlash:
		a.showShortcuts()
	case m == 0 && e.Key == window.KeyF2:
		a.renameSelected()
	default:
		return false
	}
	return true
}

func (a *App) quit() {
	if !a.mayClose() {
		return
	}
	if w, ok := a.root.Host().(*window.Window); ok {
		w.Close()
	}
}

// mayClose saves the open note and reports whether the window may
// close. When the save fails it asks first, since the edits that did
// not save live only in the editor (#203).
func (a *App) mayClose() bool {
	a.leave()
	if a.saveErr == nil {
		a.willClose()
		return true
	}
	a.root.Confirm("Not saved", "Could not save “"+Title(a.cur)+"”: "+a.saveErr.Error()+". Quit anyway and lose the changes?", "Quit", "Cancel", func(ok bool) {
		if ok {
			a.willClose()
			if w, ok := a.root.Host().(*window.Window); ok {
				w.Close() // not root.Close, which would ask again
			}
		}
	})
	return false
}

// willClose tells main that the window is about to close, so it can
// bound the rest of the shutdown (#326).
func (a *App) willClose() {
	if a.closing != nil {
		a.closing()
	}
}

// --- notes ---

// rescan reads the folder again: the tree, and the index for notes
// whose modification time changed.
func (a *App) rescan() {
	t, err := a.store.Scan()
	if err != nil {
		a.say("Cannot read " + a.store.Root + ": " + err.Error())
		t = &Tree{Children: map[string][]string{}, Dirs: map[string]bool{"": true}}
	}
	a.tree = t
	seen := map[string]bool{}
	for _, rel := range t.Notes {
		seen[rel] = true
		p, _ := a.store.abs(rel)
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		if old, ok := a.mods[rel]; ok && old.Equal(fi.ModTime()) && a.index.Has(rel) {
			continue
		}
		a.mods[rel] = fi.ModTime()
		if text, err := a.store.Read(rel); err == nil {
			a.index.Set(rel, text)
		}
	}
	for rel := range a.mods {
		if !seen[rel] {
			delete(a.mods, rel)
			a.index.Remove(rel)
		}
	}
	a.sidebarTree.SetRoots(t.Children[""])
	if a.cur != "" {
		a.reveal(a.cur)
	}
	if a.search.Text() != "" {
		a.runSearch(a.search.Text())
	}
}

// externalChange handles the notes folder changing on disk, after a
// quiet moment.
func (a *App) externalChange() {
	a.rescan()
	if a.cur == "" {
		return
	}
	text, err := a.store.Read(a.cur)
	if err != nil {
		if os.IsNotExist(err) {
			a.say("“" + Title(a.cur) + "” was deleted outside Notes; editing it saves it again")
			a.saved = ""
			a.endConflict() // no outside text is left to choose
		}
		return
	}
	switch ours := a.editor.Text(); {
	case text == a.saved:
		if a.conflict != nil {
			// The outside change was undone: save as usual again.
			a.endConflict()
			a.flush()
		}
	case ours == a.saved:
		// Not edited here: take the new text.
		a.endConflict()
		a.reload(text)
		a.say("Reloaded: changed outside Notes")
	case text == ours:
		// The file already holds the text here: nothing to choose.
		a.endConflict()
		a.wrote(text)
	default:
		a.raiseConflict()
	}
}

// conflict is the open note changed on disk while it has edits here
// that are not saved: two texts, and only the user can say which one
// the note keeps. While App.conflict is set nothing is written to the
// note (#257). It belongs to the open note alone and ends when the user
// answers its toast or leaves the note (#256).
type conflict struct {
	path  string
	close func() // takes its toast down
}

// raiseConflict holds the open note's saves and asks which text it
// keeps, unless that question is already up.
func (a *App) raiseConflict() {
	if a.conflict != nil {
		return
	}
	if a.notify != nil && !a.root.WindowFocused() {
		a.notify("Note changed on disk", "“"+Title(a.cur)+"” changed outside Notes while you were editing it.")
	}
	a.conflict = &conflict{path: a.cur}
	a.showConflict(a.conflict)
	a.sayConflict()
}

func (a *App) sayConflict() {
	a.say("Not saved: “" + Title(a.cur) + "” changed outside Notes")
}

// showConflict puts up c's toast. It has no close button and does not
// time out: "Keep mine" and "Load theirs" are the two ways out, and
// each says what happens to the other text.
func (a *App) showConflict(c *conflict) {
	msg := "“" + Title(c.path) + "” changed outside Notes while you were editing it"
	label := widget.NewLabel(msg)
	label.Wrap = true
	label.Grow, label.Shrink = 1, 1
	keep := widget.NewButton("Keep mine", func() { a.keepMine(c) })
	keep.Kind = widget.ButtonFlat
	keep.SetFocusable(false)
	keep.SetThemeFunc(func(th *widget.Theme) *widget.Theme {
		n := *th
		n.Text = th.Accent // as the toast's own Action button
		return &n
	})
	row := widget.Row(widget.NewIconView(icon.Warning, 18), label, keep).WithGap(10)
	row.Align = widget.AlignCenter
	row.Grow, row.Shrink = 1, 1
	c.close = a.root.ShowToast(widget.Toast{
		Text: msg, Content: row, Action: "Load theirs", Duration: -1, NoClose: true,
		OnAction: func() { a.loadTheirs(c) },
	})
}

// endConflict forgets the open note's conflict, if it has one, and
// takes its toast down. The caller settles the two texts.
func (a *App) endConflict() {
	if c := a.conflict; c != nil {
		a.conflict = nil
		c.close()
	}
}

// loadTheirs answers c with the outside text: the file as it is now,
// read again since it may have changed since the toast went up.
func (a *App) loadTheirs(c *conflict) {
	if a.conflict != c || a.cur != c.path {
		return // not the open note's conflict any more (#256)
	}
	a.endConflict()
	text, err := a.store.Read(c.path)
	if err != nil {
		// No outside text to load: the text here stays, and is saved by
		// the next edit or on leaving the note.
		a.say("Cannot read “" + Title(c.path) + "”: " + err.Error())
		if os.IsNotExist(err) {
			a.saved = ""
		}
		return
	}
	a.saveErr = nil
	a.reload(text)
	a.say("Loaded the outside version")
}

// keepMine answers c with the text here: it is saved over the outside
// text.
func (a *App) keepMine(c *conflict) {
	if a.conflict != c || a.cur != c.path {
		return
	}
	a.endConflict()
	a.write(a.editor.Text())
}

// keepBoth settles the open note's conflict when the note is left
// without an answer: the outside text stays in the note and the text
// here is saved as a new note beside it, so neither is lost. If that
// note cannot be made the conflict stays, with saveErr set.
func (a *App) keepBoth() {
	c := a.conflict
	if c == nil {
		return
	}
	ours := a.editor.Text()
	theirs, err := a.store.Read(c.path)
	if err != nil || theirs == ours {
		// No other text is left outside: save as usual.
		a.endConflict()
		a.write(ours)
		return
	}
	if ours != a.saved {
		dir := path.Dir(c.path)
		if dir == "." {
			dir = ""
		}
		rel, err := a.store.Create(dir, Title(c.path)+" (my edits)", ours)
		if err != nil {
			a.saveErr = err
			a.say("Not saved: " + err.Error())
			a.root.ShowToast(widget.Toast{Text: "Could not save your text of “" + Title(c.path) + "”: " + err.Error(), Icon: icon.Error, Duration: -1})
			return
		}
		a.rescan() // the new note shows in the tree
		a.root.ShowToast(widget.Toast{
			Text: "“" + Title(c.path) + "” changed outside Notes; your text was saved as “" + Title(rel) + "”",
			Icon: icon.Warning, Action: "Open", Duration: -1,
			OnAction: func() {
				if a.index.Has(rel) {
					a.open(rel)
				}
			},
		})
	}
	a.endConflict()
	a.saveErr = nil
	a.reload(theirs)
}

// reload shows text, the open note's text on disk, in place of the
// editor's, keeping the caret near.
func (a *App) reload(text string) {
	s, e := a.editor.Selection()
	a.saved = text
	a.editor.SetText(text)
	a.editor.Select(min(s, len(text)), min(e, len(text)))
	a.preview.SetMarkdown(text)
}

// open shows a note in its tab, adding one if needed, saving the
// current note first. Opening the note that is already open only
// shows it: leaving it would settle a pending conflict without the
// user (search, a link to itself, its tab).
func (a *App) open(rel string) {
	if rel != "" && rel == a.cur {
		a.flush() // held while a conflict is up
		if i := a.tabIndex(rel); i >= 0 {
			a.tabs.Select(i)
		}
		a.reveal(rel)
		return
	}
	a.leave()
	if a.saveErr != nil {
		// Stay: the edits that did not save are only in the editor, and
		// loading a note (another, or this one from disk) would drop
		// them (#203). Point the tabs and the sidebar back at it.
		if i := a.tabIndex(a.cur); i >= 0 {
			a.tabs.Select(i)
		}
		a.reveal(a.cur)
		return
	}
	text, err := a.store.Read(rel)
	if err != nil {
		a.say("Cannot open " + rel + ": " + err.Error())
		return
	}
	if a.cur != "" {
		s, e := a.editor.Selection()
		a.carets[a.cur] = [2]int{s, e}
	}
	a.cur, a.saved = rel, text
	a.editor.SetText(text)
	if c, ok := a.carets[rel]; ok {
		a.editor.Select(min(c[0], len(text)), min(c[1], len(text)))
	}
	a.preview.SetMarkdown(text)
	a.showTab(rel)
	a.noteTitle.SetText(Title(rel))
	a.set.LastNote = rel
	a.saveSettingsSoon()
	a.reveal(rel)
	a.updateCounts()
	a.say(rel)
	if w, ok := a.root.Host().(*window.Window); ok {
		w.SetTitle(Title(rel) + " — Notes")
	}
}

// reveal expands the note's folders and selects it in the tree.
func (a *App) reveal(rel string) {
	for d := path.Dir(rel); d != "." && d != ""; d = path.Dir(d) {
		a.sidebarTree.SetExpanded(d, true)
	}
	a.sidebarTree.SelectNode(rel)
}

func (a *App) showEmpty() {
	a.cur, a.saved = "", ""
	a.editor.SetText("")
	if len(a.tree.Notes) > 0 {
		a.preview.SetMarkdown("# No note open\n\nPick a note in the sidebar, or press **Ctrl+N** for a new one.")
	} else {
		a.preview.SetMarkdown("# No notes yet\n\nPress **Ctrl+N** to write your first note. Notes are plain Markdown files in `" + a.store.Root + "`.")
	}
	a.noteTitle.SetText("")
	a.set.LastNote = ""
	a.updateCounts()
	if w, ok := a.root.Host().(*window.Window); ok {
		w.SetTitle("Notes")
	}
}

// --- tabs ---

func (a *App) tabIndex(rel string) int {
	for i, p := range a.tabPaths {
		if p == rel {
			return i
		}
	}
	return -1
}

// showTab selects rel's tab, adding one after the current tab.
func (a *App) showTab(rel string) {
	i := a.tabIndex(rel)
	if i < 0 {
		i = a.tabs.Selected() + 1
		a.tabs.Insert(i, Title(rel))
		a.tabPaths = append(a.tabPaths[:i], append([]string{rel}, a.tabPaths[i:]...)...)
		a.tabsChanged()
	}
	a.tabs.Select(i)
	a.tabs.SetModified(i, false)
}

// closeTab closes tab i (saving its note); closing the open note's tab
// shows the neighbouring tab.
func (a *App) closeTab(i int) {
	if i < 0 || i >= len(a.tabPaths) {
		return
	}
	rel := a.tabPaths[i]
	wasOpen := rel == a.cur
	if wasOpen {
		a.leave()
		if a.saveErr != nil {
			return // keep the tab of a note that did not save
		}
	}
	delete(a.carets, rel)
	a.tabPaths = append(a.tabPaths[:i], a.tabPaths[i+1:]...)
	a.tabs.Remove(i)
	a.tabsChanged()
	if !wasOpen {
		return
	}
	a.cur, a.saved = "", ""
	if s := a.tabs.Selected(); s >= 0 {
		a.open(a.tabPaths[s])
	} else {
		a.showEmpty()
		a.sidebarTree.SelectNode("")
	}
}

// cycleTab shows the next (d=1) or previous (d=-1) tab, wrapping.
func (a *App) cycleTab(d int) {
	n := len(a.tabPaths)
	if n < 2 {
		return
	}
	a.open(a.tabPaths[((a.tabs.Selected()+d)%n+n)%n])
}

// dropTabs closes the tabs of rel and of notes inside it (a folder),
// without saving: they were deleted.
func (a *App) dropTabs(rel string) {
	for i := len(a.tabPaths) - 1; i >= 0; i-- {
		if p := a.tabPaths[i]; p == rel || strings.HasPrefix(p, rel+"/") {
			delete(a.carets, p)
			a.tabPaths = append(a.tabPaths[:i], a.tabPaths[i+1:]...)
			a.tabs.Remove(i)
		}
	}
	a.tabsChanged()
}

func (a *App) tabsChanged() {
	a.set.Tabs = append([]string(nil), a.tabPaths...)
	a.tabs.SetHidden(len(a.tabPaths) == 0)
	a.saveSettingsSoon()
}

// edited runs after every keystroke: autosave and preview, both after a
// pause.
func (a *App) edited(text string) {
	a.lastEdit = time.Now()
	if a.cur == "" && text != "" {
		// Typing into the empty state makes a note.
		rel, err := a.store.Create(a.newNoteDir(), firstLineTitle(text), text)
		if err != nil {
			a.say("Cannot create a note: " + err.Error())
			return
		}
		a.cur, a.saved = rel, text
		a.noteTitle.SetText(Title(rel))
		a.rescan()
		a.showTab(rel)
	}
	if i := a.tabIndex(a.cur); i >= 0 {
		a.tabs.SetModified(i, text != a.saved)
	}
	if a.saveTimer != nil {
		a.saveTimer()
	}
	a.saveTimer = a.root.After(time.Duration(a.set.AutosaveMillis)*time.Millisecond, a.flush)
	a.previewSoon()
	a.updateCounts()
	if text != a.saved {
		a.say("Edited")
	}
}

// previewSoon shows the editor's text in the preview after a pause.
func (a *App) previewSoon() {
	if a.prevTimer != nil {
		a.prevTimer()
	}
	a.prevTimer = a.root.After(120*time.Millisecond, func() {
		a.prevTimer = nil
		a.preview.SetMarkdown(a.editor.Text())
	})
}

// previewReplaced puts a change the preview made to its source (a task
// box ticked) into the editor. The offsets are into the preview's
// source, which trails the editor by the pause of previewSoon, so the
// range is found again in the editor's text first. A tick whose line
// was edited meanwhile is dropped: the preview shows the editor's text
// again after the pause (#258).
func (a *App) previewReplaced(start, end int, s string) {
	src := a.preview.Markdown() // with the change made
	if start < 0 || end < start || start+len(s) > len(src) {
		return
	}
	at, ok := rebase(a.editor.Text(), src[:start], src[start+len(s):], end-start)
	if !ok {
		a.previewSoon()
		return
	}
	a.editor.Replace(at, at+end-start, s)
}

// flush saves the open note now if it changed. It does not write over
// a text it has not seen: while the note has a conflict nothing is
// saved, and a file that changed outside since it was last read or
// written raises one instead of being overwritten (#257). Code that
// replaces the editor's text calls leave, which settles that too.
func (a *App) flush() {
	if a.saveTimer != nil {
		a.saveTimer()
		a.saveTimer = nil
	}
	if a.cur == "" {
		a.saveErr = nil // no note is open, so nothing is unsaved
		return
	}
	if a.conflict != nil {
		a.sayConflict()
		return
	}
	text := a.editor.Text()
	if text == a.saved {
		a.saveErr = nil // nothing is left unsaved (#203)
		return
	}
	// The folder watcher reports an outside change only after a quiet
	// moment, so look now. A file that is gone is saved again.
	if disk, err := a.store.Read(a.cur); err == nil && disk != a.saved && disk != text {
		a.raiseConflict()
		return
	}
	a.write(text)
}

// leave saves the open note before the editor shows something else or
// the window closes. A conflict nobody answered is settled by keeping
// both texts (see keepBoth). As after flush, saveErr tells whether the
// editor still holds text that is not on disk.
func (a *App) leave() {
	a.flush()
	a.keepBoth()
}

// write saves text, the editor's, as the open note.
func (a *App) write(text string) {
	if err := a.store.Write(a.cur, text); err != nil {
		a.saveErr = err
		a.say("Not saved: " + err.Error())
		a.root.ShowToast(widget.Toast{Text: "Could not save “" + Title(a.cur) + "”: " + err.Error(), Icon: icon.Error, Duration: -1})
		return
	}
	a.wrote(text)
	a.say("Saved")
}

// wrote records that the open note's file holds text, the editor's.
func (a *App) wrote(text string) {
	a.saveErr = nil
	a.saved = text
	if i := a.tabIndex(a.cur); i >= 0 {
		a.tabs.SetModified(i, false)
	}
	a.index.Set(a.cur, text)
	if p, err := a.store.abs(a.cur); err == nil {
		if fi, err := os.Stat(p); err == nil {
			a.mods[a.cur] = fi.ModTime()
		}
	}
}

func (a *App) updateCounts() {
	text := a.editor.Text()
	words := len(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) }))
	a.counts.SetText(fmt.Sprintf("%d words · %d characters", words, len([]rune(text))))
}

func (a *App) say(s string) { a.status.SetText(s) }

// selectedDir is the folder a new note or folder goes in: the selected
// folder, or the selected note's folder, or the top.
func (a *App) newNoteDir() string {
	if sel := a.sidebarTree.SelectedNodes(); len(sel) == 1 {
		if a.tree.Dirs[sel[0]] {
			return sel[0]
		}
		if d := path.Dir(sel[0]); d != "." {
			return d
		}
	}
	return ""
}

func firstLineTitle(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(strings.TrimLeft(line, "#>-*+ "))
	if r := []rune(line); len(r) > 60 {
		line = string(r[:60])
	}
	return line
}

// newNote creates a note and opens it with its title selected, so
// typing names it.
func (a *App) newNote() string {
	a.leave()
	if a.saveErr != nil {
		// The open note could not be saved: stay on it, as open does (#203).
		return ""
	}
	rel, err := a.store.Create(a.newNoteDir(), "Untitled", "# Untitled\n\n")
	if err != nil {
		a.say("Cannot create a note: " + err.Error())
		return ""
	}
	a.rescan()
	a.open(rel)
	a.editor.Focus()
	a.editor.Select(2, 2+len("Untitled"))
	return rel
}

func (a *App) newFolder() {
	dir := a.newNoteDir()
	a.root.Prompt("New Folder", "", "New folder", "Create", func(name string, ok bool) {
		if !ok {
			return
		}
		rel, err := a.store.CreateFolder(dir, name)
		if err != nil {
			a.say("Cannot create the folder: " + err.Error())
			return
		}
		a.rescan()
		a.reveal(rel)
	})
}

// renameSelected renames the selected tree item, or the open note.
func (a *App) renameSelected() {
	target := a.cur
	if sel := a.sidebarTree.SelectedNodes(); len(sel) == 1 {
		target = sel[0]
	}
	if target == "" {
		return
	}
	isDir := a.tree.Dirs[target]
	old := Title(target)
	if isDir {
		old = path.Base(target)
	}
	a.root.Prompt("Rename", "", old, "Rename", func(name string, ok bool) {
		if !ok || name == old {
			return
		}
		a.flush()
		to, err := a.store.Rename(target, name)
		if err != nil {
			a.root.Alert("Cannot rename", err.Error(), nil)
			return
		}
		a.moved(target, to)
	})
}

// moved updates the open note's path after a rename or move of it or a
// folder holding it.
func (a *App) moved(from, to string) {
	for i, p := range a.tabPaths {
		if p == from || strings.HasPrefix(p, from+"/") {
			np := to + strings.TrimPrefix(p, from)
			a.tabPaths[i] = np
			a.tabs.SetTitle(i, Title(np))
			if c, ok := a.carets[p]; ok {
				delete(a.carets, p)
				a.carets[np] = c
			}
		}
	}
	a.tabsChanged()
	if a.cur == from || strings.HasPrefix(a.cur, from+"/") {
		a.cur = to + strings.TrimPrefix(a.cur, from)
		a.set.LastNote = a.cur
		a.noteTitle.SetText(Title(a.cur))
		if a.conflict != nil {
			// The same question, for the note under its new name.
			a.endConflict()
			a.conflict = &conflict{path: a.cur}
			a.showConflict(a.conflict)
		}
	}
	a.rescan()
	a.reveal(a.cur)
}

// deleteCurrent moves the selected note (or the open one) to the bin,
// with Undo on a toast.
func (a *App) deleteCurrent() {
	target := a.cur
	if sel := a.sidebarTree.SelectedNodes(); len(sel) == 1 {
		target = sel[0]
	}
	if target == "" {
		return
	}
	wasOpen := a.cur == target || strings.HasPrefix(a.cur, target+"/")
	a.flush()
	if wasOpen && a.conflict != nil {
		// Keep both texts: the one here is saved as a note of its own
		// and the note goes to the bin as it is on disk, so the
		// outside text can be restored too.
		a.keepBoth()
		if a.conflict != nil {
			return // the text here could not be saved; keepBoth said so
		}
	}
	trashed, err := a.store.Trash(target)
	if err != nil {
		a.say("Cannot delete: " + err.Error())
		return
	}
	if wasOpen {
		a.cur, a.saved = "", ""
	}
	a.dropTabs(target)
	a.rescan()
	if wasOpen {
		switch {
		case a.tabs.Selected() >= 0:
			a.open(a.tabPaths[a.tabs.Selected()])
		case len(a.tree.Notes) > 0:
			a.open(a.tree.Notes[0])
		default:
			a.showEmpty()
		}
	}
	name := Title(target)
	if a.tree.Dirs[target] || !IsNote(path.Base(target)) {
		name = path.Base(target)
	}
	a.root.ShowToast(widget.Toast{
		Text: "Moved “" + name + "” to the bin", Icon: icon.Delete, Action: "Undo",
		OnAction: func() {
			back, err := a.store.Restore(trashed, target)
			if err != nil {
				a.say("Cannot restore: " + err.Error())
				return
			}
			a.rescan()
			if IsNote(path.Base(back)) {
				a.open(back)
			}
		},
	})
}

func (a *App) treeMenu() []*widget.MenuItem {
	return []*widget.MenuItem{
		{Label: "New Note", Icon: icon.NewFile, Action: func() { a.newNote() }},
		{Label: "New Folder", Icon: icon.Folder, Action: a.newFolder},
		widget.Sep(),
		{Label: "Rename…", Shortcut: "F2", Action: a.renameSelected},
		{Label: "Move to Bin", Icon: icon.Delete, Action: a.deleteCurrent},
	}
}

func (a *App) chooseFolder() {
	a.root.ShowFileDialog(window.FileDialog{Mode: window.OpenFolder, Title: "Choose the notes folder"}, func(e window.FileDialogEvent) {
		if e.Err != nil || len(e.Paths) == 0 {
			return
		}
		a.leave()
		if a.saveErr != nil {
			return // keep the edits that did not save (#203)
		}
		a.set.NotesDir = e.Paths[0]
		a.saveSettingsSoon()
		a.store.Root = e.Paths[0]
		a.index = NewIndex()
		a.mods = map[string]time.Time{}
		a.cur = ""
		a.rescan()
		if a.onFolder != nil {
			a.onFolder(a.store.Root)
		}
		if len(a.tree.Notes) > 0 {
			a.open(a.tree.Notes[0])
		} else {
			a.showEmpty()
		}
	})
}

// --- search ---

func (a *App) runSearch(q string) {
	a.hits = a.index.Search(q, 200)
	searching := strings.TrimSpace(q) != ""
	a.results.SetHidden(!searching)
	a.sidebarTree.SetHidden(searching)
	a.results.SetCount(len(a.hits))
	a.results.Refresh()
	if searching {
		a.say(fmt.Sprintf("%d notes match", len(a.hits)))
		for i, h := range a.hits {
			if h.Path == a.cur {
				a.results.Select(i)
			}
		}
	}
}

func (a *App) paintHit(p *widget.Painter, i int, r gfx.Rect, st widget.RowState) {
	if i >= len(a.hits) {
		return
	}
	h := a.hits[i]
	t := p.Theme
	col, muted := t.Text, t.TextMuted
	if st.Selected {
		col, muted = t.SelectionText, t.SelectionText
	}
	x := r.X + t.Padding
	w := max(1, r.W-2*t.Padding)
	title := t.Face(widget.Bold, 0).Layout(h.Title, textOpts(w))
	p.DrawLayout(title, x, r.Y+5, col)
	sn := t.Face(widget.Regular, t.FontSize-2).Layout(h.Snippet, textOpts(w))
	p.DrawLayout(sn, x, r.Y+7+title.Height, muted)
}

// --- formatting ---

// wrap puts before and after around the selection, or inserts them
// around placeholder (selected) when nothing is selected.
func (a *App) wrap(before, after, placeholder string) {
	if a.cur == "" && a.editor.Text() == "" {
		return
	}
	s, e := a.editor.Selection()
	text := a.editor.Text()
	sel := text[s:e]
	if s >= len(before) && e+len(after) <= len(text) && text[s-len(before):s] == before && text[e:e+len(after)] == after &&
		(sel != "" || before != after) {
		// The markers sit just outside the selection: take them off.
		a.editor.Replace(e, e+len(after), "")
		a.editor.Replace(s-len(before), s, "")
		a.editor.Select(s-len(before), e-len(before))
	} else if sel == "" {
		a.editor.Replace(s, e, before+placeholder+after)
		a.editor.Select(s+len(before), s+len(before)+len(placeholder))
	} else if strings.HasPrefix(sel, before) && strings.HasSuffix(sel, after) && len(sel) >= len(before)+len(after) {
		inner := sel[len(before) : len(sel)-len(after)]
		a.editor.Replace(s, e, inner)
		a.editor.Select(s, s+len(inner))
	} else {
		a.editor.Replace(s, e, before+sel+after)
		a.editor.Select(s+len(before), s+len(before)+len(sel))
	}
	a.editor.Focus()
}

// linePrefix adds prefix to the start of each selected line, or removes
// it when every line already has it.
func (a *App) linePrefix(prefix string) {
	text := a.editor.Text()
	s, e := a.editor.Selection()
	ls := strings.LastIndexByte(text[:s], '\n') + 1
	le := e
	if i := strings.IndexByte(text[e:], '\n'); i >= 0 {
		le = e + i
	} else {
		le = len(text)
	}
	lines := strings.Split(text[ls:le], "\n")
	all := true
	for _, l := range lines {
		if !strings.HasPrefix(l, prefix) {
			all = false
		}
	}
	for i, l := range lines {
		if all {
			lines[i] = strings.TrimPrefix(l, prefix)
		} else {
			lines[i] = prefix + l
		}
	}
	out := strings.Join(lines, "\n")
	a.editor.Replace(ls, le, out)
	a.editor.Select(ls+len(out), ls+len(out))
	a.editor.Focus()
}

func (a *App) link() {
	s, e := a.editor.Selection()
	text := a.editor.Text()
	label := text[s:e]
	if label == "" {
		label = "text"
	}
	ins := "[" + label + "](https://)"
	a.editor.Replace(s, e, ins)
	// Select the URL part to type over it.
	u := s + len(label) + 3
	a.editor.Select(u, u+len("https://"))
	a.editor.Focus()
}

// --- links and images ---

// followLink opens a link: another note by relative path, or a URL in
// the desktop's browser.
func (a *App) followLink(target any) {
	dest, _ := target.(string)
	if dest == "" {
		return
	}
	if strings.Contains(dest, "://") || strings.HasPrefix(dest, "mailto:") {
		// A note may come from anywhere, so only web and mail links
		// leave the app: not file:, not another program's URL scheme,
		// and nothing the opener could take for an option.
		if !webLink(dest) {
			a.say("Not opening " + dest)
			return
		}
		if a.openURL != nil {
			a.openURL(dest)
		}
		a.say("Opening " + dest)
		return
	}
	rel := dest
	if i := strings.IndexAny(rel, "#?"); i >= 0 {
		rel = rel[:i]
	}
	if rel == "" {
		return
	}
	if !strings.HasPrefix(rel, "/") {
		rel = path.Join(path.Dir(a.cur), rel)
	}
	rel = strings.TrimPrefix(path.Clean(rel), "/")
	if !IsNote(rel) {
		rel += ".md"
	}
	if a.index.Has(rel) {
		a.open(rel)
	} else {
		a.say("No note " + rel)
	}
}

// webLink reports whether dest is an http, https or mailto URL.
func webLink(dest string) bool {
	u, err := url.Parse(dest)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return true
	}
	return false
}

// --- scroll sync ---

// syncOn reports whether scrolling one side should move the other.
func (a *App) syncOn() bool {
	return a.set.ScrollSync && a.set.View == "split" && !a.syncing && a.cur != ""
}

// previewTop is where the preview starts inside its scroll view's
// content (its padding).
func (a *App) previewTop() float64 {
	return a.preview.WindowRect().Y - a.previewView.WindowRect().Y + a.previewView.Offset().Y
}

// syncPreview scrolls the preview to the block at the top of the
// editor, as far into it as the editor is into its source.
func (a *App) syncPreview() {
	if !a.syncOn() {
		return
	}
	a.syncing = true
	defer func() { a.syncing = false }()
	if a.editor.Offset().Y == 0 {
		a.previewView.ScrollTo(gfx.Point{})
		return
	}
	// The source at the top of the editor; blank lines between blocks
	// belong to no block, so take the next one.
	src := a.editor.Text()
	i := a.editor.TextAt(gfx.Point{X: 8, Y: 0})
	for i < len(src) && (src[i] == '\n' || src[i] == ' ' || src[i] == '\t') {
		i++
	}
	b, r, ok := a.preview.SourceBlock(i)
	if !ok {
		return
	}
	ys, ye := a.editor.TextRect(b.Source).Y, a.editor.TextRect(b.SourceEnd).Y
	f := 0.0
	if ye > ys {
		f = clampf(-ys/(ye-ys), 0, 1)
	}
	a.previewView.ScrollTo(gfx.Point{Y: a.previewTop() + r.Y + f*r.H})
}

// syncEditor scrolls the editor to the source of the block at the top
// of the preview.
func (a *App) syncEditor() {
	if !a.syncOn() {
		return
	}
	a.syncing = true
	defer func() { a.syncing = false }()
	if time.Since(a.lastEdit) < time.Second {
		// The preview moved because its content changed while typing
		// (its scroll range shrank): the editor stays where it is.
		return
	}
	top := a.previewView.Offset().Y - a.previewTop()
	if a.previewView.Offset().Y == 0 {
		a.editor.ScrollTo(gfx.Point{})
		return
	}
	x := a.preview.Bounds().W / 2
	for dy := 0.0; dy < 64; dy += 8 { // step over the gaps between blocks
		b, r, ok := a.preview.BlockAt(gfx.Point{X: x, Y: top + dy})
		if !ok {
			continue
		}
		f := clampf((top-r.Y)/max(r.H, 1), 0, 1)
		off := a.editor.Offset().Y
		ys, ye := a.editor.TextRect(b.Source).Y+off, a.editor.TextRect(b.SourceEnd).Y+off
		a.editor.ScrollTo(gfx.Point{Y: ys + f*(ye-ys)})
		return
	}
}

func clampf(v, lo, hi float64) float64 { return max(lo, min(v, hi)) }
