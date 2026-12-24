package widget

import (
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// countedFonts makes themes of fonts of their own and counts those still
// in memory.
type countedFonts struct {
	t     *testing.T
	alive atomic.Int32
}

func (c *countedFonts) theme(s Scheme) *Theme {
	font := func(name string) []*text.Font {
		b, err := os.ReadFile("../internal/testfont/testdata/" + name)
		if err != nil {
			c.t.Fatal(err)
		}
		f, err := text.Parse(b)
		if err != nil {
			c.t.Fatal(err)
		}
		c.alive.Add(1)
		runtime.AddCleanup(f, func(int) { c.alive.Add(-1) }, 0)
		return []*text.Font{f}
	}
	return NewThemeFonts(s, font("inter-regular.otf"), font("inter-bold.otf"), font("dejavu-sans-mono.ttf"))
}

// want fails unless no more than n fonts stay in memory.
func (c *countedFonts) want(n int32, what string) {
	c.t.Helper()
	for end := time.Now().Add(5 * time.Second); c.alive.Load() > n && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		runtime.GC()
	}
	if got := c.alive.Load(); got > n {
		c.t.Errorf("%s: %d fonts are still in memory, want %d", what, got, n)
	}
}

// cachingWidgets builds one of each widget that keeps laid-out text, a
// face or a theme.
func cachingWidgets(t *testing.T) []Widget {
	label := func(i int) string { return "row" }
	heading := NewHeading("Heading")
	derived := NewButton("Derived", nil)
	derived.SetThemeFunc(func(th *Theme) *Theme { return th.WithAccent(th.Danger) })
	tabbar := NewTabBar()
	tabbar.Add("Document")
	tabbar.Add("Another")
	seg := NewSegmentedControl(nil, "One", "Two")
	menubar := NewMenuBar().AddMenu("File", &MenuItem{Label: "Open"})
	nav := NewNavView().AddSection("Section").AddItem(nil, "Page", NewLabel("Page"))
	nav.SetBadge(0, "3")
	wizard := NewWizard(WizardPage{Title: "First", Content: NewLabel("first")}, WizardPage{Title: "Second", Content: NewLabel("second")})
	field := NewTextField("field")
	field.SetText("typed")
	area := NewTextArea()
	area.SetText("some text\nmore text")
	rich := NewRichEditor(nil)
	if err := rich.SetMarkdown("# Title\n\nSome **bold** text\n\n- [ ] task"); err != nil {
		t.Fatal(err)
	}
	code := NewCodeEditor()
	code.SetText("x := 1\ny := 2\n")
	diffs := NewDiffView()
	if err := diffs.SetTexts("a\nb\nc\n", "a\nB\nc\n", nil); err != nil {
		t.Fatal(err)
	}
	variable := NewList(5, label)
	variable.SetVariableHeight(true)
	seek := NewSeekBar(time.Minute, nil)
	date := NewDatePicker(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), nil)
	cols := []TableColumn{{Title: "A"}}
	return []Widget{
		heading, NewParagraph("Some text"), NewButton("A button", nil), derived,
		NewCheckbox("check", nil), NewSwitch("switch", nil), NewRadioGroup(nil).NewRadio("radio"),
		NewBadge("new"), NewChip("chip"), NewAvatar("Some One"), tabbar, seg,
		NewBreadcrumb("home", "here"), NewTabs().AddTab("Inner", NewLabel("inner")),
		menubar, nav, wizard, NewRichText(Span{Text: "Rich text"}), NewMarkdownView("# H\n\ntext"),
		field, area, rich, code, diffs, NewList(3, label), variable,
		NewGridView(3, label), NewTable(cols, 3, func(row, col int) string { return "cell" }),
		NewTreeTable(cols, []int{1}, func(int) []int { return nil }, func(int, int) string { return "cell" }),
		NewTree([]int{1}, func(int) []int { return nil }, func(int) string { return "node" }),
		seek, date, NewCalendar(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), nil),
		NewSpinBox(0, 10, 1, 1, nil), NewComboBox([]string{"a"}, nil),
		NewDropdown([]string{"a"}, 0, nil), NewSearchField("search", nil),
		NewMenuButton("Menu", &MenuItem{Label: "Item"}),
	}
}

