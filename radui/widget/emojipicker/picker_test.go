package emojipicker

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// showAll is Options.Show for the tests: the bundled test fonts have no
// emoji, so CanDraw would hide them all.
func showAll(*emoji.Emoji) bool { return true }

// setup returns a harness with a text area, and a picker for it.
func setup(t *testing.T, opt *Options) (*widgettest.Harness, *widget.TextArea, *Picker) {
	t.Helper()
	area := widget.NewTextArea()
	area.SetLabel("Message")
	h := widgettest.New(t, widget.NewStack(area), &widgettest.Options{Width: 800, Height: 700})
	if opt == nil {
		opt = &Options{}
	}
	if opt.Show == nil {
		opt.Show = showAll
	}
	return h, area, New(opt)
}

func TestShowForInsertsAndCloses(t *testing.T) {
	h, area, p := setup(t, nil)
	area.SetText("ab")
	area.Select(1, 1)
	h.Root().SetFocus(area)
	var picks []Pick
	p.OnPick = func(pk Pick) { picks = append(picks, pk) }
	p.ShowFor(area)
	h.Frame()
	if !h.Find(a11y.RoleTextField, "Search emoji").Focused() {
		t.Fatalf("focus on %v, want the search field", h.Focused().Name())
	}
	h.Find(a11y.RoleListItem, "grinning face").Click()
	if got := area.Text(); got != "a\U0001F600b" {
		t.Fatalf("text %q", got)
	}
	if len(picks) != 1 || picks[0].Emoji.String() != "\U0001F600" || picks[0].KeepOpen {
		t.Fatalf("picks %+v", picks)
	}
	if len(h.FindAll(a11y.RoleTextField, "Search emoji")) != 0 {
		t.Fatal("the picker stayed open")
	}
	if !h.Focused().Exists() || h.Focused().Widget() != widget.Widget(area) {
		t.Fatal("focus not back on the text area")
	}
}

// focusedName is the accessible name of the focused widget.
func focusedName(h *widgettest.Harness) string { return h.Focused().Name() }

func TestKeyboardPath(t *testing.T) {
	h, area, p := setup(t, nil)
	area.SetText("x")
	area.Select(1, 1)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	h.Type("cat")
	if p.Query() != "cat" || len(p.items) == 0 || p.grid.SectionTitle(0) != "" {
		t.Fatalf("query %q, %d results", p.Query(), len(p.items))
	}
	first := p.items[0]
	h.Press(window.KeyDown, 0)
	if h.Focused().Widget() != widget.Widget(p.grid) {
		t.Fatalf("Down: focus on %q", focusedName(h))
	}
	if p.preview != first {
		t.Fatalf("preview %v, want the cursor's %v", p.preview, first)
	}
	h.Press(window.KeyRight, 0)
	second := p.items[1]
	if p.preview != second {
		t.Fatalf("preview after Right: %v", p.preview)
	}
	h.Press(window.KeyEnter, 0)
	if got := area.Text(); got != "x"+second.String() {
		t.Fatalf("text %q", got)
	}
	if a, b := area.Selection(); a != len(area.Text()) || b != a {
		t.Fatalf("caret %d,%d, want after the emoji", a, b)
	}
	if h.Focused().Widget() != widget.Widget(area) {
		t.Fatalf("focus on %q", focusedName(h))
	}
	area.Undo()
	if area.Text() != "x" {
		t.Fatalf("undo: %q", area.Text())
	}
}

// Screen readers follow the arrow keys through the grid by the tree's
// focus: it must leave the search field for the emoji under the cursor,
// a list item of the grid's list that carries the emoji's name (#110).
func TestArrowKeysFocusNamedEmoji(t *testing.T) {
	h, area, p := setup(t, nil)
	p.ShowFor(area)
	h.Frame()
	for _, c := range []struct {
		key  window.Key
		want string
	}{
		{window.KeyDown, "grinning face"},
		{window.KeyRight, "grinning face with big eyes"},
		{window.KeyRight, "grinning face with smiling eyes"},
		{window.KeyLeft, "grinning face with big eyes"},
	} {
		h.Press(c.key, 0)
		tree := h.Tree()
		n := tree.Nodes[tree.Focus]
		if n == nil || n.Role != a11y.RoleListItem || n.Name != c.want {
			t.Fatalf("after %v the focus is on %+v, want list item %q", c.key, n, c.want)
		}
		list := false
		for _, m := range tree.Nodes {
			list = list || m.Role == a11y.RoleList && slices.Contains(m.Children, n.ID)
		}
		if !list {
			t.Errorf("%q is not a child of a list", n.Name)
		}
	}
}

