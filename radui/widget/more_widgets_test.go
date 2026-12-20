package widget

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

func down(r *Root, x, y float64) {
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
}

func up(r *Root, x, y float64) {
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
}

func findNode(t *a11y.Tree, role a11y.Role, name string) *a11y.Node {
	for _, n := range t.Nodes {
		if n.Role == role && (name == "" || n.Name == name) {
			return n
		}
	}
	return nil
}

func TestTable(t *testing.T) {
	data := [][3]string{{"b.txt", "20", "text"}, {"a.png", "300", "image"}, {"c.go", "1", "code"}}
	tb := NewTable([]TableColumn{{Title: "Name"}, {Title: "Size", Width: 80, Align: text.AlignRight}, {Title: "Kind", Width: 100}}, len(data),
		func(r, c int) string { return data[r][c] })
	var sorts []string
	tb.OnSort = func(col int, asc bool) { sorts = append(sorts, fmt.Sprint(col, asc)) }
	r, _ := newTestRoot(t, 400, 300, tb)
	r.Frame()
	// Fixed columns keep their widths; the flexible one takes the rest.
	if tb.widths[1] != 80 || tb.widths[2] != 100 || math.Abs(tb.widths[0]-(398-180)) > 0.01 {
		t.Fatalf("widths %v", tb.widths)
	}
	h := tb.headerH()
	// Clicking headers sorts, toggling the direction on the same column.
	click(r, 50, h/2)
	click(r, 50, h/2)
	click(r, tb.colX(2)+20, h/2)
	if strings.Join(sorts, " ") != "0 true 0 false 2 true" {
		t.Errorf("sorts %v", sorts)
	}
	// Dragging the edge between Size and Kind resizes Size.
	edge := tb.colX(2)
	move(r, edge, h/2)
	if r.cursor != window.CursorResizeEW {
		t.Errorf("cursor over an edge %v", r.cursor)
	}
	down(r, edge, h/2)
	move(r, edge+30, h/2)
	up(r, edge+30, h/2)
	r.Frame()
	if tb.Columns[1].Width != 110 || tb.widths[1] != 110 {
		t.Errorf("after drag, Size is %v wide", tb.widths[1])
	}
	if len(sorts) != 3 {
		t.Error("dragging an edge sorted")
	}
	// Rows select like a list.
	click(r, 50, h+5)
	press(r, window.KeyDown, 0)
	if tb.List().SelectedIndex() != 1 {
		t.Errorf("selected %d", tb.List().SelectedIndex())
	}
	tree := r.AccessTree("t")
	if findNode(tree, a11y.RoleTable, "") == nil || findNode(tree, a11y.RoleColumnHeader, "Size") == nil {
		t.Fatal("no table or column header in the accessibility tree")
	}
	row := findNode(tree, a11y.RoleTableRow, "a.png, 300, image")
	if row == nil || row.States&a11y.Selected == 0 {
		t.Errorf("table row %+v", row)
	}
	hdr := findNode(tree, a11y.RoleColumnHeader, "Name")
	r.HandleAccess(a11y.Request{Node: hdr.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if sorts[len(sorts)-1] != "0 true" {
		t.Errorf("accessible header click sorted %v", sorts[len(sorts)-1])
	}
	snapshot(t, r, "table")
}

func TestSplitView(t *testing.T) {
	left, right := NewLabel("left"), NewTextField("right")
	sv := NewSplitView(Horizontal, left, right)
	r, _ := newTestRoot(t, 400, 200, sv)
	r.Frame()
	bar := sv.barRect()
	if left.Rect().W != bar.X || right.Rect().X != bar.X+splitBar {
		t.Fatalf("panes %v %v, bar %v", left.Rect(), right.Rect(), bar)
	}
	// Clicking a pane does not focus the divider.
	click(r, 20, 100)
	if r.Focus() == sv.handle {
		t.Error("click in a pane focused the divider")
	}
	var got []float64
	sv.OnChange = func(v float64) { got = append(got, v) }
	x := bar.X + splitBar/2
	down(r, x, 100)
	move(r, x+50, 100)
	move(r, 390, 100) // past MinSecond
	up(r, 390, 100)
	r.Frame()
	if len(got) == 0 || right.Rect().W != sv.MinSecond {
		t.Errorf("drag: ratios %v, right pane %v wide", got, right.Rect().W)
	}
	// Keys move a focused divider.
	sv.handle.Focus()
	before := sv.barPos()
	press(r, window.KeyLeft, 0)
	r.Frame()
	if sv.barPos() != before-10 {
		t.Errorf("Left moved the divider from %v to %v", before, sv.barPos())
	}
	n := findNode(r.AccessTree("t"), a11y.RoleSplitPane, "")
	if n == nil || n.Value == nil || math.Abs(n.Value.Now-sv.Ratio) > 1e-9 {
		t.Fatalf("split pane node %+v", n)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: 0.25})
	r.Frame()
	if math.Abs(sv.Ratio-0.25) > 1e-9 {
		t.Errorf("SetValue gave ratio %v", sv.Ratio)
	}
	// Vertical, too.
	top, bottom := NewLabel("a"), NewLabel("b")
	vs := NewSplitView(Vertical, top, bottom)
	vs.SetRatio(0.3)
	r.SetContent(vs)
	r.Frame()
	if bottom.Rect().Y <= top.Rect().H || top.Rect().W != 400 {
		t.Errorf("vertical panes %v %v", top.Rect(), bottom.Rect())
	}
}

func TestSpinBox(t *testing.T) {
	var got []float64
	sb := NewSpinBox(0, 10, 2.5, 0.5, func(v float64) { got = append(got, v) })
	sb.Decimals = 1
	sb.SetValue(2.5)
	r, _ := newTestRoot(t, 300, 100, Column(sb, NewButton("other", nil)))
	r.Frame()
	if sb.Field().Text() != "2.5" {
		t.Fatalf("text %q", sb.Field().Text())
	}
	sb.Field().Focus()
	press(r, window.KeyUp, 0)
	press(r, window.KeyUp, 0)
	press(r, window.KeyPageDown, 0)
	if sb.Value() != 0 || fmt.Sprint(got) != "[3 3.5 0]" {
		t.Errorf("keys: value %v, changes %v", sb.Value(), got)
	}
	// Typed values commit on Enter and are clamped and rounded.
	sb.Field().Select(0, len(sb.Field().Text()))
	typeText(r, "7,26")
	press(r, window.KeyEnter, 0)
	if sb.Value() != 7.3 || sb.Field().Text() != "7.3" {
		t.Errorf("typed: %v %q", sb.Value(), sb.Field().Text())
	}
	sb.Field().Select(0, len(sb.Field().Text()))
	typeText(r, "99")
	press(r, window.KeyTab, 0) // focus leaves: commit
	if sb.Value() != 10 {
		t.Errorf("typed past Max: %v", sb.Value())
	}
	sb.Field().Focus()
	sb.Field().Select(0, len(sb.Field().Text()))
	typeText(r, "abc")
	press(r, window.KeyEnter, 0)
	if sb.Value() != 10 || sb.Field().Text() != "10.0" {
		t.Errorf("junk: %v %q", sb.Value(), sb.Field().Text())
	}
	// The arrows step; the wheel steps while focused.
	up1, down1 := sb.arrows()
	click(r, sb.rect.X+down1.X+5, sb.rect.Y+down1.Y+3)
	click(r, sb.rect.X+up1.X+5, sb.rect.Y+up1.Y+3)
	click(r, sb.rect.X+down1.X+5, sb.rect.Y+down1.Y+3)
	if sb.Value() != 9.5 {
		t.Errorf("arrows: %v", sb.Value())
	}
	r.Handle(window.ScrollEvent{X: sb.rect.X + 20, Y: sb.rect.Y + 10, DY: 1})
	if sb.Value() != 9 {
		t.Errorf("wheel: %v", sb.Value())
	}
	n := findNode(r.AccessTree("t"), a11y.RoleSpinButton, "")
	if n == nil || n.Value.Now != 9 || n.Value.Text != "9.0" {
		t.Fatalf("spin button node %+v", n)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.DoAction, Action: a11y.Increment})
	if sb.Value() != 9.5 {
		t.Errorf("accessible increment: %v", sb.Value())
	}
	snapshot(t, r, "spinbox")
}

