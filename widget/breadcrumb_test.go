package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

func newCrumbRoot(t *testing.T, w int, segs ...string) (*Root, *testHost, *Breadcrumb, *[]int) {
	b := NewBreadcrumb(segs...)
	var picked []int
	b.OnSelect = func(i int) { picked = append(picked, i) }
	r, h := newTestRoot(t, w, 120, Column(b, Grow(box(10, 10), 1)))
	return r, h, b, &picked
}

func TestBreadcrumbClick(t *testing.T) {
	r, _, b, picked := newCrumbRoot(t, 600, "Home", "Documents", "Taxes")
	if b.first != 0 || len(b.xs) != 3 {
		t.Fatalf("first %d xs %v", b.first, b.xs)
	}
	if b.rect.H != r.theme.ControlHeight {
		t.Errorf("height %v", b.rect.H)
	}
	// Segments are in order with room for the arrows between them.
	for i := 1; i < 3; i++ {
		if gap := b.xs[i].X - (b.xs[i-1].X + b.xs[i-1].W); gap != crumbSep {
			t.Errorf("gap before %d: %v", i, gap)
		}
	}
	for i := range 3 {
		clickIn(r, b, b.itemRect(i))
	}
	if !slices.Equal(*picked, []int{0, 1, 2}) {
		t.Errorf("picked %v", *picked)
	}
	// A click on an arrow or the empty part picks nothing.
	click(r, b.WindowRect().X+b.xs[1].X-crumbSep/2, b.WindowRect().Y+5)
	click(r, b.WindowRect().X+590, b.WindowRect().Y+5)
	if len(*picked) != 3 || b.Editing() {
		t.Errorf("picked %v editing %v", *picked, b.Editing())
	}
	// SetSegments replaces them; Segments copies.
	b.SetSegments("a", "b")
	s := b.Segments()
	s[0] = "x"
	if got := b.Segments(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("segments %v", got)
	}
}

func TestBreadcrumbOverflow(t *testing.T) {
	segs := []string{"Home", "Projects", "radui", "widget", "internal", "icons"}
	r, _, b, picked := newCrumbRoot(t, 260, segs...)
	if b.first == 0 {
		t.Fatalf("nothing folded in 260 px: xs %v", b.xs)
	}
	// What shows fits, the last segment is shown, and one more would not
	// fit.
	last := b.xs[len(segs)-1]
	if last.W <= 0 || last.X+last.W > b.rect.W+0.01 {
		t.Errorf("last segment %+v in %v", last, b.rect.W)
	}
	if mr := b.itemRect(crumbMore); mr.X != 0 || mr.W != b.moreW() {
		t.Errorf("more button %+v", mr)
	}
	if b.first > 1 {
		need := b.moreW() + crumbSep
		for i := b.first - 1; i < len(segs); i++ {
			need += b.natural(i) + crumbSep
		}
		if need-crumbSep <= b.rect.W {
			t.Errorf("segment %d would have fitted", b.first-1)
		}
	}
	// The more button lists the folded segments, nearest first.
	clickIn(r, b, b.itemRect(crumbMore))
	r.Layout()
	m, ok := r.Focus().(*menu)
	if !ok {
		t.Fatalf("menu not open: focus %T", r.Focus())
	}
	var labels []string
	for _, it := range m.items {
		labels = append(labels, it.Label)
	}
	want := slices.Clone(segs[:b.first])
	slices.Reverse(want)
	if !slices.Equal(labels, want) {
		t.Errorf("menu %v, want %v", labels, want)
	}
	m.activate(len(m.items) - 1) // the first segment
	if !slices.Equal(*picked, []int{0}) || b.menuOn {
		t.Errorf("menu pick: %v, menu on %v", *picked, b.menuOn)
	}

	// So narrow that only the last segment shows, truncated.
	r2, _, b2, _ := newCrumbRoot(t, 90, "Home", "A very long folder name indeed")
	if b2.first != 1 || b2.xs[1].W >= b2.natural(1) || b2.xs[1].X+b2.xs[1].W > 90.01 {
		t.Errorf("narrow: first %d xs %v natural %v", b2.first, b2.xs, b2.natural(1))
	}
	_ = r2
	// Growing the window unfolds them.
	r.host.(*testHost).w = 800
	r.Handle(window.ResizeEvent{Width: 800, Height: 120})
	r.Layout()
	if b.first != 0 {
		t.Errorf("wide again: first %d", b.first)
	}
}

