package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

var comboFruit = []string{"Apple", "Apricot", "Banana", "Blueberry", "Cherry"}

// comboFixture returns a focused combo box of comboFruit in a root,
// with a button after it, recording OnChange calls in got.
func comboFixture(t *testing.T, got *[]string) (*ComboBox, *Root, *Button) {
	t.Helper()
	c := NewComboBox(comboFruit, func(s string) { *got = append(*got, s) })
	c.Label = "Fruit"
	other := NewButton("x", nil)
	r, _ := newTestRoot(t, 400, 400, Column(c, other))
	r.Layout()
	c.Field().Focus()
	return c, r, other
}

func comboShown(c *ComboBox) []string {
	var out []string
	for _, it := range c.field.sug.items {
		out = append(out, it.Text)
	}
	return out
}

func TestComboBoxKeyboard(t *testing.T) {
	var got []string
	c, r, _ := comboFixture(t, &got)
	typeText(r, "ap")
	if !c.IsOpen() {
		t.Fatal("typing did not open the list")
	}
	if s := comboShown(c); len(s) != 2 || s[0] != "Apple" && s[0] != "Apricot" {
		t.Fatalf("filtered to %v", s)
	}
	if c.field.sug.sel != -1 {
		t.Fatal("a row is highlighted before Down")
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0) // stays on the last
	want := comboShown(c)[1]
	press(r, window.KeyEnter, 0)
	if c.IsOpen() || c.Text() != want {
		t.Fatalf("after Enter: open %v, text %q, want %q", c.IsOpen(), c.Text(), want)
	}
	if r.Focus() != Widget(c.field) {
		t.Fatalf("focus %T", r.Focus())
	}
	if len(got) != 2 || got[0] != "ap" || got[1] != want {
		t.Fatalf("OnChange calls %q", got)
	}
	// Free text is kept: Escape closes the list and leaves the text.
	typeText(r, "zz")
	press(r, window.KeyEscape, 0)
	if c.IsOpen() || !strings.HasSuffix(c.Text(), "zz") {
		t.Fatalf("free text: open %v, text %q", c.IsOpen(), c.Text())
	}
	// Alt+Down opens every item with the text's item highlighted.
	c.SetText("Banana")
	press(r, window.KeyDown, window.ModAlt)
	if s := comboShown(c); len(s) != len(comboFruit) || c.field.sug.sel != 2 {
		t.Fatalf("Alt+Down shows %v, sel %d", s, c.field.sug.sel)
	}
	press(r, window.KeyUp, window.ModAlt)
	if c.IsOpen() {
		t.Fatal("Alt+Up left the list open")
	}
	c.Open()
	press(r, window.KeyTab, 0) // the focus moves on and the list closes
	if c.IsOpen() {
		t.Fatal("the list stayed open after Tab")
	}
	if n := len(got); n != 3 {
		t.Fatalf("SetText called OnChange: %q", got)
	}
}

func TestComboBoxSetTextQuiet(t *testing.T) {
	var got []string
	c, _, _ := comboFixture(t, &got)
	c.SetText("Ap")
	if c.IsOpen() || len(got) != 0 {
		t.Fatalf("SetText: open %v, OnChange %q", c.IsOpen(), got)
	}
	v := NewValue("Cherry")
	unbind := c.BindText(v)
	if c.Text() != "Cherry" || len(got) != 0 {
		t.Fatalf("BindText: text %q, OnChange %q", c.Text(), got)
	}
	c.field.Select(0, len(c.Text()))
	typeText(c.root, "B")
	if v.Get() != "B" || len(got) != 1 {
		t.Fatalf("after typing: value %q, OnChange %q", v.Get(), got)
	}
	unbind()
	c.SetItems([]string{"Kiwi"})
	if it := c.Items(); len(it) != 1 || it[0] != "Kiwi" {
		t.Fatalf("Items %v", it)
	}
}

