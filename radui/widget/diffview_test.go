package widget

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/diff"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

const diffViewOld = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n" +
	"\nfunc a() {}\nfunc b() {}\nfunc c() {}\nfunc d() {}\nfunc e() {}\nfunc f() {}\nfunc g() {}\n" +
	"func h() {}\nfunc i() {}\n// end\n"

const diffViewNew = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello, world\")\n\tfmt.Println(\"bye\")\n}\n" +
	"\nfunc a() {}\nfunc b() {}\nfunc c() {}\nfunc d() {}\nfunc e() {}\nfunc f() {}\nfunc g() {}\n" +
	"func h() {}\n// end\n"

// diffViewSetup shows the two test texts in a 600x300 window.
func diffViewSetup(t *testing.T) (*DiffView, *Root) {
	t.Helper()
	d := NewDiffView()
	if err := d.SetTexts(diffViewOld, diffViewNew, nil); err != nil {
		t.Fatal(err)
	}
	r, _ := newTestRoot(t, 600, 300, d)
	return d, r
}

// diffViewRowPoint is a window point on row i, at x within the view.
func diffViewRowPoint(d *DiffView, i int, x float64) (float64, float64) {
	wr := d.WindowRect()
	return wr.X + x, wr.Y + d.rowY(i) + d.lineH()/2
}

func diffViewClick(r *Root, x, y float64, btn window.Button, mods window.Mods) {
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: btn, Pressed: true, X: x, Y: y, Mods: mods})
	r.Handle(window.ButtonEvent{Button: btn, Pressed: false, X: x, Y: y, Mods: mods})
}

// diffViewRowOf returns the first row showing a line whose text starts
// with prefix (on either side), or -1.
func diffViewRowOf(d *DiffView, prefix string) int {
	for i, r := range d.rows {
		for _, x := range [2]int{r.a, r.b} {
			if !r.header && x >= 0 && strings.HasPrefix(d.hunks[r.hunk].lines[x].text, prefix) {
				return i
			}
		}
	}
	return -1
}

func TestDiffViewUnifiedRows(t *testing.T) {
	d, _ := diffViewSetup(t)
	fp := d.FilePatch()
	if fp == nil || len(fp.Hunks) != 2 {
		t.Fatalf("hunks = %v", fp)
	}
	// Header, then every hunk line, per hunk.
	want := 0
	for _, h := range fp.Hunks {
		want += 1 + len(h.Lines)
	}
	if len(d.rows) != want {
		t.Fatalf("rows = %d, want %d", len(d.rows), want)
	}
	if n := d.ChangeCount(); n != 2 {
		t.Fatalf("ChangeCount = %d, want 2", n)
	}
	if h := d.hunks[0].header; h != "@@ -3,7 +3,8 @@" {
		t.Fatalf("header = %q", h)
	}
	// The replaced Println line: only the changed words are marked.
	var del, ins *diffShown
	for i := range d.hunks[0].lines {
		l := d.lineWords(diffKey{0, i})
		if strings.Contains(l.text, "hello") && l.op == diff.Delete {
			del = l
		}
		if strings.Contains(l.text, "hello, world") && l.op == diff.Insert {
			ins = l
		}
	}
	if del == nil || ins == nil {
		t.Fatal("replaced line not found")
	}
	if del.oldNo != 6 || del.newNo != 0 || ins.newNo != 6 || ins.oldNo != 0 {
		t.Fatalf("numbers: old %d/%d new %d/%d", del.oldNo, del.newNo, ins.oldNo, ins.newNo)
	}
	var got []string
	for _, w := range ins.words {
		got = append(got, ins.shown[w[0]:w[1]])
	}
	if strings.Join(got, "") != ", world" {
		t.Fatalf("inserted words = %q, want \", world\"", got)
	}
	if ins.wholeChange || del.wholeChange {
		t.Fatal("a line with words in common is tinted whole")
	}
}