func TestBreadcrumbKeyboard(t *testing.T) {
	r, _, b, picked := newCrumbRoot(t, 260, "Home", "Projects", "radui", "widget", "internal", "icons")
	b.Focus()
	if b.cursorItem() != 5 {
		t.Fatalf("cursor starts at %d, want the last segment", b.cursorItem())
	}
	press(r, window.KeyEnter, 0)
	press(r, window.KeyLeft, 0)
	press(r, window.KeySpace, 0)
	if !slices.Equal(*picked, []int{5, 4}) {
		t.Errorf("picked %v", *picked)
	}
	press(r, window.KeyHome, 0)
	if b.cursorItem() != crumbMore {
		t.Fatalf("home: cursor %d, want the more button", b.cursorItem())
	}
	press(r, window.KeyLeft, 0) // stays
	press(r, window.KeyRight, 0)
	if b.cursorItem() != b.first {
		t.Errorf("right from more: %d, want %d", b.cursorItem(), b.first)
	}
	press(r, window.KeyLeft, 0)
	press(r, window.KeyEnter, 0)
	if _, ok := r.Focus().(*menu); !ok {
		t.Fatalf("enter on more: focus %T", r.Focus())
	}
	press(r, window.KeyEscape, 0)
	if r.Focus() != b {
		t.Errorf("escape: focus %T, want the bar back", r.Focus())
	}
	press(r, window.KeyEnd, 0)
	if b.cursorItem() != 5 {
		t.Errorf("end: %d", b.cursorItem())
	}
	// Modified arrows are not the bar's.
	if b.Event(&KeyEvent{Key: window.KeyLeft, Pressed: true, Mods: window.ModAlt}) {
		t.Error("alt+left consumed")
	}

	// Right to left, Left moves to the next segment on screen, which is
	// the later one.
	r.SetDirection(DirRTL)
	r.Layout()
	press(r, window.KeyRight, 0)
	if b.cursorItem() != 4 {
		t.Errorf("rtl right: %d, want 4", b.cursorItem())
	}
	press(r, window.KeyLeft, 0)
	if b.cursorItem() != 5 {
		t.Errorf("rtl left: %d, want 5", b.cursorItem())
	}
}

func TestBreadcrumbRTL(t *testing.T) {
	r, h, b, picked := newCrumbRoot(t, 260, "Home", "Projects", "radui", "widget", "internal", "icons")
	b.SetIcon(0, closeIcon)
	ltr := map[int]gfx.Rect{crumbMore: b.itemRect(crumbMore)}
	for i := b.first; i < 6; i++ {
		ltr[i] = b.itemRect(i)
	}
	bg := r.theme.Window
	lo, hi := inkX(frameOf(r, h), b.WindowRect(), bg)
	r.SetDirection(DirRTL)
	r.Layout()
	for i, want := range ltr {
		if got := b.itemRect(i); got != mirrorX(want, b.rect.W) {
			t.Errorf("rtl item %d %+v, want %+v", i, got, mirrorX(want, b.rect.W))
		}
	}
	// The ink is mirrored too: the more button at the right.
	rlo, rhi := inkX(frameOf(r, h), b.WindowRect(), bg)
	W := int(b.WindowRect().W)
	if absInt(rhi-(W-1-lo)) > 2 || rlo < 0 || hi < 0 {
		t.Errorf("rtl ink %d..%d, ltr %d..%d in %d", rlo, rhi, lo, hi, W)
	}
	clickIn(r, b, b.itemRect(5))
	if !slices.Equal(*picked, []int{5}) {
		t.Errorf("rtl click: %v", *picked)
	}
}