func TestComboBoxMouse(t *testing.T) {
	var got []string
	c, r, other := comboFixture(t, &got)
	o := other.WidgetBase().WindowRect()
	click(r, o.X+o.W/2, o.Y+o.H/2) // the field loses the focus
	a := c.arrow()
	wr := c.WindowRect()
	click(r, wr.X+a.X+a.W/2, wr.Y+a.Y+a.H/2)
	if !c.IsOpen() || r.Focus() != Widget(c.field) {
		t.Fatalf("arrow click: open %v, focus %T", c.IsOpen(), r.Focus())
	}
	click(r, wr.X+a.X+a.W/2, wr.Y+a.Y+a.H/2)
	if c.IsOpen() {
		t.Fatal("a second arrow click left the list open")
	}
	c.Open()
	r.Layout()
	p := c.field.sug.pop
	pr := p.WindowRect()
	if pr.Y < wr.Y+c.field.boxH()-1 {
		t.Fatalf("list at %v, above the field's box %v", pr, wr)
	}
	y := pr.Y + suggestPad + p.rowH()*3.5 // Blueberry
	click(r, pr.X+20, y)
	if c.Text() != "Blueberry" || c.IsOpen() || r.Focus() != Widget(c.field) {
		t.Fatalf("row click: text %q, open %v, focus %T", c.Text(), c.IsOpen(), r.Focus())
	}
	if len(got) != 1 || got[0] != "Blueberry" {
		t.Fatalf("OnChange %q", got)
	}
}

func TestComboBoxAccess(t *testing.T) {
	var got []string
	c, r, _ := comboFixture(t, &got)
	tree := r.AccessTree("t")
	n := tree.Nodes[tree.Focus]
	if n.Role != a11y.RoleComboBox || n.Name != "Fruit" || n.States&a11y.Expanded != 0 || n.States&a11y.Expandable == 0 {
		t.Fatalf("closed: %+v", n)
	}
	press(r, window.KeyDown, 0)
	tree = r.AccessTree("t")
	it := tree.Nodes[tree.Focus]
	if it == nil || it.Role != a11y.RoleListItem || it.Name != "Apple" || it.States&a11y.Selected == 0 {
		t.Fatalf("active descendant %+v", it)
	}
	var box *a11y.Node
	for _, x := range tree.Nodes {
		if x.Role == a11y.RoleComboBox {
			box = x
		}
	}
	if box == nil || box.States&a11y.Expanded == 0 || len(box.Children) != len(comboFruit) {
		t.Fatalf("open combo node %+v", box)
	}
	if p := a11y.Check(tree); len(p) != 0 {
		t.Fatalf("a11y.Check: %v", p)
	}
	// A screen reader's click on an item picks it.
	var key int
	for k, id := range box.Children {
		if tree.Nodes[id].Name == "Cherry" {
			key = suggestKey + k
		}
	}
	if !c.field.AccessRequest(key, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) || c.Text() != "Cherry" {
		t.Fatalf("access click: text %q", c.Text())
	}
}

func TestComboBoxRTL(t *testing.T) {
	var got []string
	c, r, _ := comboFixture(t, &got)
	c.SetDirection(DirRTL)
	r.Layout()
	if a := c.arrow(); a.X != 0 {
		t.Fatalf("RTL arrow at %v", a)
	}
	c.Open()
	r.Layout()
	r.Paint(r.host.(*testHost).Framebuffer())
	if c.field.sug.pop.Direction() != DirRTL {
		t.Fatal("the list is not right to left")
	}
}