func TestDiffViewWholeLineChange(t *testing.T) {
	d := NewDiffView()
	if err := d.SetTexts("alpha beta\n", "gamma delta\n", nil); err != nil {
		t.Fatal(err)
	}
	d.lineWords(diffKey{0, 1})
	ls := d.hunks[0].lines
	if len(ls) != 2 || !ls[0].wholeChange || !ls[1].wholeChange || ls[0].words != nil {
		t.Fatalf("lines = %+v", ls)
	}
}

func TestDiffViewSideBySideRows(t *testing.T) {
	d, r := diffViewSetup(t)
	d.SetSideBySide(true)
	r.Layout()
	if !d.SideBySide() {
		t.Fatal("SideBySide false")
	}
	// The replaced line sits beside its replacement; the added line has
	// an empty left side.
	i := diffViewRowOf(d, "\tfmt.Println(\"hello\")")
	if i < 0 {
		t.Fatal("row not found")
	}
	row := d.rows[i]
	if row.a < 0 || row.b < 0 || d.hunks[row.hunk].lines[row.b].text != "\tfmt.Println(\"hello, world\")\n" {
		t.Fatalf("row = %+v", row)
	}
	next := d.rows[i+1]
	if next.a != -1 || next.b < 0 || !strings.Contains(d.hunks[next.hunk].lines[next.b].text, "bye") {
		t.Fatalf("next row = %+v", next)
	}
	// The removed func i() has an empty right side.
	j := diffViewRowOf(d, "func i()")
	if d.rows[j].b != -1 {
		t.Fatalf("removed row = %+v", d.rows[j])
	}
	if n := d.ChangeCount(); n != 2 {
		t.Fatalf("ChangeCount = %d", n)
	}
	// Equal lines fill both sides with the same line.
	k := diffViewRowOf(d, "func main")
	if d.rows[k].a != d.rows[k].b {
		t.Fatalf("context row = %+v", d.rows[k])
	}
	d.SetSideBySide(false)
	if d.rows[i].b != -1 && !d.rows[i].header {
		t.Fatalf("unified row has a right side: %+v", d.rows[i])
	}
}