func TestBreadcrumbEdit(t *testing.T) {
	r, _, b, _ := newCrumbRoot(t, 600, "home", "josh", "notes")
	var submitted []string
	b.OnSubmit = func(s string) { submitted = append(submitted, s) }
	// Not Editable: the empty part does nothing.
	click(r, b.WindowRect().X+590, b.WindowRect().Y+5)
	if b.Editing() {
		t.Fatal("editing without Editable")
	}
	b.Editable = true
	move(r, b.WindowRect().X+590, b.WindowRect().Y+5)
	if h := r.host.(*testHost); h.cursor != window.CursorText {
		t.Errorf("cursor over the empty part %v, want text", h.cursor)
	}
	click(r, b.WindowRect().X+590, b.WindowRect().Y+5)
	if !b.Editing() || r.Focus() != b.field {
		t.Fatalf("click on the empty part: editing %v focus %T", b.Editing(), r.Focus())
	}
	r.Layout()
	if b.field.rect != b.Bounds() {
		t.Errorf("field %+v in %+v", b.field.rect, b.Bounds())
	}
	if s, e := b.field.Selection(); b.field.Text() != "home/josh/notes" || s != 0 || e != len("home/josh/notes") {
		t.Errorf("field %q selection %d..%d", b.field.Text(), s, e)
	}
	typeText(r, "/tmp")
	press(r, window.KeyEnter, 0)
	if !slices.Equal(submitted, []string{"/tmp"}) || b.Editing() || r.Focus() != b {
		t.Fatalf("enter: submitted %q editing %v focus %T", submitted, b.Editing(), r.Focus())
	}
	if len(b.Children()) != 0 {
		t.Errorf("field left behind: %d children", len(b.Children()))
	}

	// Escape cancels; Primary+L starts editing; EditText supplies the
	// text.
	b.EditText = func() string { return "/home/josh/notes" }
	press(r, window.KeyL, window.ModPrimary)
	if !b.Editing() || b.field.Text() != "/home/josh/notes" {
		t.Fatalf("primary+L: editing %v", b.Editing())
	}
	typeText(r, "x")
	press(r, window.KeyEscape, 0)
	if b.Editing() || r.Focus() != b || len(submitted) != 1 {
		t.Errorf("escape: editing %v focus %T submitted %q", b.Editing(), r.Focus(), submitted)
	}

	// Moving the focus away cancels, and the focus stays where it went.
	other := NewButton("other", nil)
	r.Content().WidgetBase().Add(other)
	r.Layout()
	b.Edit()
	other.Focus()
	if b.Editing() || r.Focus() != other {
		t.Errorf("focus away: editing %v focus %T", b.Editing(), r.Focus())
	}
	// The field's context menu does not end editing; the focus comes
	// back to the field when it closes.
	b.Edit()
	r.Layout()
	fr := b.field.WindowRect()
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: fr.X + 20, Y: fr.Y + 5})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: fr.X + 20, Y: fr.Y + 5})
	if _, ok := r.Focus().(*menu); !ok || !b.Editing() {
		t.Fatalf("context menu: focus %T editing %v", r.Focus(), b.Editing())
	}
	press(r, window.KeyEscape, 0)
	if !b.Editing() || r.Focus() != b.field {
		t.Errorf("after the menu: editing %v focus %T", b.Editing(), r.Focus())
	}
	b.CancelEdit()
	// Tab from the field goes on as from the bar.
	b.Edit()
	press(r, window.KeyTab, 0)
	if b.Editing() || r.Focus() != other {
		t.Errorf("tab away: editing %v focus %T", b.Editing(), r.Focus())
	}
	// CancelEdit keeps the focus on the bar.
	b.Edit()
	b.CancelEdit()
	if b.Editing() || r.Focus() != b {
		t.Errorf("CancelEdit: editing %v focus %T", b.Editing(), r.Focus())
	}
	// A disabled bar does not edit.
	b.SetDisabled(true)
	b.Edit()
	if b.Editing() {
		t.Error("disabled bar edits")
	}
}

// While editing, the field is the Tab stop and focus given to the bar
// goes on to it, also when Edit ran before the bar was in a window.
func TestBreadcrumbEditFocus(t *testing.T) {
	before := NewButton("before", nil)
	b := NewBreadcrumb("home", "josh")
	b.Editable = true
	b.Edit()
	if !b.Editing() || b.Focusable() {
		t.Fatalf("Edit before attach: editing %v, bar focusable %v", b.Editing(), b.Focusable())
	}
	after := NewButton("after", nil)
	r, _ := newTestRoot(t, 600, 200, Column(before, b, after))
	if r.Focus() != nil {
		t.Fatalf("focus %T before any move", r.Focus())
	}
	// Tab reaches the field, not the bar.
	before.Focus()
	press(r, window.KeyTab, 0)
	if r.Focus() != b.field || !b.Editing() {
		t.Fatalf("tab: focus %T editing %v, want the field", r.Focus(), b.Editing())
	}
	// Shift+Tab leaves the field, and editing, for what is before.
	press(r, window.KeyTab, window.ModShift)
	if r.Focus() != before || b.Editing() || !b.Focusable() {
		t.Fatalf("shift+tab: focus %T editing %v bar focusable %v", r.Focus(), b.Editing(), b.Focusable())
	}
	// Focus given to an editing bar goes to its field.
	b.Edit()
	before.Focus()
	b.Edit() // editing already: nothing
	b2 := NewBreadcrumb("x")
	b2.Editable = true
	b2.Edit()
	r.Content().WidgetBase().Add(b2)
	r.Layout()
	r.SetFocus(b2)
	if r.Focus() != b2.field || !b2.Editing() {
		t.Errorf("SetFocus(bar): focus %T editing %v, want its field", r.Focus(), b2.Editing())
	}
	press(r, window.KeyEscape, 0)
	if b2.Editing() || r.Focus() != b2 {
		t.Errorf("escape: editing %v focus %T, want the bar", b2.Editing(), r.Focus())
	}
}