func TestSpinner(t *testing.T) {
	sp := NewSpinner()
	r, _ := newTestRoot(t, 100, 100, sp)
	r.Frame()
	if r.Deadline() != 0 {
		t.Error("a running spinner should ask for frames")
	}
	sp.SetRunning(false)
	r.Frame()
	r.Frame()
	if r.Deadline() == 0 {
		t.Error("a stopped spinner still animates")
	}
	if findNode(r.AccessTree("t"), a11y.RoleProgressBar, "") != nil {
		t.Error("a stopped spinner is still exposed")
	}
}

func TestGridAndForm(t *testing.T) {
	name, mail := NewTextField(""), NewTextField("")
	f := Form("Name", name, "E-mail address", mail)
	f.Padding = Pad(10)
	r, _ := newTestRoot(t, 500, 200, f)
	r.Frame()
	labels := f.cells()
	if labels[0].WidgetBase().Rect().X != 10 || name.Rect().X != mail.Rect().X {
		t.Errorf("columns: label at %v, fields at %v and %v", labels[0].WidgetBase().Rect().X, name.Rect().X, mail.Rect().X)
	}
	if name.Rect().X+name.Rect().W != 490 {
		t.Errorf("field column does not take the spare width: %v", name.Rect())
	}
	if mail.Rect().Y <= name.Rect().Y+name.Rect().H-1 {
		t.Error("rows overlap")
	}
	// A label is centred in its row.
	l := labels[0].WidgetBase().Rect()
	if math.Abs((l.Y+l.H/2)-(name.Rect().Y+name.Rect().H/2)) > 0.5 {
		t.Errorf("label %v not centred on field %v", l, name.Rect())
	}
	g := NewGrid(3, NewLabel("a"), NewLabel("b"), NewLabel("c"), NewLabel("d"))
	g.Children()[1].WidgetBase().SetHidden(true)
	r.SetContent(g)
	r.Frame()
	if g.Children()[2].WidgetBase().Rect().Y != g.Children()[0].WidgetBase().Rect().Y {
		t.Error("hidden child kept its cell")
	}
}

// TestGridGrowIsBase checks that grid.Grow is Base.Grow, the flex share
// every widget has (#120): a grid in a column with Grow = 1 takes the
// spare height. It did not compile while Grid.Grow was the column
// weights (now ColGrow).
func TestGridGrowIsBase(t *testing.T) {
	top := WithSize(&Spacer{}, 10, 30)
	g := NewGrid(1, WithSize(&Spacer{}, 10, 10))
	g.Grow = 1
	col := Column(top, g).WithGap(0)
	r, _ := newTestRoot(t, 100, 200, col)
	r.Frame()
	if got := g.Rect(); got.Y != 30 || got.H != 170 {
		t.Errorf("growing grid %+v, want y 30 h 170", got)
	}
}