func TestEnterInSearchPicksFirst(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	h.Type("thumbs up")
	h.Press(window.KeyEnter, 0)
	if area.Text() != "\U0001F44D" {
		t.Fatalf("text %q", area.Text())
	}
	// With nothing typed Enter does nothing.
	p.ShowFor(area)
	h.Frame()
	h.Press(window.KeyEnter, 0)
	if area.Text() != "\U0001F44D" || p.closeFn == nil {
		t.Fatalf("text %q, open %v", area.Text(), p.closeFn != nil)
	}
}

func TestShiftKeepsOpen(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	var picks []Pick
	p.OnPick = func(pk Pick) { picks = append(picks, pk) }
	p.ShowFor(area)
	h.Frame()
	h.Type("cat face")
	h.Press(window.KeyEnter, window.ModShift)
	h.Press(window.KeyDown, 0)
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyEnter, window.ModShift)
	if p.closeFn == nil {
		t.Fatal("closed after Shift+Enter")
	}
	want := p.items[0].String() + p.items[1].String()
	if area.Text() != want {
		t.Fatalf("text %q, want %q", area.Text(), want)
	}
	if len(picks) != 2 || !picks[0].KeepOpen || !picks[1].KeepOpen {
		t.Fatalf("picks %+v", picks)
	}
	// Shift+click too.
	x, y := h.Find(a11y.RoleListItem, p.name(p.items[2])).Center()
	h.KeyDown(window.KeyLeftShift, window.ModShift)
	h.Click(x, y)
	h.KeyUp(window.KeyLeftShift, 0)
	if area.Text() != want+p.items[2].String() || p.closeFn == nil {
		t.Fatalf("Shift+click: %q, open %v", area.Text(), p.closeFn != nil)
	}
	// Recents wait until the next showing: the tiles do not move.
	if len(p.secs) > 0 && p.secs[0].recent {
		t.Fatal("recent section added while open")
	}
	p.ShowFor(area)
	h.Frame()
	if !p.secs[0].recent || len(p.secs[0].items) != 3 {
		t.Fatalf("recent section after reopening: %+v", p.secs[0].title)
	}
}

func TestTypingInGridGoesToSearch(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	h.Press(window.KeyTab, 0)
	if h.Focused().Widget() != widget.Widget(p.grid) {
		t.Fatalf("Tab: focus on %q", focusedName(h))
	}
	h.Type("do")
	if p.Query() != "do" || h.Focused().Widget() != widget.Widget(&p.search.TextField) && h.Focused().Name() != "Search emoji" {
		t.Fatalf("query %q, focus %q", p.Query(), focusedName(h))
	}
}

func TestEscapeRestoresFocusAndSelection(t *testing.T) {
	h, area, p := setup(t, nil)
	area.SetText("hello world")
	area.Select(0, 5)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	h.Press(window.KeyEscape, 0)
	if p.closeFn != nil {
		t.Fatal("still open")
	}
	if h.Focused().Widget() != widget.Widget(area) {
		t.Fatalf("focus on %q", focusedName(h))
	}
	if a, b := area.Selection(); a != 0 || b != 5 {
		t.Fatalf("selection %d,%d", a, b)
	}
}

func TestEmptyStateAndRestore(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	p.jump(4)
	h.Frame()
	top := p.grid.TopSection()
	if top != 4 || p.active != 4 {
		t.Fatalf("after jump: top %d, active %d", top, p.active)
	}
	h.Type("zzqqxx")
	if !p.grid.Hidden() || p.empty.Hidden() {
		t.Fatal("no empty state")
	}
	if got := p.empty.Title(); got != english.NoResults {
		t.Fatalf("empty state says %q, want %q", got, english.NoResults)
	}
	p.SetQuery("")
	h.Frame()
	if p.grid.Hidden() || !p.empty.Hidden() {
		t.Fatal("grid not back")
	}
	if got := p.grid.TopSection(); got != 4 {
		t.Fatalf("scroll place not restored: top %d", got)
	}
}