// TestSuggestToken is the general form: a mention completes the word
// at the caret, not the whole text.
func TestSuggestToken(t *testing.T) {
	f := NewTextField("")
	people := []string{"joan", "josh", "kim"}
	f.Suggest = func(s string, caret int) []Suggestion {
		at := strings.LastIndexByte(s[:caret], '@')
		if at < 0 || strings.ContainsRune(s[at:caret], ' ') {
			return nil
		}
		var out []Suggestion
		for _, p := range people {
			if strings.HasPrefix(p, s[at+1:caret]) {
				out = append(out, Suggestion{Text: p, Detail: "@" + p, Insert: "@" + p + " ", Start: at, End: caret})
			}
		}
		return out
	}
	changes := 0
	f.OnChange = func(string) { changes++ }
	r, _ := newTestRoot(t, 300, 300, f)
	f.Focus()
	typeText(r, "hi @jo")
	if !f.suggestOpen() || len(f.sug.items) != 2 {
		t.Fatalf("suggestions %v", f.sug.items)
	}
	typeText(r, "s")
	if len(f.sug.items) != 1 {
		t.Fatalf("after s: %v", f.sug.items)
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if f.Text() != "hi @josh " || f.suggestOpen() {
		t.Fatalf("text %q, open %v", f.Text(), f.suggestOpen())
	}
	if s, e := f.Selection(); s != len(f.Text()) || e != s {
		t.Fatalf("caret %d,%d", s, e)
	}
	if changes != 3 {
		t.Fatalf("OnChange called %d times, want 3", changes)
	}
	f.ed.doUndo(false) // the pick is one undo step
	if f.Text() != "hi @jos" {
		t.Fatalf("undo: %q", f.Text())
	}
	// Enter without a highlight submits as usual.
	sub := ""
	f.OnSubmit = func(s string) { sub = s }
	f.SetText("@k")
	if f.suggestOpen() {
		t.Fatal("SetText opened the list")
	}
	press(r, window.KeyDown, window.ModAlt)
	if !f.suggestOpen() {
		t.Fatal("Alt+Down did not open the list")
	}
	press(r, window.KeyEnter, 0)
	if sub != "@k" {
		t.Fatalf("submit %q", sub)
	}
	// Leaving the tree closes the list.
	press(r, window.KeyDown, window.ModAlt)
	r.SetContent(NewLabel("gone"))
	if f.suggestOpen() || len(r.layers) != 0 {
		t.Fatal("the list outlived its field")
	}
}

func TestSuggestBounds(t *testing.T) {
	f := NewTextField("")
	f.Suggest = func(string, int) []Suggestion {
		out := make([]Suggestion, 2000)
		for i := range out {
			out[i] = Suggestion{Text: "x", Start: -5, End: 1 << 30}
		}
		return out
	}
	r, _ := newTestRoot(t, 300, 300, f)
	f.Focus()
	typeText(r, "ab")
	if len(f.sug.items) != maxSuggestions {
		t.Fatalf("kept %d suggestions", len(f.sug.items))
	}
	press(r, window.KeyPageDown, 0)
	press(r, window.KeyPageDown, 0)
	if s := f.sug; s.sel != 14 || s.top != s.sel-suggestRows+1 {
		t.Fatalf("PageDown: sel %d top %d", s.sel, s.top)
	}
	p := f.sug.pop
	p.Event(&PointerEvent{Kind: PointerScroll, Scroll: gfx.Point{Y: 1}})
	press(r, window.KeyEnter, 0)
	if f.Text() != "x" {
		t.Fatalf("clamped range: %q", f.Text())
	}
	f.SetReadOnly(true)
	press(r, window.KeyDown, 0)
	if f.suggestOpen() {
		t.Fatal("a read-only field opened suggestions")
	}
}

// The suggestion list follows its field when the field scrolls.
func TestSuggestFollowsScroll(t *testing.T) {
	f := NewTextField("")
	f.Suggest = func(string, int) []Suggestion { return []Suggestion{{Text: "abc"}} }
	pad := NewSpacer()
	pad.MinH = 600
	sv := NewScrollView(Column(f, pad))
	r, _ := newTestRoot(t, 300, 300, sv)
	r.Layout()
	f.Focus()
	typeText(r, "a")
	if !f.suggestOpen() {
		t.Fatal("no suggestions")
	}
	r.Frame()
	y0 := f.sug.pop.WindowRect().Y
	sv.ScrollTo(gfx.Point{Y: 10})
	r.Frame()
	if y := f.sug.pop.WindowRect().Y; y != y0-10 || f.sug.layer.Anchor != f.boxRect() {
		t.Fatalf("list at y %v after scrolling 10, was %v", y, y0)
	}
}

// TestComboHoverEnter: a suggestion list that opens under a resting
// pointer highlights no row, so Enter takes the typed text (#295).
func TestComboHoverEnter(t *testing.T) {
	var got []string
	c, r, _ := comboFixture(t, &got)
	fr := c.field.WindowRect()
	move(r, fr.X+40, fr.Y+fr.H+50) // the pointer rests where the list will open
	r.Frame()
	typeText(r, "ap") // a paste, or typing: no pointer event follows
	r.Frame()
	if c.field.sug.sel != -1 {
		t.Errorf("row %d highlighted without a pointer move", c.field.sug.sel)
	}
	submitted := ""
	c.field.OnSubmit = func(s string) { submitted = s }
	press(r, window.KeyEnter, 0)
	if c.Text() != "ap" || submitted != "ap" {
		t.Errorf("Enter gave text %q, submitted %q; want the typed \"ap\"", c.Text(), submitted)
	}
}

// TestComboHoverMoveHighlights: once the pointer moves over the open
// list, the row under it is highlighted (#295).
func TestComboHoverMoveHighlights(t *testing.T) {
	var got []string
	c, r, _ := comboFixture(t, &got)
	fr := c.field.WindowRect()
	move(r, fr.X+40, fr.Y+fr.H+50)
	r.Frame()
	typeText(r, "ap")
	r.Frame()
	move(r, fr.X+41, fr.Y+fr.H+50)
	r.Frame()
	if c.field.sug.sel < 0 {
		t.Errorf("no row highlighted after the pointer moved over the list")
	}
}
