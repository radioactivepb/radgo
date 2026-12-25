package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// settingsTestView builds a three-page view and returns it with its
// switches by row label.
func settingsTestView() (*SettingsView, map[string]*Switch) {
	sw := map[string]*Switch{}
	row := func(label, desc string) *SettingsRow {
		s := NewSwitch("", nil)
		sw[label] = s
		return NewSettingsRow(label, desc, s)
	}
	v := NewSettingsView()
	v.AddPage("General", searchIcon,
		NewSettingsSection("Startup",
			row("Open last project", "Reopen the project you had open when you quit."),
			row("Check for updates", ""),
		),
	)
	dark := row("Dark mode", "Use dark colours everywhere.")
	dark.Keywords = []string{"theme", "night"}
	v.AddPage("Appearance", nil,
		NewSettingsSection("Colours", dark),
		NewSettingsSection("Text",
			NewSettingsRow("Font size", "", NewSpinBox(6, 72, 12, 1, nil)),
		),
	)
	v.AddPage("Privacy", nil,
		NewSettingsSection("", row("Send crash reports", "Reports never include your files.")),
	)
	return v, sw
}

// settingsTestShown reports whether w and all its ancestors are shown.
func settingsTestShown(w Widget) bool {
	for ; w != nil; w = w.WidgetBase().Parent() {
		if w.WidgetBase().Hidden() {
			return false
		}
	}
	return true
}

func TestSettingsViewPages(t *testing.T) {
	v, sw := settingsTestView()
	r, _ := newTestRoot(t, 900, 600, v)
	snapshot(t, r, "settings-pages")
	if v.Page() != 0 || !settingsTestShown(sw["Open last project"]) || settingsTestShown(sw["Dark mode"]) {
		t.Fatalf("first page not the only one shown")
	}
	sb := v.sidebar.WindowRect()
	if sb.W != settingsSidebarWidth || sb.X > 20 {
		t.Errorf("sidebar at %+v, want %v wide at the start", sb, settingsSidebarWidth)
	}
	// Control at the end of the row, text at the start.
	row := sw["Open last project"].Parent().(*SettingsRow)
	rr, cr := row.WindowRect(), sw["Open last project"].WindowRect()
	if rr.X+rr.W-(cr.X+cr.W) > 20 || row.title.WindowRect().X > rr.X+20 {
		t.Errorf("row %+v control %+v title %+v: want the control at the end", rr, cr, row.title.WindowRect())
	}
	if rr.W > settingsContentWidth {
		t.Errorf("row %v wide, want at most %v", rr.W, settingsContentWidth)
	}

	var picked []int
	v.OnPageChange = func(i int) { picked = append(picked, i) }
	// Click the second sidebar entry.
	h := v.sidebar.rowH()
	click(r, sb.X+40, sb.Y+h*1.5)
	r.Layout()
	snapshot(t, r, "settings-page2")
	if v.Page() != 1 || len(picked) != 1 || picked[0] != 1 {
		t.Fatalf("page %d, OnPageChange %v; want 1, [1]", v.Page(), picked)
	}
	if settingsTestShown(sw["Open last project"]) || !settingsTestShown(sw["Dark mode"]) {
		t.Errorf("page 2 not shown alone")
	}
	v.SetPage(2)
	if v.Page() != 2 || len(picked) != 1 || !settingsTestShown(sw["Send crash reports"]) {
		t.Errorf("SetPage(2): page %d, OnPageChange %v", v.Page(), picked)
	}
	v.SetPage(9) // ignored
	if v.Page() != 2 {
		t.Errorf("SetPage out of range moved to %d", v.Page())
	}
}