func TestDiffViewNavigation(t *testing.T) {
	d := NewDiffView()
	var a, b strings.Builder
	for i := range 400 {
		line := "line " + strings.Repeat("x", i%7) + "\n"
		a.WriteString(line)
		if i%100 == 50 {
			b.WriteString("changed\n")
		} else {
			b.WriteString(line)
		}
	}
	if err := d.SetTexts(a.String(), b.String(), &diff.UnifiedOptions{Context: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	r, _ := newTestRoot(t, 600, 300, d)
	r.SetFocus(d)
	if d.ChangeCount() != 4 || d.CurrentChange() != -1 {
		t.Fatalf("changes %d current %d", d.ChangeCount(), d.CurrentChange())
	}
	for want := range 4 {
		press(r, window.KeyDown, window.ModAlt)
		if d.CurrentChange() != want {
			t.Fatalf("after %d Alt+Down: current %d", want+1, d.CurrentChange())
		}
		if !d.changeShown(want) {
			t.Fatalf("change %d not in view (offset %v)", want, d.s.off)
		}
	}
	snapshot(t, r, "diffview-map")
	if d.NextChange() {
		t.Fatal("NextChange past the last change")
	}
	press(r, window.KeyF7, window.ModShift)
	if d.CurrentChange() != 2 {
		t.Fatalf("Shift+F7: current %d", d.CurrentChange())
	}
	// Scrolled back to the top, the next change is the first again.
	d.s.setOffset(gfx.Point{})
	if !d.NextChange() || d.CurrentChange() != 0 {
		t.Fatalf("from the top: current %d", d.CurrentChange())
	}
	// The current change survives a switch of view.
	d.SetCurrentChange(3)
	d.SetSideBySide(true)
	if d.CurrentChange() != 3 {
		t.Fatalf("after side by side: current %d", d.CurrentChange())
	}
	d.SetCurrentChange(9)
	if d.CurrentChange() != -1 {
		t.Fatal("SetCurrentChange out of range kept a change")
	}
}

func TestDiffViewSelection(t *testing.T) {
	d, r := diffViewSetup(t)
	calls := 0
	d.OnSelect = func() { calls++ }
	i := diffViewRowOf(d, "\tfmt.Println(\"hello\")")
	x, y := diffViewRowPoint(d, i, 300)
	diffViewClick(r, x, y, window.ButtonLeft, 0)
	sel := d.SelectedLines()
	if len(sel) != 1 || sel[0].Op != diff.Delete || sel[0].OldLine != 6 || calls != 1 {
		t.Fatalf("after click: %+v, calls %d", sel, calls)
	}
	// Shift+click two rows down: the deleted, the added and the bye line.
	x, y = diffViewRowPoint(d, i+2, 300)
	diffViewClick(r, x, y, window.ButtonLeft, window.ModShift)
	sel = d.SelectedLines()
	if len(sel) != 3 || calls != 2 {
		t.Fatalf("after shift click: %d lines, calls %d", len(sel), calls)
	}
	// Ctrl+click takes one away.
	x, y = diffViewRowPoint(d, i+1, 300)
	diffViewClick(r, x, y, window.ButtonLeft, window.ModPrimary)
	if sel = d.SelectedLines(); len(sel) != 2 || calls != 3 {
		t.Fatalf("after ctrl click: %d lines, calls %d", len(sel), calls)
	}
	// A click on a context line clears.
	x, y = diffViewRowPoint(d, diffViewRowOf(d, "func main"), 300)
	diffViewClick(r, x, y, window.ButtonLeft, 0)
	if len(d.SelectedLines()) != 0 || calls != 4 {
		t.Fatalf("after context click: %v, calls %d", d.SelectedLines(), calls)
	}
	// The program's calls do not report.
	d.SelectLines([]DiffLine{{Hunk: 0, Index: d.rows[i].a}, {Hunk: 0, Index: 0}})
	if got := d.SelectedLines(); len(got) != 1 || calls != 4 {
		t.Fatalf("SelectLines: %v, calls %d", got, calls)
	}
	d.ClearSelection()
	if len(d.SelectedLines()) != 0 || calls != 4 {
		t.Fatal("ClearSelection")
	}
}

func TestDiffViewSideBySideClickSide(t *testing.T) {
	d, r := diffViewSetup(t)
	d.SetSideBySide(true)
	r.Layout()
	i := diffViewRowOf(d, "\tfmt.Println(\"hello\")")
	x, y := diffViewRowPoint(d, i, d.paneW()+100)
	diffViewClick(r, x, y, window.ButtonLeft, 0)
	sel := d.SelectedLines()
	if len(sel) != 1 || sel[0].Op != diff.Insert {
		t.Fatalf("right side click: %+v", sel)
	}
	x, y = diffViewRowPoint(d, i, 100)
	diffViewClick(r, x, y, window.ButtonLeft, 0)
	if sel = d.SelectedLines(); len(sel) != 1 || sel[0].Op != diff.Delete {
		t.Fatalf("left side click: %+v", sel)
	}
}

func TestDiffViewHunkButtons(t *testing.T) {
	d, r := diffViewSetup(t)
	var got []DiffLine
	runs := 0
	d.HunkActions = []DiffAction{
		{Label: "Stage", Run: func(l []DiffLine) { got, runs = l, runs+1 }},
		{Label: "Revert", Run: func([]DiffLine) { t.Fatal("Revert ran") }},
	}
	r.Layout()
	// The second hunk's header row.
	hdr := -1
	for i, row := range d.rows {
		if row.header && row.hunk == 1 {
			hdr = i
		}
	}
	bs := d.buttons(hdr)
	if len(bs) != 2 || bs[0].X >= bs[1].X {
		t.Fatalf("buttons = %v", bs)
	}
	wr := d.WindowRect()
	c := gfx.Point{X: bs[0].X + bs[0].W/2, Y: bs[0].Y + bs[0].H/2}
	diffViewClick(r, wr.X+c.X, wr.Y+c.Y, window.ButtonLeft, 0)
	if runs != 1 || len(got) != 1 || got[0].Hunk != 1 || got[0].Op != diff.Delete || !strings.HasPrefix(got[0].Text, "func i()") {
		t.Fatalf("Stage got %+v (runs %d)", got, runs)
	}
	// A press that leaves the button before the release does nothing.
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: wr.X + c.X, Y: wr.Y + c.Y})
	move(r, wr.X+5, wr.Y+c.Y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: wr.X + 5, Y: wr.Y + c.Y})
	if runs != 1 {
		t.Fatal("Stage ran on a release off the button")
	}
}

