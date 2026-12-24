package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

func paletteCmds(ran *[]string) []Command {
	run := func(s string) func() { return func() { *ran = append(*ran, s) } }
	return []Command{
		{Title: "Open File", Shortcut: "Primary+O", Run: run("open")},
		{Title: "Save File", Shortcut: "Primary+S", Run: run("save")},
		{Title: "Save All", Run: run("saveall")},
		{Title: "Close Window", Run: run("close"), Disabled: true},
		{Title: "Toggle Sidebar", Run: run("sidebar")},
	}
}

func showPalette(t *testing.T, cmds []Command) (*Root, *CommandPalette) {
	t.Helper()
	p := NewCommandPalette(cmds)
	r, _ := newTestRoot(t, 800, 600, NewLabel("app"))
	r.ShowCommandPalette(p)
	r.Layout()
	return r, p
}

func titles(p *CommandPalette) []string {
	var out []string
	for _, c := range p.Results() {
		out = append(out, c.Title)
	}
	return out
}

func TestPaletteShowsAllInOrder(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	if r.Focus() != p.field {
		t.Fatalf("focus = %T, want the search field", r.Focus())
	}
	want := []string{"Open File", "Save File", "Save All", "Close Window", "Toggle Sidebar"}
	if got := titles(p); !slices.Equal(got, want) {
		t.Fatalf("results = %v, want %v", got, want)
	}
	if p.list.SelectedIndex() != 0 {
		t.Fatalf("selected = %d, want 0", p.list.SelectedIndex())
	}
}

func TestPaletteFilterAndRank(t *testing.T) {
	tests := []struct {
		query string
		first string
		n     int
	}{
		{"", "Open File", 5},
		{"sa", "Save All", 3}, // shorter title first; Save File, Toggle Sidebar also match
		{"tsb", "Toggle Sidebar", 1},
		{"zzz", "", 0},
		{"save a", "Save All", 1},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			var ran []string
			r, p := showPalette(t, paletteCmds(&ran))
			typeText(r, tc.query)
			got := titles(p)
			if len(got) != tc.n {
				t.Fatalf("query %q: %v, want %d results", tc.query, got, tc.n)
			}
			if tc.n > 0 && got[0] != tc.first {
				t.Fatalf("query %q: first = %q, want %q", tc.query, got[0], tc.first)
			}
			if tc.n == 0 && p.empty.Hidden() {
				t.Fatalf("empty message hidden with no results")
			}
			if tc.n > 0 && !p.empty.Hidden() {
				t.Fatalf("empty message shown with results")
			}
		})
	}
}

func TestPaletteHighlightSpans(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	typeText(r, "tsb")
	sp := p.matchSpans(0)
	if len(sp) == 0 {
		t.Fatal("no highlight spans")
	}
	title := p.Results()[0].Title
	var marked string
	for _, s := range sp {
		marked += title[s.Start:s.End]
	}
	if marked == "" || marked[0] != 'T' {
		t.Fatalf("highlighted %q of %q", marked, title)
	}
	snapshot(t, r, "palette")
}

func TestPaletteKeys(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	sel := func() int { return p.list.SelectedIndex() }
	steps := []struct {
		key  window.Key
		want int
	}{
		{window.KeyDown, 1},
		{window.KeyDown, 2},
		{window.KeyUp, 1},
		{window.KeyEnd, 4},
		{window.KeyDown, 0}, // wraps
		{window.KeyUp, 4},   // wraps
		{window.KeyHome, 0},
		{window.KeyPageDown, 4}, // fewer rows than a page: clamps
		{window.KeyPageUp, 0},
	}
	for _, s := range steps {
		press(r, s.key, 0)
		if sel() != s.want {
			t.Fatalf("after key %v selected %d, want %d", s.key, sel(), s.want)
		}
	}
	if r.Focus() != p.field {
		t.Fatal("focus left the field")
	}
}

func TestPalettePageKeysScroll(t *testing.T) {
	var cmds []Command
	for i := 0; i < 50; i++ {
		cmds = append(cmds, Command{Title: "Command " + string(rune('A'+i%26)) + string(rune('a'+i/26))})
	}
	r, p := showPalette(t, cmds)
	p.MaxRows = 5
	p.refilter()
	r.Layout()
	press(r, window.KeyPageDown, 0)
	if got := p.list.SelectedIndex(); got != 4 {
		t.Fatalf("PageDown selected %d, want 4", got)
	}
	press(r, window.KeyEnd, 0)
	if got := p.list.SelectedIndex(); got != 49 {
		t.Fatalf("End selected %d, want 49", got)
	}
	r.Layout()
	if p.list.s.off.Y == 0 {
		t.Fatal("list did not scroll to the last row")
	}
}

func TestPaletteEnterRunsAfterClose(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	closed := false
	p.OnClose = func() { closed = true; ran = append(ran, "onclose") }
	typeText(r, "sf")
	press(r, window.KeyEnter, 0)
	if !slices.Equal(ran, []string{"onclose", "save"}) {
		t.Fatalf("ran = %v, want onclose then save", ran)
	}
	if !closed || p.layer != nil {
		t.Fatal("palette still showing")
	}
}