func TestSettingsViewSearch(t *testing.T) {
	v, sw := settingsTestView()
	r, _ := newTestRoot(t, 900, 600, v)

	v.SetQuery("NIGHT")
	r.Layout()
	snapshot(t, r, "settings-search")
	if !settingsTestShown(sw["Dark mode"]) {
		t.Errorf("keyword search did not show Dark mode")
	}
	for _, l := range []string{"Open last project", "Check for updates", "Send crash reports"} {
		if settingsTestShown(sw[l]) {
			t.Errorf("%q shown for query night", l)
		}
	}
	if !v.sidebar.Hidden() && v.sidebar.SelectedIndex() != -1 {
		t.Errorf("sidebar keeps a selection while searching")
	}
	// Words match across fields: the page title and the description.
	v.SetQuery("general  reopen")
	if !settingsTestShown(sw["Open last project"]) || settingsTestShown(sw["Check for updates"]) {
		t.Errorf("multi-word search wrong")
	}
	// A section title matches its rows; rows from several pages show.
	v.SetQuery("o")
	n := 0
	for _, s := range sw {
		if settingsTestShown(s) {
			n++
		}
	}
	if n != len(sw) {
		t.Errorf("query o shows %d of %d rows", n, len(sw))
	}
	v.SetQuery("zzz")
	r.Layout()
	snapshot(t, r, "settings-empty")
	if !settingsTestShown(v.empty) || v.empty.Title() != "No results" {
		t.Errorf("no empty state for a query with no match")
	}
	// Clearing goes back to the current page.
	v.SetQuery("")
	if settingsTestShown(v.empty) || !settingsTestShown(sw["Open last project"]) || settingsTestShown(sw["Dark mode"]) {
		t.Errorf("clearing the query did not restore page 1")
	}
	if v.sidebar.SelectedIndex() != 0 {
		t.Errorf("sidebar selection %d after clearing, want 0", v.sidebar.SelectedIndex())
	}

	// Typing in the field filters (after the delay, or at once on Enter).
	sw["Open last project"].Focus()
	press(r, window.KeyF, window.ModPrimary)
	if r.Focus() != Widget(v.search) {
		t.Fatalf("Primary+F focused %T, want the search field", r.Focus())
	}
	typeText(r, "crash")
	press(r, window.KeyEnter, 0)
	if !settingsTestShown(sw["Send crash reports"]) || settingsTestShown(sw["Open last project"]) {
		t.Errorf("typed query did not filter")
	}
	// Picking a page clears the search.
	v.SetPage(1)
	if v.Query() != "" || !settingsTestShown(sw["Dark mode"]) || settingsTestShown(sw["Send crash reports"]) {
		t.Errorf("SetPage kept the search %q", v.Query())
	}
}

func TestSettingsRowHiddenAndMatches(t *testing.T) {
	v, sw := settingsTestView()
	newTestRoot(t, 900, 600, v)
	row := sw["Check for updates"].Parent().(*SettingsRow)
	row.SetHidden(true)
	if settingsTestShown(row) {
		t.Fatal("SetHidden(true) row shown")
	}
	v.SetQuery("updates")
	if settingsTestShown(row) || !settingsTestShown(v.empty) {
		t.Errorf("app-hidden row found by search")
	}
	v.SetQuery("")
	row.SetHidden(false)
	if !settingsTestShown(row) {
		t.Errorf("SetHidden(false) did not show the row")
	}
	if !row.Matches("STARTUP check") || row.Matches("dark") || !row.Matches("  ") {
		t.Errorf("Matches wrong")
	}
	// Adding rows and sections later takes part in the search.
	late := NewSettingsRow("Late row", "", nil)
	v.Pages()[2].Sections()[0].Add(late)
	v.Pages()[2].Add(NewSettingsSection("Extra", NewSettingsRow("Telemetry", "", nil)))
	v.SetQuery("late")
	if !settingsTestShown(late) {
		t.Errorf("row added later not found")
	}
	if p := v.AddPage("Late page", nil); len(v.pages) != 4 || v.sidebar.Count() != 4 || p.Title() != "Late page" {
		t.Errorf("AddPage after attach: %d pages, sidebar %d", len(v.pages), v.sidebar.Count())
	}
}

func TestSettingsViewOnePageAndRTL(t *testing.T) {
	v := NewSettingsView()
	if v.Page() != -1 {
		t.Errorf("empty view page %d, want -1", v.Page())
	}
	sw := NewSwitch("", nil)
	v.AddPage("Only", nil, NewSettingsSection("S", NewSettingsRow("Thing", "", sw)))
	v.SetDirection(DirRTL)
	r, _ := newTestRoot(t, 600, 400, v)
	snapshot(t, r, "settings-rtl")
	if !v.sidebar.Hidden() {
		t.Errorf("sidebar shown with one page")
	}
	row := sw.Parent().(*SettingsRow)
	if sw.WindowRect().X > row.title.WindowRect().X {
		t.Errorf("RTL: control at %v right of title at %v", sw.WindowRect().X, row.title.WindowRect().X)
	}
}