// A widget that is not shown, on a tab not selected or out of the tree
// altogether, lets go of the fonts of the theme it was last drawn with:
// each font holds its whole file, some 33 MB a theme on a desktop (#352).
func TestHiddenLetsGoOfFonts352(t *testing.T) {
	fonts := &countedFonts{t: t}
	h := newTestHost(1200, 6000) // wide enough for the NavView's labels
	r := NewRoot(h, fonts.theme(Light))
	frame := func() {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	col := Column(cachingWidgets(t)...)
	removed := Column(cachingWidgets(t)...)
	tabs := NewTabs().AddTab("Widgets", col).AddTab("Removed", removed).AddTab("Empty", NewSpacer())
	r.SetContent(tabs)
	frame()
	tabs.Select(1)
	frame()
	// Widgets the app keeps after they left the tree.
	tabs.Remove(removed)
	closeToast := r.ShowToast(Toast{Text: "Saved", Action: "Undo"})
	closeMenu := r.PopupMenu([]*MenuItem{{Label: "Popup", Shortcut: "Primary+P"}}, gfx.Point{X: 10, Y: 10}, nil)
	frame()
	menu := r.layers[len(r.layers)-1].Widget
	closeToast()
	closeMenu()
	// A drag the app keeps after it ended.
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 50, Y: 50})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 50, Y: 50})
	drag := &Drag{Label: "Dragged"}
	if !r.BeginDrag(drag) {
		t.Fatal("BeginDrag failed")
	}
	frame()
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 50, Y: 50})
	// A tooltip that closed but is still referred to.
	r.showLiveTip(tabs, "A tip", 10)
	frame()
	tip := r.layers[len(r.layers)-1].Widget
	r.hideTooltip()
	tabs.Select(len(tabs.Children()) - 1)
	frame()

	r.SetTheme(fonts.theme(Dark))
	frame()
	fonts.want(3, "after SetTheme") // the fonts of the theme shown

	// Shown again, they draw with the new theme.
	tabs.Select(0)
	frame()
	r.SetTheme(fonts.theme(Light))
	frame()
	fonts.want(3, "shown again")
	runtime.KeepAlive(r)
	runtime.KeepAlive(removed)
	runtime.KeepAlive(closeToast)
	runtime.KeepAlive(menu)
	runtime.KeepAlive(drag)
	runtime.KeepAlive(tip)
}

// Input that comes between a theme change and the next frame finds the
// text laid out, though the old layout was let go of (#352).
func TestInputBeforeFrameAfterSetTheme352(t *testing.T) {
	fonts := &countedFonts{t: t}
	area := NewTextArea()
	area.SetText("first line\nsecond line\nthird line")
	h := newTestHost(400, 300)
	r := NewRoot(h, fonts.theme(Light))
	r.SetContent(area)
	r.SetFocus(area)
	area.Select(len(area.Text()), len(area.Text()))
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	r.SetTheme(fonts.theme(Dark))
	r.Handle(window.KeyEvent{Key: window.KeyUp, Pressed: true})
	if a, _ := area.Selection(); a == len(area.Text()) {
		t.Error("Up did not move the caret")
	}
	r.SetTheme(fonts.theme(Light))
	wr := area.WindowRect()
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: wr.X + 2, Y: wr.Y + 12})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: wr.X + 2, Y: wr.Y + 12})
	if a, _ := area.Selection(); a != 0 {
		t.Errorf("a click at the start put the caret at %d", a)
	}
}