func TestBreadcrumbAccess(t *testing.T) {
	r, _, b, picked := newCrumbRoot(t, 260, "Home", "Projects", "radui", "widget", "internal", "icons")
	b.SetLabel("Location")
	b.MoreLabel = "Show parents"
	tree := r.AccessTree("w")
	g := find(tree, a11y.RoleGroup, "Location")
	if g == nil || len(g.Children) != 1+6-b.first {
		t.Fatalf("group %+v (first %d)\n%s", g, b.first, dump(tree))
	}
	more := tree.Nodes[g.Children[0]]
	if more.Role != a11y.RoleButton || more.Name != "Show parents" || more.States&a11y.HasPopup == 0 {
		t.Errorf("more node %+v", more)
	}
	ln := find(tree, a11y.RoleLink, "widget")
	if ln == nil {
		t.Fatalf("no link for widget\n%s", dump(tree))
	}
	wr := b.WindowRect()
	ir := b.itemRect(3)
	if ln.Bounds != (gfx.Rect{X: wr.X + ir.X, Y: wr.Y + ir.Y, W: ir.W, H: ir.H}) {
		t.Errorf("link bounds %+v, item %+v", ln.Bounds, ir)
	}
	r.HandleAccess(a11y.Request{Node: ln.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if !slices.Equal(*picked, []int{3}) {
		t.Errorf("click request: %v", *picked)
	}
	// Focus requests move the keyboard cursor, which the tree follows.
	r.HandleAccess(a11y.Request{Node: more.ID, Kind: a11y.DoAction, Action: a11y.Focus})
	tree = r.AccessTree("w")
	if r.Focus() != b || tree.Focus != more.ID {
		t.Errorf("focus request: focus %T, tree focus %x want %x", r.Focus(), tree.Focus, more.ID)
	}
	// While editing, the field stands in for the links, named after
	// the bar (#300).
	b.Editable = true
	b.Edit()
	tree = r.AccessTree("w")
	if find(tree, a11y.RoleLink, "widget") != nil || find(tree, a11y.RoleTextField, "Location") == nil {
		t.Errorf("editing tree\n%s", dump(tree))
	}
}

func TestBreadcrumbEmpty(t *testing.T) {
	r, _, b, picked := newCrumbRoot(t, 300)
	b.Focus()
	press(r, window.KeyEnter, 0)
	press(r, window.KeyLeft, 0)
	click(r, b.WindowRect().X+10, b.WindowRect().Y+5)
	if len(*picked) != 0 {
		t.Errorf("empty bar picked %v", *picked)
	}
	tree := r.AccessTree("w")
	if g := find(tree, a11y.RoleGroup, ""); g == nil || len(g.Children) != 0 {
		t.Errorf("empty bar tree\n%s", dump(tree))
	}
	frameOf(r, r.host.(*testHost))
}

// TestBreadcrumbFieldName: the text field of an editing Breadcrumb is
// named by EditLabel, else the bar's Label, else Strings.Location
// (#300).
func TestBreadcrumbFieldName(t *testing.T) {
	for _, c := range []struct{ label, edit, want string }{
		{"Location", "", "Location"},
		{"Path", "Folder path", "Folder path"},
		{"", "", "Location"},
	} {
		bc := NewBreadcrumb("Home", "Documents")
		bc.Editable = true
		bc.Label = c.label
		bc.EditLabel = c.edit
		r, _ := newTestRoot(t, 300, 100, Column(bc))
		r.Frame()
		bc.Edit()
		r.Frame()
		tree := r.AccessTree("t")
		for _, p := range a11y.Check(tree) {
			if c.label != "" { // a bar without a name is flagged on its own
				t.Errorf("%+v while editing: %v", c, p)
			}
		}
		if bc.field == nil || bc.field.Label != c.want {
			t.Errorf("%+v: field name %q, want %q", c, bc.field.Label, c.want)
		}
	}
}