func TestCategoryBar(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	h.Find(a11y.RoleListItem, "Flags").Click()
	n := len(p.secs) - 1
	if p.secs[n].title != "Flags" || p.active != n {
		t.Fatalf("active %d, want %d (Flags)", p.active, n)
	}
	// Scrolling back up follows in the bar.
	h.Find(a11y.RoleListItem, "Smileys & emotion").Click()
	if p.grid.TopSection() != 0 || p.active != 0 {
		t.Fatalf("top %d, active %d", p.grid.TopSection(), p.active)
	}
	// The bar never takes the focus: the grid gets it, on the
	// section's first emoji.
	if h.Focused().Widget() != widget.Widget(p.grid) || p.grid.CursorTile() != 0 {
		t.Fatalf("focus on %q, cursor %d", focusedName(h), p.grid.CursorTile())
	}
	// A click on a category during a search clears the search.
	h.Find(a11y.RoleTextField, "Search emoji").Focus()
	h.Type("cat")
	h.Find(a11y.RoleListItem, "Food & drink").Click()
	if p.Query() != "" || p.secs[p.active].title != "Food & drink" {
		t.Fatalf("query %q, active %q", p.Query(), p.secs[p.active].title)
	}
}

func TestToneChange(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	var got []emoji.Tone
	p.OnToneChange = func(tn emoji.Tone) { got = append(got, tn) }
	p.ShowFor(area)
	h.Frame()
	h.Type("thumbs up")
	if p.items[0].String() != "\U0001F44D" {
		t.Fatalf("first %q", p.items[0])
	}
	h.Find(a11y.RoleButton, "Skin tone").Click()
	h.Find(a11y.RoleListItem, "dark skin tone").Click()
	if len(got) != 1 || got[0] != emoji.Dark || p.Tone() != emoji.Dark {
		t.Fatalf("tone calls %v, tone %v", got, p.Tone())
	}
	if p.items[0].String() != "\U0001F44D\U0001F3FF" {
		t.Fatalf("grid not toned: %q", p.items[0])
	}
	if p.closeFn == nil {
		t.Fatal("the picker closed with the tone popover")
	}
	// SetTone does not call OnToneChange.
	p.SetTone(0)
	if len(got) != 1 || p.items[0].String() != "\U0001F44D" {
		t.Fatalf("SetTone: calls %v, first %q", got, p.items[0])
	}
}

func TestVariantsPopover(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	h.Type("handshake")
	x, y := h.Find(a11y.RoleListItem, "handshake").Center()
	h.RightClick(x, y)
	if p.sub == nil {
		t.Fatal("no variants popover")
	}
	if n := len(h.FindAll(a11y.RoleListItem, "")); n < 26 {
		t.Logf("%d list items", n)
	}
	h.Find(a11y.RoleListItem, "handshake: light skin tone, dark skin tone").Click()
	if area.Text() != "\U0001FAF1\U0001F3FB\u200D\U0001FAF2\U0001F3FF" {
		t.Fatalf("text %q", area.Text())
	}
	if p.Tone() != 0 || p.closeFn != nil || p.sub != nil {
		t.Fatalf("tone %v, open %v, sub %v", p.Tone(), p.closeFn != nil, p.sub != nil)
	}
	// The Menu key on the grid opens them too; an emoji without
	// variants opens nothing.
	p.ShowFor(area)
	h.Frame()
	h.Type("thumbs up")
	h.Press(window.KeyDown, 0)
	h.Press(window.KeyMenu, 0)
	if p.sub == nil {
		t.Fatal("Menu key: no popover")
	}
	h.Press(window.KeyEscape, 0)
	if p.sub != nil || p.closeFn == nil {
		t.Fatalf("Escape: sub %v, open %v", p.sub != nil, p.closeFn != nil)
	}
	h.Find(a11y.RoleTextField, "Search emoji").Focus()
	p.SetQuery("grinning face")
	h.Press(window.KeyDown, 0)
	h.Press(window.KeyF10, window.ModShift)
	if p.sub != nil {
		t.Fatal("variants for an emoji without any")
	}
}