func TestPaletteDisabledDoesNotRun(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	typeText(r, "close")
	press(r, window.KeyEnter, 0)
	if len(ran) != 0 || p.layer == nil {
		t.Fatalf("disabled command ran or closed palette: %v", ran)
	}
}

func TestPaletteEscapeClosesAndRestoresFocus(t *testing.T) {
	var ran []string
	btn := NewButton("b", nil)
	p := NewCommandPalette(paletteCmds(&ran))
	r, _ := newTestRoot(t, 800, 600, btn)
	r.SetFocus(btn)
	r.ShowCommandPalette(p)
	r.Layout()
	press(r, window.KeyEscape, 0)
	if p.layer != nil || len(ran) != 0 {
		t.Fatal("Escape did not just close the palette")
	}
	if r.Focus() != btn {
		t.Fatalf("focus = %T, want the button back", r.Focus())
	}
}

func TestPaletteClickRunsRow(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	b := p.list.WindowRect()
	h := p.list.rowH()
	click(r, b.X+20, b.Y+h*2+h/2)
	if !slices.Equal(ran, []string{"saveall"}) {
		t.Fatalf("ran = %v, want saveall", ran)
	}
}

func TestPaletteClickOutsideCloses(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	click(r, 5, 590)
	if p.layer != nil {
		t.Fatal("palette still open after outside click")
	}
}

func TestPaletteReopenResetsQuery(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	typeText(r, "zz")
	p.Close()
	r.ShowCommandPalette(p)
	if p.Query() != "" || len(p.Results()) != 5 {
		t.Fatalf("query %q, %d results after reopening", p.Query(), len(p.Results()))
	}
}

func TestPaletteRTL(t *testing.T) {
	var ran []string
	p := NewCommandPalette(paletteCmds(&ran))
	p.SetDirection(DirRTL)
	r, _ := newTestRoot(t, 800, 600, NewLabel("app"))
	r.ShowCommandPalette(p)
	r.Layout()
	typeText(r, "sa")
	r.Layout()
	snapshot(t, r, "palette-rtl")
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if len(ran) != 1 {
		t.Fatalf("ran = %v", ran)
	}
	// Painting must not panic in either direction (the rows use
	// direction-specific text alignment).
	r.ShowCommandPalette(p)
	r.Layout()
	r.Paint(r.host.(*testHost).Framebuffer())
}

func TestPaletteAccess(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	tree := r.AccessTree("t")
	var dlg, list, field *a11y.Node
	items := 0
	for _, n := range tree.Nodes {
		switch n.Role {
		case a11y.RoleDialog:
			dlg = n
		case a11y.RoleList:
			list = n
		case a11y.RoleTextField:
			field = n
		case a11y.RoleListItem:
			items++
		}
	}
	if dlg == nil || dlg.Name != "Command palette" || list == nil || field == nil {
		t.Fatalf("dialog %v list %v field %v", dlg, list, field)
	}
	if items != len(p.hits) {
		t.Fatalf("%d list items, want %d", items, len(p.hits))
	}
}

func TestMenuCommands(t *testing.T) {
	var ran []string
	bar := NewMenuBar().
		AddMenu("File",
			&MenuItem{Label: "Save", Shortcut: "Primary+S", Action: func() { ran = append(ran, "save") }},
			Sep(),
			&MenuItem{Label: "Recent", Submenu: []*MenuItem{{Label: "a.txt", Action: func() {}}}},
			&MenuItem{Label: "Quit", Disabled: true, Action: func() {}},
		).
		AddMenu("Help", &MenuItem{Label: "About"})
	got := bar.Commands()
	var names []string
	for _, c := range got {
		names = append(names, c.Title)
	}
	want := []string{"File: Save", "File: Recent: a.txt", "File: Quit"}
	if !slices.Equal(names, want) {
		t.Fatalf("titles = %v, want %v", names, want)
	}
	if got[0].Shortcut != "Primary+S" || !got[2].Disabled {
		t.Fatalf("shortcut or disabled not copied: %+v", got)
	}
	got[0].Run()
	if len(ran) != 1 {
		t.Fatal("Run not wired to Action")
	}
}

// TestPaletteRowsFollowTheme: the list is MaxRows rows of the theme's row
// height, not of the 28 px a detached list falls back to, both when first
// shown and after the theme changes.
func TestPaletteRowsFollowTheme(t *testing.T) {
	var cmds []Command
	for i := 0; i < 20; i++ {
		cmds = append(cmds, Command{Title: "Command " + string(rune('A'+i))})
	}
	p := NewCommandPalette(cmds)
	r, _ := newTestRoot(t, 800, 600, NewLabel("app"))
	th := *r.Theme()
	th.ControlHeight = 44
	r.SetTheme(&th)
	r.ShowCommandPalette(p)
	r.Layout()
	if want := float64(DefaultPaletteRows) * p.list.rowH(); p.list.Size().H != want {
		t.Fatalf("list height = %v, want %d rows of %v = %v", p.list.Size().H, DefaultPaletteRows, p.list.rowH(), want)
	}
	th2 := th
	th2.ControlHeight = 36
	r.SetTheme(&th2)
	r.Layout()
	if want := float64(DefaultPaletteRows) * p.list.rowH(); p.list.Size().H != want {
		t.Fatalf("after SetTheme: list height = %v, want %v", p.list.Size().H, want)
	}
}