func TestSettingsViewAccess(t *testing.T) {
	v, sw := settingsTestView()
	r, _ := newTestRoot(t, 900, 600, v)
	r.SetStrings(Strings{SearchSettings: "Einstellungen durchsuchen"})
	tr := r.AccessTree("w")
	var swNode, field, list *a11y.Node
	for _, n := range tr.Nodes {
		switch {
		case n.Role == a11y.RoleToggleButton && n.Name == "Open last project":
			swNode = n
		case n.Role == a11y.RoleTextField:
			field = n
		case n.Role == a11y.RoleList:
			list = n
		}
	}
	if swNode == nil {
		t.Fatal("switch not named by its row")
	}
	if swNode.Description != "Reopen the project you had open when you quit." {
		t.Errorf("switch description %q", swNode.Description)
	}
	if field == nil || field.Name != "Einstellungen durchsuchen" {
		t.Errorf("search field node %+v", field)
	}
	if list == nil || list.Name != "Categories" || len(list.Children) != 3 {
		t.Errorf("sidebar node %+v", list)
	}
	// A control with its own label keeps it.
	own := NewSwitch("", nil)
	own.Label = "Own"
	NewSettingsRow("Row", "", own)
	if own.formLabel != "Row" || own.Label != "Own" {
		t.Errorf("own label changed")
	}
	_ = sw
}

// TestSettingsViewHiddenSectionSearch: a match only inside a section the
// app hid neither shows its page nor hides the "No results" state.
func TestSettingsViewHiddenSectionSearch(t *testing.T) {
	v, _ := settingsTestView()
	newTestRoot(t, 900, 600, v)
	v.Pages()[1].Sections()[0].SetHidden(true) // Colours: Dark mode
	v.SetQuery("dark")
	if !v.Pages()[1].Hidden() || v.empty.Hidden() {
		t.Errorf("page hidden=%v, empty state hidden=%v; want true, false", v.Pages()[1].Hidden(), v.empty.Hidden())
	}
}

// TestSettingsRowDescriptionKeepsOwn: SetDescription, like
// NewSettingsRow, leaves a control's own accessible description alone.
func TestSettingsRowDescriptionKeepsOwn(t *testing.T) {
	own := NewSwitch("", nil)
	own.formDesc = "own"
	r := NewSettingsRow("Row", "first", own)
	r.SetDescription("second")
	if own.formDesc != "own" {
		t.Errorf("own description became %q", own.formDesc)
	}
	sw := NewSwitch("", nil)
	r = NewSettingsRow("Row", "first", sw)
	r.SetDescription("second")
	if sw.formDesc != "second" {
		t.Errorf("row's description not followed: %q", sw.formDesc)
	}
}

// In a right-to-left view the sidebar's titles are at the right, whatever
// their own direction.
func TestSettingsSidebarTitlesAtRight(t *testing.T) {
	for _, title := range []string{"General", "כללי", "عام"} {
		v := NewSettingsView()
		v.AddPage(title, nil)
		v.AddPage("x", nil)
		v.SetDirection(DirRTL)
		r, h := newTestRoot(t, 700, 400, v)
		v.SetPage(1) // the first row unselected: a plain background
		r.Layout()
		row := v.sidebar.WindowRect()
		row.H = v.sidebar.Theme().ControlHeight
		fb := h.Framebuffer()
		r.Paint(fb)
		bg := fb.At(int(row.X+row.W/2), int(row.Y)+4)
		lo, hi := -1, -1
		for x := int(row.X) + 6; x < int(row.X+row.W)-6; x++ {
			for y := int(row.Y) + 6; y < int(row.Y+row.H)-6; y++ {
				if fb.At(x, y) != bg {
					if lo < 0 {
						lo = x
					}
					hi = x
					break
				}
			}
		}
		if lo < 0 || float64(lo)-row.X < row.X+row.W-float64(hi) {
			t.Errorf("%q: drawn at %d..%d in a row from %v to %v", title, lo, hi, row.X, row.X+row.W)
		}
	}
}