func TestRecents(t *testing.T) {
	h, area, p := setup(t, &Options{Recent: []string{"\U0001F431", "junk", "\U0001F431"}, MaxRecent: 3})
	var lists [][]string
	p.OnRecentChange = func(r []string) { lists = append(lists, r) }
	if got := p.Recent(); len(got) != 1 || got[0] != "\U0001F431" {
		t.Fatalf("Recent %q", got)
	}
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	if !p.secs[0].recent || p.secs[0].title != "Recently used" {
		t.Fatal("no recent section")
	}
	h.Type("thumbs up")
	h.Press(window.KeyEnter, 0)
	if len(lists) != 1 || len(lists[0]) != 2 || lists[0][0] != "\U0001F44D" {
		t.Fatalf("OnRecentChange %q", lists)
	}
	p.AddRecent(emoji.Lookup("\U0001F436"))
	p.AddRecent(emoji.Lookup("\U0001F437"))
	if got := p.Recent(); len(got) != 3 || got[0] != "\U0001F437" {
		t.Fatalf("Recent %q", got)
	}
	off := New(&Options{MaxRecent: -1, Show: showAll})
	off.AddRecent(emoji.Lookup("\U0001F436"))
	if len(off.Recent()) != 0 {
		t.Fatal("recents off but kept")
	}
}

func TestTargetRemoved(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	picked := 0
	p.OnPick = func(Pick) { picked++ }
	p.ShowFor(area)
	h.Frame()
	h.Type("cat")
	area.WidgetBase().Parent().WidgetBase().SetChildren()
	h.Frame()
	h.Press(window.KeyEnter, 0)
	if picked != 1 || area.Text() != "" {
		t.Fatalf("picked %d, text %q", picked, area.Text())
	}
}

func TestShowAtAndNoOps(t *testing.T) {
	h, area, p := setup(t, nil)
	var picks []Pick
	p.OnPick = func(pk Pick) { picks = append(picks, pk) }
	p.ShowAt(area, window.PopupAbove)
	h.Frame()
	h.Type("cat")
	h.Press(window.KeyEnter, 0)
	if len(picks) != 1 || area.Text() != "" || p.closeFn != nil {
		t.Fatalf("picks %d, text %q, open %v", len(picks), area.Text(), p.closeFn != nil)
	}
	area.SetReadOnly(true)
	p.ShowFor(area)()
	if p.closeFn != nil {
		t.Fatal("opened for a read-only target")
	}
	p.ShowFor(nil)()
	p.ShowAt(nil, window.PopupBelow)()
	p.ShowFor(widget.NewTextField(""))() // not in a Root
	if p.closeFn != nil {
		t.Fatal("opened")
	}
}

func TestRichEditorTarget(t *testing.T) {
	ed := widget.NewRichEditor(nil)
	h := widgettest.New(t, widget.NewStack(ed), &widgettest.Options{Width: 800, Height: 700})
	if err := ed.SetMarkdown("ab"); err != nil {
		t.Fatal(err)
	}
	ed.Select(2, 2)
	h.Root().SetFocus(ed)
	p := New(&Options{Show: showAll})
	p.ShowFor(ed)
	h.Frame()
	h.Type("cat face")
	h.Press(window.KeyEnter, 0)
	if want := "ab" + p.items[0].String(); ed.PlainText() != want {
		t.Fatalf("text %q, want %q", ed.PlainText(), want)
	}
}

func TestDefaultShowHidesUndrawable(t *testing.T) {
	// The bundled test fonts have no emoji: nothing is offered.
	area := widget.NewTextArea()
	h := widgettest.New(t, widget.NewStack(area), &widgettest.Options{Width: 800, Height: 700})
	p := New(nil)
	p.ShowFor(area)
	h.Frame()
	if len(p.items) != 0 || !p.grid.Hidden() || p.empty.Hidden() {
		t.Fatalf("%d emoji offered", len(p.items))
	}
	// It says that the font is missing, with a search too, not that the
	// search found nothing.
	for _, q := range []string{"", "cat", ""} {
		p.SetQuery(q)
		h.Frame()
		if got := p.empty.Title(); got != english.NoFont {
			t.Errorf("query %q: %q, want %q", q, got, english.NoFont)
		}
	}
}