func TestDiffViewMenu(t *testing.T) {
	d, r := diffViewSetup(t)
	var lineGot, hunkGot []DiffLine
	d.LineActions = []DiffAction{{Label: "Stage Lines", Run: func(l []DiffLine) { lineGot = l }}}
	d.HunkActions = []DiffAction{{Label: "Stage Hunk", Run: func(l []DiffLine) { hunkGot = l }}}
	r.Layout()
	// Nothing selected and no current change: the line action is off.
	items := d.Menu()
	if len(items) != 3 || items[0].Label != "Stage Lines" || !items[0].Disabled || items[2].Label != "Copy" {
		t.Fatalf("menu = %+v", diffViewLabels(items))
	}
	// Right click on a changed line selects it and offers both.
	i := diffViewRowOf(d, "\tfmt.Println(\"bye\")")
	x, y := diffViewRowPoint(d, i, 300)
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: x, Y: y})
	items = d.Menu()
	if got := diffViewLabels(items); !reflect.DeepEqual(got, []string{"Stage Lines", "-", "Stage Hunk", "-", "Copy"}) {
		t.Fatalf("menu = %v", got)
	}
	items[0].Action()
	items[2].Action()
	if len(lineGot) != 1 || lineGot[0].NewLine != 7 {
		t.Fatalf("line action got %+v", lineGot)
	}
	if len(hunkGot) != 3 || hunkGot[0].Hunk != 0 {
		t.Fatalf("hunk action got %+v", hunkGot)
	}
	items[4].Action()
	if c := r.Clipboard(); c != "\tfmt.Println(\"bye\")\n" {
		t.Fatalf("clipboard = %q", c)
	}
	// Without a selection, line actions take the current change.
	d.ClearSelection()
	d.SetCurrentChange(0)
	d.Menu()[0].Action()
	if len(lineGot) != 3 {
		t.Fatalf("current change lines = %+v", lineGot)
	}
}

// A left click names no hunk for the menu: after one on hunk 0, the
// keyboard's current change in hunk 1 is what the hunk actions get.
func TestDiffViewMenuHunkFollowsCurrentChange(t *testing.T) {
	d, r := diffViewSetup(t)
	var hunkGot []DiffLine
	d.HunkActions = []DiffAction{{Label: "Stage Hunk", Run: func(l []DiffLine) { hunkGot = l }}}
	r.Layout()
	runHunk := func() {
		t.Helper()
		hunkGot = nil
		for _, it := range d.Menu() {
			if it.Label == "Stage Hunk" {
				it.Action()
				return
			}
		}
		t.Fatalf("no Stage Hunk in %v", diffViewLabels(d.Menu()))
	}
	x, y := diffViewRowPoint(d, diffViewRowOf(d, "\tfmt.Println(\"bye\")"), 300)
	diffViewClick(r, x, y, window.ButtonLeft, 0)
	r.SetFocus(d)
	press(r, window.KeyEscape, 0)
	d.SetCurrentChange(1)
	runHunk()
	if len(hunkGot) == 0 || hunkGot[0].Hunk != 1 {
		t.Fatalf("after a left click and F7 the hunk action got %+v, want hunk 1", hunkGot)
	}
	// A right click names its hunk, until the current change moves.
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: x, Y: y})
	runHunk()
	if len(hunkGot) == 0 || hunkGot[0].Hunk != 0 {
		t.Fatalf("after a right click the hunk action got %+v, want hunk 0", hunkGot)
	}
	d.PrevChange()
	d.NextChange()
	runHunk()
	if len(hunkGot) == 0 || hunkGot[0].Hunk != d.rows[d.changes[d.CurrentChange()].first].hunk {
		t.Fatalf("after stepping the hunk action got %+v", hunkGot)
	}
}

func diffViewLabels(items []*MenuItem) []string {
	var out []string
	for _, it := range items {
		if it.Separator {
			out = append(out, "-")
		} else {
			out = append(out, it.Label)
		}
	}
	return out
}