// A theme of the same fonts leaves a long text's paragraphs laid out; a
// theme of other fonts does not.
func TestEditorKeepsLayoutForSameFonts352(t *testing.T) {
	fonts := &countedFonts{t: t}
	area := NewTextArea()
	area.SetText("first\nsecond")
	r := NewRoot(newTestHost(400, 300), fonts.theme(Light))
	r.SetContent(area)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	r.SetTheme(r.Theme().WithAccent(gfx.RGB(200, 0, 0)))
	if len(area.ed.pcache.m) != 2 {
		t.Errorf("the same fonts: %d paragraphs kept, want 2", len(area.ed.pcache.m))
	}
	r.SetTheme(fonts.theme(Dark))
	if len(area.ed.pcache.m) != 0 {
		t.Errorf("other fonts: %d paragraphs kept, want none", len(area.ed.pcache.m))
	}
}

// A long text taken out of the tree and put back, as a Dock does with
// the panels of the tabs not picked, is not laid out again: a megabyte
// takes a second. It still lets go of the fonts of a theme no longer
// shown, wherever it is by then.
func TestRemovedTextKeepsLayout352(t *testing.T) {
	fonts := &countedFonts{t: t}
	area := NewTextArea()
	area.SetText("first\nsecond")
	rich := NewRichEditor(nil)
	if err := rich.SetMarkdown("# Title\n\nSome **bold** text"); err != nil {
		t.Fatal(err)
	}
	col := Column(area, rich)
	r := NewRoot(newTestHost(400, 300), fonts.theme(Light))
	r.SetContent(col)
	frame := func(r *Root) {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	frame(r)
	line := func() *text.Layout { return area.ed.lay.paras[1].lay }
	title := func() *text.Layout { return rich.area.ed.lay.paras[0].lay }
	l, h := line(), title()
	col.SetChildren()
	frame(r)
	col.SetChildren(area, rich)
	frame(r)
	if line() != l {
		t.Error("a TextArea put back was laid out again")
	}
	if title() != h {
		t.Error("a RichEditor put back was laid out again")
	}
	col.SetChildren()
	r.SetTheme(r.Theme().WithScheme(Dark)) // the same fonts
	col.SetChildren(area, rich)
	frame(r)
	if line() != l {
		t.Error("a TextArea put back in other colours was laid out again")
	}
	l, h = nil, nil

	// Out of the tree when the fonts change.
	col.SetChildren()
	r.SetTheme(fonts.theme(Dark))
	frame(r)
	fonts.want(3, "removed, then SetTheme")
	if n := len(r.kept); n != 0 {
		t.Errorf("the Root still knows %d removed texts", n)
	}
	col.SetChildren(area, rich)
	frame(r)

	// Moved to a window with a theme of its own, on a tab not selected.
	col.SetChildren()
	tabs := NewTabs().AddTab("Empty", NewSpacer()).AddTab("Texts", Column(area, rich))
	r2 := NewRoot(newTestHost(400, 300), fonts.theme(Light))
	r2.SetContent(tabs)
	frame(r2)
	r.SetTheme(r2.Theme())
	frame(r)
	fonts.want(3, "moved to another Root")

	// Under a theme of its own, which no Root tells it of.
	own := Column(area)
	own.SetTheme(fonts.theme(Dark))
	col.SetChildren(own)
	frame(r)
	own.SetChildren()
	own.SetTheme(nil)
	frame(r)
	fonts.want(3, "removed from a widget with its own theme")
	runtime.KeepAlive(area)
	runtime.KeepAlive(rich)
	runtime.KeepAlive(r2)
}

// The Root of a closed window hears of no more themes, so a text removed
// from it keeps no fonts.
func TestClosedRootDropsRemovedText352(t *testing.T) {
	area := NewTextArea()
	area.SetText("text")
	col := Column(area)
	h := &closableHost{testHost: newTestHost(400, 300)}
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(col)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	col.SetChildren()
	if area.ed.pcache.face == nil {
		t.Fatal("the removed text was not kept")
	}
	h.closed.Store(true)
	r.frameClosed()
	if area.ed.pcache.face != nil || area.ed.lay != nil {
		t.Error("the text still holds its layout")
	}
}