func TestRTL(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	area.SetDirection(widget.DirRTL) // the picker follows its target
	p.ShowFor(area)
	h.Frame()
	if p.Direction() != widget.DirRTL {
		t.Fatal("picker not right to left")
	}
	pr, br := p.Bounds(), p.toneBtn.Rect()
	if br.X > pr.X+pr.W/2 {
		t.Fatalf("tone button at %v in %v: not on the left", br, pr)
	}
	h.Find(a11y.RoleListItem, "grinning face").Click()
	if area.Text() != "\U0001F600" {
		t.Fatalf("text %q", area.Text())
	}
}

func TestSetAnnotationsAndStrings(t *testing.T) {
	p := New(&Options{Show: showAll, Strings: Strings{Search: "Suchen"}})
	if p.str.Search != "Suchen" || p.str.Recent != "Recently used" {
		t.Fatal("Strings")
	}
	p.SetAnnotations(nil)
	if p.names() != emoji.English() || p.annLocale() != p.names().Locale() {
		t.Fatal("nil annotations")
	}
}

// The group labels follow the locale of the annotations, while a label
// from Options.Strings stays.
func TestGroupLabelsFollowAnnotations(t *testing.T) {
	de, err := emoji.ReadAnnotations(strings.NewReader("@locale de\n"), &emoji.ReadOptions{Parent: emoji.English()})
	if err != nil {
		t.Fatal(err)
	}
	h, area, p := setup(t, &Options{Annotations: de, Strings: Strings{Objects: "Dinge"}})
	p.ShowFor(area)
	h.Frame()
	labels := func() string {
		var l []string
		for _, s := range p.secs {
			l = append(l, s.title)
		}
		return strings.Join(l, "|")
	}
	if got, want := labels(), "Smiley|Person|Flora und Fauna|Essen & Trinken|Reisen und Orte|Aktivitäten|Dinge|Zeichen|Flaggen"; got != want {
		t.Errorf("de: %s\nwant %s", got, want)
	}
	p.SetAnnotations(nil)
	if got, want := labels(), "Smileys & emotion|People & body|Animals & nature|Food & drink|Travel & places|Activities|Dinge|Symbols|Flags"; got != want {
		t.Errorf("en: %s\nwant %s", got, want)
	}
}

// ShowFor hangs the picker from the caret.
func TestShowForAtCaret(t *testing.T) {
	h, area, p := setup(t, nil)
	area.SetText("line one\nline two\nline three")
	area.Select(len(area.Text()), len(area.Text()))
	h.Root().SetFocus(area)
	h.Frame()
	spec, ok := h.TextInput()
	if !ok {
		t.Fatal("no text input")
	}
	p.ShowFor(area)
	h.Frame()
	pr := p.WindowRect()
	bottom := spec.CaretY + spec.CaretH
	if pr.Y < bottom-1 || pr.Y > bottom+12 {
		t.Fatalf("picker top %.1f, caret bottom %.1f", pr.Y, bottom)
	}
}

// Opened from a button, a pick still gives the focus to the target.
func TestShowForFromButton(t *testing.T) {
	area := widget.NewTextArea()
	p := New(&Options{Show: showAll})
	btn := widget.NewButton("Emoji", func() { p.ShowFor(area) })
	h := widgettest.New(t, widget.NewStack(area, btn), &widgettest.Options{Width: 800, Height: 700})
	h.Find(a11y.RoleButton, "Emoji").Click()
	if p.closeFn == nil {
		t.Fatal("not open")
	}
	h.Type("cat")
	h.Press(window.KeyEnter, 0)
	if area.Text() == "" || h.Focused().Widget() != widget.Widget(area) {
		t.Fatalf("text %q, focus on %q", area.Text(), focusedName(h))
	}
}