// TestPaletteAccessRows: result items carry the shortcut and the disabled
// state, as menu items do.
func TestPaletteAccessRows(t *testing.T) {
	var ran []string
	r, _ := showPalette(t, paletteCmds(&ran))
	tree := r.AccessTree("t")
	found := map[string]*a11y.Node{}
	for _, n := range tree.Nodes {
		if n.Role == a11y.RoleListItem {
			found[n.Name] = n
		}
	}
	open, cw := found["Open File"], found["Close Window"]
	if open == nil || cw == nil {
		t.Fatalf("items %v", found)
	}
	if open.Description != shortcutText("Primary+O") || open.States&a11y.Disabled != 0 {
		t.Fatalf("Open File: description %q states %v", open.Description, open.States)
	}
	if cw.States&a11y.Disabled == 0 {
		t.Fatalf("Close Window not disabled to screen readers")
	}
}

// TestPaletteAnnouncesSelection: the search field's description follows
// the selected row, so a screen reader hears the arrow keys' target.
func TestPaletteAnnouncesSelection(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	desc := func() string {
		for _, n := range r.AccessTree("t").Nodes {
			if n.Role == a11y.RoleTextField {
				return n.Description
			}
		}
		t.Fatal("no text field node")
		return ""
	}
	if got, want := desc(), "Open File, "+shortcutText("Primary+O"); got != want {
		t.Fatalf("initial description %q, want %q", got, want)
	}
	p.move(1)
	if got, want := desc(), "Save File, "+shortcutText("Primary+S"); got != want {
		t.Fatalf("after move(1): %q, want %q", got, want)
	}
	p.move(2)
	if got := desc(); got != "Save All" {
		t.Fatalf("no shortcut: %q", got)
	}
	p.move(3)
	if got := desc(); got != "Close Window, disabled" {
		t.Fatalf("disabled row: %q", got)
	}
	p.SetQuery("toggle")
	if got := desc(); got != "Toggle Sidebar" {
		t.Fatalf("after query: %q", got)
	}
	p.SetQuery("zzzzqq")
	if got := desc(); got != "" {
		t.Fatalf("no results: %q", got)
	}
}

// Up and Down skip disabled commands (and wrap past them).
func TestPaletteArrowsSkipDisabled(t *testing.T) {
	var ran []string
	_, p := showPalette(t, paletteCmds(&ran)) // "Close Window" (3) is disabled
	sel := func() string { return p.Results()[p.list.SelectedIndex()].Title }
	p.list.Select(2)
	p.key(&KeyEvent{Key: window.KeyDown, Pressed: true})
	if got := sel(); got != "Toggle Sidebar" {
		t.Fatalf("down from Save All = %q, want Toggle Sidebar", got)
	}
	p.key(&KeyEvent{Key: window.KeyUp, Pressed: true})
	if got := sel(); got != "Save All" {
		t.Fatalf("up = %q, want Save All", got)
	}
	all := []Command{{Title: "a", Disabled: true}, {Title: "b", Disabled: true}}
	p.SetCommands(all)
	p.list.Select(0)
	p.key(&KeyEvent{Key: window.KeyDown, Pressed: true}) // must terminate
	if p.list.SelectedIndex() != 0 {
		t.Fatal("moved with every row disabled")
	}
}

// Close with no Root still clears the layer, so the palette can show again.
func TestPaletteCloseDetached(t *testing.T) {
	p := NewCommandPalette(nil)
	p.layer = &Layer{Widget: p}
	p.Close()
	if p.layer != nil {
		t.Fatal("layer kept after Close with no Root")
	}
}

// Shortening Commands without SetCommands must not panic.
func TestPaletteShortenedCommandsNoPanic(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	p.Commands = p.Commands[:1]
	if n := len(p.Results()); n != 1 {
		t.Fatalf("Results = %d, want 1", n)
	}
	_ = p.rowText(4)
	_ = p.matchSpans(4)
	p.accessRow(4, &a11y.Node{})
	p.run(4)
	p.announceSelection()
	r.Layout()
	r.Frame() // paints every row
}

func TestPalettePlaceholder(t *testing.T) {
	var ran []string
	r, p := showPalette(t, paletteCmds(&ran))
	def := p.field.Placeholder
	p.Close()
	p.Placeholder = "Go to symbol"
	r.ShowCommandPalette(p)
	if p.field.Placeholder != "Go to symbol" {
		t.Errorf("placeholder %q", p.field.Placeholder)
	}
	p.stringsChanged() // a change of language keeps it
	if p.field.Placeholder != "Go to symbol" || def == "" {
		t.Errorf("placeholder %q, default %q", p.field.Placeholder, def)
	}
}