// diffViewStyler records the text it is given and colours every line.
type diffViewStyler struct {
	text  string
	asked map[int]string
}

func (s *diffViewStyler) TextChanged(start, end int, text string) {
	s.text = s.text[:start] + text + s.text[end:]
}
func (s *diffViewStyler) ResetText(text string) { s.text = text }
func (s *diffViewStyler) StyleLine(i int, line string) []TextStyle {
	if s.asked == nil {
		s.asked = map[int]string{}
	}
	s.asked[i] = line
	return []TextStyle{{Start: 0, End: len(line), Color: gfx.RGB(200, 0, 0)}}
}

func TestDiffViewSetPatchStylers(t *testing.T) {
	p, err := diff.Parse([]byte("diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -10,3 +10,3 @@ func f()\n a\n-b\n+B\n c\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := NewDiffView()
	o, n := &diffViewStyler{}, &diffViewStyler{}
	d.SetStylers(o, n)
	d.SetPatch(p.Files[0])
	// Each version rebuilt from the hunk's lines, one blank line for
	// the nine lines left out before it.
	if want := "\na\nb\nc\n"; o.text != want {
		t.Fatalf("old text = %q", o.text)
	}
	if want := "\na\nB\nc\n"; n.text != want {
		t.Fatalf("new text = %q", n.text)
	}
	if h := d.hunks[0].header; h != "@@ -10,3 +10,3 @@ func f()" {
		t.Fatalf("header = %q", h)
	}
	r, host := newTestRoot(t, 500, 200, d)
	r.Paint(host.Framebuffer())
	if o.asked[2] != "b" || n.asked[2] != "B" || n.asked[1] != "a" {
		t.Fatalf("asked old %v new %v", o.asked, n.asked)
	}
	d.SetSideBySide(true)
	r.Layout()
	r.Paint(host.Framebuffer())
	snapshot(t, r, "diffview-side")
	d.SetPatch(nil)
	if d.FilePatch() != nil || len(d.rows) != 0 || d.ChangeCount() != 0 {
		t.Fatal("SetPatch(nil) left rows")
	}
	r.Layout()
	r.Paint(host.Framebuffer())
}

// TestDiffPatchAlloc: the texts SetPatch builds for the stylers are as
// small as the patch, whatever its line numbers (#317).
func TestDiffPatchAlloc(t *testing.T) {
	src := "--- a/f\n+++ b/f\n@@ -50000000 +50000000 @@\n-a\n+b\n"
	p, err := diff.Parse([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := NewDiffView()
	d.SetPatch(p.Files[0])
	if n := len(d.oldText) + len(d.newText); n > 1<<20 {
		t.Fatalf("SetPatch keeps %d bytes for a %d byte patch", n, len(src))
	}
}

// TestDiffViewSetPatchIndexes: with several hunks, lines that follow on
// across hunks are not split, gaps become one blank line, and every
// line is styled by its index in the rebuilt text (#317).
func TestDiffViewSetPatchIndexes(t *testing.T) {
	src := "--- a/f\n+++ b/f\n" +
		"@@ -1,2 +1,2 @@\n x\n-y\n+Y\n" +
		"@@ -3,1 +3,2 @@\n z\n+n\n" + // follows on: no blank line
		"@@ -1000000,2 +1001,1 @@\n p\n-q\n"
	p, err := diff.Parse([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := NewDiffView()
	o, n := &diffViewStyler{}, &diffViewStyler{}
	d.SetStylers(o, n)
	d.SetPatch(p.Files[0])
	if want := "x\ny\nz\n\np\nq\n"; o.text != want {
		t.Fatalf("old text = %q", o.text)
	}
	if want := "x\nY\nz\nn\n\np\n"; n.text != want {
		t.Fatalf("new text = %q", n.text)
	}
	r, host := newTestRoot(t, 500, 400, d)
	r.Paint(host.Framebuffer())
	wantO := map[int]string{1: "y", 5: "q"}
	wantN := map[int]string{0: "x", 1: "Y", 2: "z", 3: "n", 5: "p"}
	if !reflect.DeepEqual(o.asked, wantO) || !reflect.DeepEqual(n.asked, wantN) {
		t.Fatalf("asked old %v new %v", o.asked, n.asked)
	}
	if got := d.lastShownLines(); got != [2]int{5, 5} {
		t.Fatalf("lastShownLines = %v", got)
	}
}

func TestDiffViewLongLine(t *testing.T) {
	long := strings.Repeat("é", DiffMaxLineBytes) // 2 bytes each
	d := NewDiffView()
	if err := d.SetTexts("x\n", long+"\n", nil); err != nil {
		t.Fatal(err)
	}
	var ins diffShown
	for _, l := range d.hunks[0].lines {
		if l.op == diff.Insert {
			ins = l
		}
	}
	if len(ins.shown) > DiffMaxLineBytes+len("…") || !strings.HasSuffix(ins.shown, "…") {
		t.Fatalf("shown %d bytes", len(ins.shown))
	}
	if ins.text != long+"\n" {
		t.Fatal("the line's text was cut")
	}
	r, host := newTestRoot(t, 500, 200, d)
	r.Paint(host.Framebuffer())
	if d.s.content.W <= d.s.view.W {
		t.Fatal("a long line does not scroll sideways")
	}
}

func TestDiffViewPaintAndAccess(t *testing.T) {
	d, r := diffViewSetup(t)
	d.HunkActions = []DiffAction{{Label: "Stage"}}
	host := r.host.(*testHost)
	r.Paint(host.Framebuffer())
	snapshot(t, r, "diffview-unified")
	tr := r.AccessTree("Diff")
	var list *a11y.Node
	var added, removed, headers int
	for _, n := range tr.Nodes {
		switch {
		case n.Role == a11y.RoleList:
			list = n
		case n.Role == a11y.RoleListItem && n.Description == "Added":
			added++
		case n.Role == a11y.RoleListItem && n.Description == "Removed":
			removed++
		case n.Role == a11y.RoleListItem && strings.HasPrefix(n.Name, "@@"):
			headers++
		}
	}
	if list == nil || list.Name != "Differences" {
		t.Fatalf("list node %+v", list)
	}
	if added != 2 || removed != 2 || headers != 2 {
		t.Fatalf("added %d removed %d headers %d", added, removed, headers)
	}
	// An assistive click selects the line.
	i := diffViewRowOf(d, "func i()")
	key := d.accessKey(d.rows[i].hunk, d.rows[i].a)
	if got := d.accessLine(key); got != (diffKey{d.rows[i].hunk, d.rows[i].a}) {
		t.Fatalf("accessLine(%d) = %v", key, got)
	}
	if !d.AccessRequest(key, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) || len(d.SelectedLines()) != 1 {
		t.Fatal("AccessRequest did not select")
	}
	if d.AccessRequest(d.accessKey(0, -1), a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) {
		t.Fatal("AccessRequest on a header handled")
	}
	d.SetSideBySide(true)
	r.Layout()
	r.Paint(host.Framebuffer())
	r.AccessTree("Diff")
	// Escape clears the selection.
	r.SetFocus(d)
	press(r, window.KeyEscape, 0)
	if len(d.SelectedLines()) != 0 {
		t.Fatal("Escape kept the selection")
	}
}

func TestDiffViewErrors(t *testing.T) {
	d := NewDiffView()
	if err := d.SetTexts("a\n", "b\n", nil); err != nil {
		t.Fatal(err)
	}
	before := d.FilePatch()
	err := d.SetTexts(strings.Repeat("a\n", 10), "b\n", &diff.UnifiedOptions{Options: diff.Options{MaxElements: 5}})
	if err == nil || d.FilePatch() != before {
		t.Fatalf("err %v, patch replaced", err)
	}
	// Equal texts: no hunks.
	if err := d.SetTexts("same\n", "same\n", nil); err != nil || len(d.rows) != 0 {
		t.Fatalf("equal texts: %v, %d rows", err, len(d.rows))
	}
}

// diffViewLazy is a LazyStyler that styles lines in order.
type diffViewLazy struct {
	diffViewStyler
	done int
}

func (s *diffViewLazy) StyledLines() int { return s.done }
func (s *diffViewLazy) Advance(n int) bool {
	s.done += n
	return s.done >= strings.Count(s.text, "\n")
}

func TestDiffViewLazyStyler(t *testing.T) {
	var a, b strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&a, "var x%d = %d\n", i, i)
		if i == 2900 {
			b.WriteString("var changed = 1\n")
		} else {
			fmt.Fprintf(&b, "var x%d = %d\n", i, i)
		}
	}
	d := NewDiffView()
	oh, nh := &diffViewLazy{}, &diffViewLazy{}
	d.SetStylers(oh, nh)
	if err := d.SetTexts(a.String(), b.String(), nil); err != nil {
		t.Fatal(err)
	}
	r, host := newTestRoot(t, 600, 300, d)
	r.Paint(host.Framebuffer())
	// The lines near 2900 are past the stylers' lookahead: shown plain,
	// then styled between frames.
	if !d.lazyShown || d.idleStop == nil || len(nh.asked) != 0 {
		t.Fatalf("far lines were not left for idle styling (asked %v)", nh.asked)
	}
	for k := 0; d.idleStop != nil && k < 1000; k++ {
		r.runTimers(time.Now().Add(time.Hour))
	}
	if oh.StyledLines()+lazyLookahead <= 2900 || nh.StyledLines()+lazyLookahead <= 2900 {
		t.Fatalf("styled %d and %d lines", oh.StyledLines(), nh.StyledLines())
	}
	r.Paint(host.Framebuffer())
	if d.lazyShown || nh.asked[2900] != "var changed = 1" {
		t.Fatalf("lines still plain after idle styling: %v", nh.asked)
	}
}

func TestDiffViewDetached(t *testing.T) {
	d := NewDiffView()
	if d.NextChange() || d.PrevChange() || len(d.SelectedLines()) != 0 {
		t.Fatal("an empty view has changes or lines")
	}
	if err := d.SetTexts("a\nb\n", "a\nc\n", nil); err != nil {
		t.Fatal(err)
	}
	d.SetSideBySide(true)
	if !d.NextChange() || d.CurrentChange() != 0 || d.PrevChange() {
		t.Fatalf("detached navigation: current %d", d.CurrentChange())
	}
	if items := d.Menu(); len(items) != 1 || items[0].Label != "Copy" {
		t.Fatalf("menu %v", diffViewLabels(items))
	}
	d.Copy() // no root: nothing to do
}

// Word diffs run only for painted lines, each within diffWordWork: a
// diff of many long replaced lines is shown at once, and a pair whose
// word diff runs out of work is tinted whole.
func TestDiffViewWordDiffBounded(t *testing.T) {
	const n = 2000
	var o, w strings.Builder
	for i := range n {
		// Lines of one-letter words in different orders: many matches,
		// many differences, the costly case for Myers.
		for j := range 900 {
			o.WriteByte("ab"[(i+j*j)%2])
			o.WriteByte(' ')
			w.WriteByte("ab"[(i+j*j*j/3)%2])
			w.WriteByte(' ')
		}
		o.WriteByte('\n')
		w.WriteByte('\n')
	}
	d := NewDiffView()
	start := time.Now()
	if err := d.SetTexts(o.String(), w.String(), nil); err != nil {
		t.Fatal(err)
	}
	for _, h := range d.hunks {
		for _, l := range h.lines {
			if l.wordsDone {
				t.Fatal("SetTexts ran a word diff")
			}
		}
	}
	r, _ := newTestRoot(t, 600, 300, d)
	r.Paint(r.host.(*testHost).Framebuffer())
	done := 0
	for _, h := range d.hunks {
		for _, l := range h.lines {
			if l.wordsDone {
				done++
			}
		}
	}
	if done == 0 || done > 2*len(d.rows) || done > 200 {
		t.Fatalf("%d lines have word diffs after one paint", done)
	}
	t.Logf("SetTexts and a paint: %v", time.Since(start))

	// The pair's own diff, with the view's budget, is not minimal, so
	// the pair is tinted whole.
	k := diffKey{0, 0}
	l := d.lineWords(k)
	p := d.hunks[0].lines[l.pair]
	sc, err := diff.Text([]byte(l.shown), []byte(p.shown), diff.Words, &diff.Options{MaxWork: diffWordWork})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Minimal {
		t.Skip("the test pair fits the budget; make it costlier")
	}
	if !l.wholeChange || !p.wholeChange || l.words != nil || p.words != nil {
		t.Fatalf("an over-budget pair: whole %v/%v, words %d/%d", l.wholeChange, p.wholeChange, len(l.words), len(p.words))
	}
}

func TestDiffViewSideBySideKeepsTop(t *testing.T) {
	var o, w strings.Builder
	for i := range 200 {
		fmt.Fprintf(&o, "line %d\n", i)
		if i%10 == 5 {
			fmt.Fprintf(&w, "new %d\nnew %d b\n", i, i)
		} else {
			fmt.Fprintf(&w, "line %d\n", i)
		}
	}
	d := NewDiffView()
	if err := d.SetTexts(o.String(), w.String(), &diff.UnifiedOptions{Context: 1000}); err != nil {
		t.Fatal(err)
	}
	r, _ := newTestRoot(t, 600, 300, d)
	r.Layout()
	// Put the second added line of a change ("new 55 b") at the top:
	// in side-by-side view it has no removed line beside it.
	i := diffViewRowOf(d, "new 55 b")
	d.s.setOffset(gfx.Point{Y: d.pad() + float64(i)*d.lineH() + 3})
	top := d.rowKey(d.rowAtY(0))
	d.SetSideBySide(true)
	r.Layout()
	j := d.rowAtY(0)
	if !d.rowHas(j, top) {
		t.Fatalf("side by side: top row %d %+v does not hold line %v", j, d.rows[j], top)
	}
	if into := d.s.off.Y - (d.pad() + float64(j)*d.lineH()); into != 3 {
		t.Fatalf("view top is %v into its row, want 3", into)
	}
	d.SetSideBySide(false)
	r.Layout()
	if k := d.rowKey(d.rowAtY(0)); k != top {
		t.Fatalf("unified again: top line %v, want %v", k, top)
	}
}

func TestDiffViewAccessFocusSelects(t *testing.T) {
	d, r := diffViewSetup(t)
	r.Layout()
	i := diffViewRowOf(d, "func i()")
	key := d.accessKey(d.rows[i].hunk, d.rows[i].a)
	for range 2 {
		if !d.AccessRequest(key, a11y.Request{Kind: a11y.DoAction, Action: a11y.Focus}) || len(d.SelectedLines()) != 1 {
			t.Fatalf("after Focus: %d selected, want 1", len(d.SelectedLines()))
		}
	}
}

func TestDiffViewCRLF(t *testing.T) {
	d := NewDiffView()
	if err := d.SetTexts("a\r\nb\r\n", "a\r\nc\r\n", nil); err != nil {
		t.Fatal(err)
	}
	for _, l := range d.hunks[0].lines {
		if strings.ContainsRune(l.shown, '\r') {
			t.Fatalf("shown %q keeps the carriage return", l.shown)
		}
	}
}

func TestDiffViewLeftClickLeavesMenuHunk(t *testing.T) {
	d, r := diffViewSetup(t)
	d.HunkActions = []DiffAction{{Label: "Stage Hunk", Run: func([]DiffLine) {}}}
	r.Layout()
	i := diffViewRowOf(d, "\tfmt.Println(\"bye\")")
	x, y := diffViewRowPoint(d, i, 300)
	// A right press names the hunk for the context menu ...
	diffViewClick(r, x, y, window.ButtonRight, 0)
	if d.menuHunk < 0 {
		t.Fatalf("right press left menuHunk %d", d.menuHunk)
	}
	// ... and a left click on a row resets it (after the open context
	// menu is dismissed, which would swallow the click).
	press(r, window.KeyEscape, 0)
	diffViewClick(r, x, y, window.ButtonLeft, 0)
	if d.menuHunk != -1 {
		t.Fatalf("left click left menuHunk %d, want -1", d.menuHunk)
	}
}