// The close function of an earlier showing does not close a later one,
// and a showing closed without a pick forgets its target.
func TestStaleCloseAndTarget(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	closeA := p.ShowFor(area)
	h.Frame()
	h.Press(window.KeyEscape, 0)
	if p.closeFn != nil || p.target != nil {
		t.Fatalf("open %v, target %v", p.closeFn != nil, p.target)
	}
	var picks int
	p.OnPick = func(Pick) { picks++ }
	p.ShowAt(area, window.PopupBelow)
	h.Frame()
	closeA()
	if p.closeFn == nil {
		t.Fatal("an old close function closed a later showing")
	}
	h.Type("cat")
	h.Press(window.KeyEnter, 0)
	if picks != 1 || area.Text() != "" {
		t.Fatalf("picks %d, text %q: the old target got the emoji", picks, area.Text())
	}
}

// Two-person emoji show their 25 tone pairs as a 5 by 5 square, the
// base below.
func TestVariantsSquare(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	h.Type("handshake")
	x, y := h.Find(a11y.RoleListItem, "handshake").Center()
	h.RightClick(x, y)
	c, ok := h.Focused().Widget().WidgetBase().Parent().(*chooser)
	if !ok {
		t.Fatalf("focus on %q, not in the variants popover", focusedName(h))
	}
	if c.cols != 5 || len(c.items) != 26 || c.items[25] != emoji.Lookup("\U0001F91D") {
		t.Fatalf("cols %d, %d items, last %v", c.cols, len(c.items), c.items[len(c.items)-1])
	}
	for row := range 5 {
		for col := range 5 {
			// The same tone twice is one modifier: 🤝🏻.
			if got := c.items[row*5+col].Tones(); got[0] != tones[row+1] || got[len(got)-1] != tones[col+1] {
				t.Fatalf("row %d col %d: tones %v", row, col, got)
			}
		}
	}
}

// Closing during a search keeps the place the search began at.
func TestScrollPlaceKeptAcrossSearchAndClose(t *testing.T) {
	h, area, p := setup(t, nil)
	h.Root().SetFocus(area)
	p.ShowFor(area)
	h.Frame()
	p.jump(2)
	h.Frame()
	want := p.secs[2].title
	h.Find(a11y.RoleTextField, "Search emoji").Focus()
	h.Type("cat")
	h.Press(window.KeyEnter, 0) // picks and closes: a recent section comes
	p.ShowFor(area)
	h.Frame()
	if !p.secs[0].recent {
		t.Fatal("no recent section")
	}
	top := p.grid.TopSection()
	if top < 0 || p.secs[top].title != want || p.secs[p.active].title != want {
		t.Fatalf("top %d, active %d after reopening, want %q", top, p.active, want)
	}
}

// ShowFor on a RichEditor opened from a button focuses its text and
// hangs from its caret, and the focus comes back to it after a pick.
func TestRichEditorFromButton(t *testing.T) {
	ed := widget.NewRichEditor(nil)
	p := New(&Options{Show: showAll})
	btn := widget.NewButton("Emoji", func() { p.ShowFor(ed) })
	h := widgettest.New(t, widget.NewStack(ed, btn), &widgettest.Options{Width: 800, Height: 700})
	h.Find(a11y.RoleButton, "Emoji").Click()
	inner, ok := focusable(ed).(widget.TextInputClient)
	if !ok {
		t.Fatal("no text part in the editor")
	}
	spec := inner.TextInputSpec()
	if pr := p.WindowRect(); pr.Y < spec.CaretY+spec.CaretH-1 || pr.Y > spec.CaretY+spec.CaretH+12 {
		t.Fatalf("picker at %.1f, caret bottom %.1f", pr.Y, spec.CaretY+spec.CaretH)
	}
	h.Type("cat")
	h.Press(window.KeyEnter, 0)
	if ed.PlainText() == "" {
		t.Fatal("nothing inserted")
	}
	f := h.Focused().Widget()
	for f != nil && f != widget.Widget(ed) {
		f = f.WidgetBase().Parent()
	}
	if f == nil {
		t.Fatalf("focus on %q, not in the editor", focusedName(h))
	}
}

// wrapper is a widget made of parts that takes no inserts itself.
type wrapper struct {
	widget.Base
	field *widget.TextField
}

func (w *wrapper) Measure(c widget.Constraints) widget.Size {
	return widget.MeasureChild(w.field, c)
}

func (w *wrapper) Arrange() { w.field.WidgetBase().SetRect(w.Bounds()) }

// The pick goes to the part with the caret when the target is not a
// TextInserter.
func TestCompositeTarget(t *testing.T) {
	w := &wrapper{field: widget.NewTextField("")}
	w.SetChildren(w.field)
	h := widgettest.New(t, widget.NewStack(w), &widgettest.Options{Width: 800, Height: 700})
	p := New(&Options{Show: showAll})
	p.ShowFor(w)
	h.Frame()
	h.Type("cat")
	h.Press(window.KeyEnter, 0)
	if w.field.Text() == "" {
		t.Fatal("nothing inserted into the inner field")
	}
}

// A composite with a button before its text part: the text part gets
// the focus and the pick.
func TestCompositeTargetWithButton(t *testing.T) {
	w := &wrapper{field: widget.NewTextField("")}
	btn := widget.NewButton("Bold", nil)
	w.SetChildren(btn, w.field)
	h := widgettest.New(t, widget.NewStack(w), &widgettest.Options{Width: 800, Height: 700})
	p := New(&Options{Show: showAll})
	if focusable(w) != widget.Widget(w.field) {
		t.Fatal("the button was chosen")
	}
	p.ShowFor(w)
	h.Frame()
	h.Type("cat")
	h.Press(window.KeyEnter, 0)
	if w.field.Text() == "" {
		t.Fatal("nothing inserted into the inner field")
	}
}

// typeSink takes typed text but is no text widget.
type typeSink struct {
	widget.Base
	got string
}

func (s *typeSink) Event(e widget.Event) bool {
	if t, ok := e.(*widget.TextEvent); ok {
		s.got += t.Text
		return true
	}
	return false
}

// ShowFor does nothing for a disabled target.
func TestShowForDisabled(t *testing.T) {
	f := widget.NewTextField("")
	h := widgettest.New(t, f, &widgettest.Options{Width: 800, Height: 700})
	f.SetDisabled(true)
	New(&Options{Show: showAll}).ShowFor(f)
	h.Frame()
	if n := len(h.Root().Layers()); n != 0 {
		t.Errorf("%d layers over a disabled field", n)
	}
}

// The focus and the pick go to the right part of a composite: past a
// focusable outer widget and a read-only field, and to a part that only
// takes typed text when there is no text widget.
func TestCompositeTargetParts(t *testing.T) {
	ro := widget.NewTextField("")
	ro.SetReadOnly(true)
	w := &wrapper{field: widget.NewTextField("")}
	w.SetFocusable(true)
	w.SetChildren(ro, w.field)
	if focusable(w) != widget.Widget(w.field) {
		t.Fatal("not the editable field")
	}
	sink := &typeSink{}
	sink.SetFocusable(true)
	w2 := widget.NewStack(sink)
	h := widgettest.New(t, widget.NewStack(w2), &widgettest.Options{Width: 800, Height: 700})
	p := New(&Options{Show: showAll})
	p.ShowFor(w2)
	h.Frame()
	h.Type("cat")
	h.Press(window.KeyEnter, 0)
	if sink.got == "" {
		t.Fatal("the typed-text part got nothing")
	}
}

// A text part swapped while the picker is open gets the pick and the
// focus.
func TestCompositePartSwapped(t *testing.T) {
	w := &wrapper{field: widget.NewTextField("")}
	w.SetChildren(w.field)
	h := widgettest.New(t, widget.NewStack(w), &widgettest.Options{Width: 800, Height: 700})
	p := New(&Options{Show: showAll})
	p.ShowFor(w)
	h.Frame()
	h.Type("cat")
	w.field = widget.NewTextField("")
	w.SetChildren(w.field)
	h.Frame()
	h.Press(window.KeyEnter, 0)
	if w.field.Text() == "" || h.Focused().Widget() != widget.Widget(w.field) {
		t.Fatalf("text %q, focus on %q", w.field.Text(), focusedName(h))
	}
}

// TestNamesLater: a picker that nobody opens doesn't read the names.
func TestNamesLater(t *testing.T) {
	p := New(nil)
	if p.ann != nil {
		t.Error("New took the English names")
	}
	if p.str != New(&Options{Annotations: emoji.English()}).str {
		t.Error("the texts differ from those with the English names")
	}
}
