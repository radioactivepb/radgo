package widget

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// imeLogHost records the order of the root's calls to the input method.
type imeLogHost struct {
	*testHost
	log []string
}

func (h *imeLogHost) EnableTextInput(s window.TextInputSpec) {
	h.log = append(h.log, fmt.Sprintf("enable %q", s.Surrounding))
}
func (h *imeLogHost) DisableTextInput() { h.log = append(h.log, "disable") }

// composeIn focuses f and starts composing "にほん" in it.
func composeIn(t *testing.T, r *Root, h *imeLogHost, f *TextField) {
	t.Helper()
	f.Focus()
	r.Frame()
	r.Handle(window.IMEEvent{Preedit: "にほ", CursorBegin: -1, CursorEnd: -1})
	r.Handle(window.IMEEvent{Preedit: "にほん", CursorBegin: -1, CursorEnd: -1})
	h.log = nil
}

// TestIMEFocusMoveCommits checks #62: a programmatic focus change while
// composing commits the shown preedit into the old field, turns text
// input off (which cancels the backend's composition) before it is
// enabled for the new field, and lets no stale update reach the new one.
func TestIMEFocusMoveCommits(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextField(""), NewTextField("")
	a.SetText("a")
	b.SetText("b")
	r.SetContent(Column(a, b).WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)

	b.Focus()
	if a.Text() != "aにほん" {
		t.Errorf("old field %q, want the preedit committed into it", a.Text())
	}
	// A late update for the old composition, queued before the reset,
	// must not land in the new field.
	r.Handle(window.IMEEvent{Commit: "にほん", CursorBegin: -1, CursorEnd: -1})
	r.Frame()
	if b.Text() != "b" {
		t.Errorf("new field %q, want it untouched", b.Text())
	}
	if a.Text() != "aにほん" {
		t.Errorf("old field %q after the late commit", a.Text())
	}
	if want := []string{"disable", `enable "b"`}; !slices.Equal(host.log, want) {
		t.Errorf("host calls %q, want %q", host.log, want)
	}

	// Composing in the new field works as usual.
	r.Handle(window.IMEEvent{Commit: "x", CursorBegin: -1, CursorEnd: -1})
	if b.Text() != "bx" {
		t.Errorf("new field after commit %q", b.Text())
	}
}

// TestIMEFocusedFieldRemoved checks that removing the focused field
// mid-composition commits into it and resets the input method.
func TestIMEFocusedFieldRemoved(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextField(""), NewTextField("")
	col := Column(a, b)
	r.SetContent(col.WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)

	col.Remove(a)
	if a.Text() != "にほん" {
		t.Errorf("removed field %q, want the preedit committed into it", a.Text())
	}
	r.Handle(window.IMEEvent{Commit: "にほん", CursorBegin: -1, CursorEnd: -1})
	b.Focus()
	r.Frame()
	if b.Text() != "" {
		t.Errorf("other field %q, want it untouched", b.Text())
	}
	if want := []string{"disable", `enable ""`}; !slices.Equal(host.log, want) {
		t.Errorf("host calls %q, want %q", host.log, want)
	}
}

// TestIMEClientFallback checks that a TextInputClient from outside the
// package gets the preedit the root last sent it as a commit.
func TestIMEClientFallback(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	c := &fakeClient{}
	c.SetFocusable(true)
	b := NewTextField("")
	r.SetContent(Column(c, b))
	r.Frame()
	r.SetFocus(c)
	r.Frame()
	r.Handle(window.IMEEvent{Preedit: "かな", CursorBegin: -1, CursorEnd: -1})
	b.Focus()
	if len(c.got) != 2 || c.got[1].Commit != "かな" || c.got[1].Preedit != "" {
		t.Errorf("client got %+v, want the preedit committed", c.got)
	}
}

type fakeClient struct {
	Base
	got []window.IMEEvent
}

func (c *fakeClient) TextInputSpec() window.TextInputSpec { return window.TextInputSpec{CaretH: 10} }
func (c *fakeClient) IME(e window.IMEEvent)               { c.got = append(c.got, e) }

// checkFocus checks the root's focus state after a re-entrant change
// (#62 review B2): want, and only want, is focused, r.Focus() agrees,
// and the next Frame enables text input for it.
func checkFocus(t *testing.T, r *Root, h *imeLogHost, want *TextField, surrounding string) {
	t.Helper()
	var focused []Widget
	trees := []Widget{r.Content()}
	for _, l := range r.Layers() {
		trees = append(trees, l.Widget)
	}
	for _, top := range trees {
		if top == nil {
			continue
		}
		Walk(top, func(x Widget) bool {
			if x.WidgetBase().focused {
				focused = append(focused, x)
			}
			return true
		})
	}
	if len(focused) != 1 || focused[0] != Widget(want) {
		t.Errorf("focused widgets %d (%v), want only the expected one", len(focused), focused)
	}
	if r.Focus() != Widget(want) {
		t.Errorf("r.Focus() = %v, want the expected field", r.Focus())
	}
	h.log = nil
	r.Frame()
	if w := fmt.Sprintf("enable %q", surrounding); len(h.log) == 0 || h.log[len(h.log)-1] != w {
		t.Errorf("host calls %q, want text input enabled with %s", h.log, w)
	}
	r.Handle(window.TextEvent{Text: "!"})
	if want.Text() != surrounding+"!" {
		t.Errorf("typing reached %q, want it in the focused field", want.Text())
	}
}

// TestIMECommitShownPreedit checks #62 review B1: the commit is the
// preedit the field shows, not a stale copy cleared by SetText.
func TestIMECommitShownPreedit(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextField(""), NewTextField("")
	ta := NewTextArea()
	r.SetContent(Column(a, ta, b).WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)
	a.SetText("cleared")
	b.Focus()
	if a.Text() != "cleared" {
		t.Errorf("TextField %q, want no stale preedit committed", a.Text())
	}

	ta.Focus()
	r.Frame()
	r.Handle(window.IMEEvent{Preedit: "かな", CursorBegin: -1, CursorEnd: -1})
	ta.SetText("cleared")
	b.Focus()
	if ta.Text() != "cleared" {
		t.Errorf("TextArea %q, want no stale preedit committed", ta.Text())
	}
}

// TestIMECommitFocusFromOnChange: OnChange of the committed field moves
// the focus while a focus move is in progress (an OTP field moving on).
func TestIMECommitFocusFromOnChange(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b, c := NewTextField(""), NewTextField(""), textFieldWith("c")
	r.SetContent(Column(a, b, c).WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)
	a.OnChange = func(string) { c.Focus() }
	b.Focus()
	if a.Text() != "にほん" {
		t.Errorf("old field %q", a.Text())
	}
	checkFocus(t, r, host, c, "c")
}

// TestIMECommitFocusDuringRemove: OnChange of the removed field moves
// the focus while the removal is in progress.
func TestIMECommitFocusDuringRemove(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextField(""), textFieldWith("b")
	col := Column(a, b)
	r.SetContent(col.WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)
	a.OnChange = func(string) { b.Focus() }
	col.Remove(a)
	if a.Text() != "にほん" {
		t.Errorf("removed field %q", a.Text())
	}
	checkFocus(t, r, host, b, "b")
}

// TestIMECommitTreeChangeDuringDetach: OnChange adds to the subtree
// being detached; the new widget must not keep the root.
func TestIMECommitTreeChangeDuringDetach(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b, z := NewTextField(""), textFieldWith("b"), NewLabel("z")
	inner := Column(a)
	outer := Column(inner, b)
	r.SetContent(outer)
	r.Frame()
	composeIn(t, r, host, a)
	a.OnChange = func(string) { inner.Add(z) }
	outer.Remove(inner)
	if a.Text() != "にほん" {
		t.Errorf("removed field %q", a.Text())
	}
	if z.WidgetBase().root != nil {
		t.Error("widget added to the detached subtree keeps the root")
	}
	b.Focus()
	checkFocus(t, r, host, b, "b")
}

// TestIMECommitSetContentInSetContent: OnChange replaces the content
// while SetContent is replacing it.
func TestIMECommitSetContentInSetContent(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a := NewTextField("")
	wf, xf := textFieldWith("w"), textFieldWith("x")
	y, w, x := Column(a), Column(wf), Column(xf)
	r.SetContent(y)
	r.Frame()
	composeIn(t, r, host, a)
	a.OnChange = func(string) { r.SetContent(x) }
	r.SetContent(w)
	if r.Content() != Widget(x) {
		t.Errorf("content is not the one set last")
	}
	for _, d := range []Widget{y, a, w, wf} {
		if d.WidgetBase().root != nil {
			t.Errorf("%T left out of the tree keeps the root", d)
		}
	}
	if xf.WidgetBase().root != r {
		t.Error("the content set last is not attached")
	}
	xf.Focus()
	checkFocus(t, r, host, xf, "x")
}

// TestIMEFocusTab checks the common path: Tab while composing commits
// into the old field and moves on.
func TestIMEFocusTab(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextField(""), textFieldWith("b")
	r.SetContent(Column(a, b).WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)
	press(r, window.KeyTab, 0)
	if a.Text() != "にほん" {
		t.Errorf("old field %q, want the preedit committed", a.Text())
	}
	if len(host.log) == 0 || host.log[0] != "disable" {
		t.Errorf("host calls %q, want a disable first", host.log)
	}
	checkFocus(t, r, host, b, "b")
}

// textFieldWith returns a TextField holding s.
func textFieldWith(s string) *TextField {
	f := NewTextField("")
	f.SetText(s)
	return f
}

// imeList is a List of 20 TextField rows bound to data, as an app would
// write it: Row rebinds a recycled field with SetText, and OnChange
// writes the row the field is bound to.
type imeList struct {
	l    *List
	data []string
	row  map[*TextField]int
}

func newIMEList() *imeList {
	il := &imeList{row: map[*TextField]int{}}
	for i := 0; i < 20; i++ {
		il.data = append(il.data, fmt.Sprintf("row%d", i))
	}
	il.l = NewList(20, nil)
	il.l.RowHeight = 30
	il.l.Row = func(i int, reuse Widget) Widget {
		f, ok := reuse.(*TextField)
		if !ok {
			f = NewTextField("")
			f.OnChange = func(s string) { il.data[il.row[f]] = s }
		}
		il.row[f] = i
		f.SetText(il.data[i])
		return f
	}
	return il
}

// field returns the field showing row i.
func (il *imeList) field(t *testing.T, i int) *TextField {
	t.Helper()
	f, ok := il.l.rows[i].(*TextField)
	if !ok {
		t.Fatalf("row %d has no field", i)
	}
	return f
}

// check fails unless every row but 2 holds its first text, in the data
// and in the fields shown, and row 2 holds want.
func (il *imeList) check(t *testing.T, want string) {
	t.Helper()
	for i, s := range il.data {
		w := fmt.Sprintf("row%d", i)
		if i == 2 {
			w = want
		}
		if s != w {
			t.Errorf("data[%d] = %q, want %q", i, s, w)
		}
		if f, ok := il.l.rows[i].(*TextField); ok && f.Text() != w {
			t.Errorf("field of row %d shows %q, want %q", i, f.Text(), w)
		}
	}
}

// TestIMEListRecycledRow checks review 6089 B1: a List row dropped while
// its field is composing must not hand the composed text to the row the
// recycled field is bound to next.
//
// Outside an event the commit is delivered when the List call that
// dropped the row returns, so it reaches row 2's own field while it is
// still bound to row 2, as a native control commits on losing the focus.
//
// Rows are as tall as the List, so row 2's field is the only spare and
// is always the one rebound to row 0 (review 6157 N2: with ten spares
// the test depended on map order).
func TestIMEListRecycledRow(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 300)}
	r := NewRoot(host, testTheme(t, Light))
	il := newIMEList()
	il.l.RowHeight = 300
	r.SetContent(il.l)
	r.Frame()
	il.l.ScrollToRow(2)
	r.Frame()
	if len(il.l.rows) != 1 {
		t.Fatalf("%d rows shown, want 1", len(il.l.rows))
	}
	f := il.field(t, 2)
	composeIn(t, r, host, f)

	il.l.SetCount(0)
	il.l.ScrollToRow(0)
	il.l.SetCount(20)
	il.l.ScrollToRow(0)
	r.Frame()
	if il.l.rows[0] != f {
		t.Fatal("row 0 does not reuse row 2's field")
	}
	il.check(t, "row2にほん")
	if len(r.commits) != 0 {
		t.Errorf("%d commits still queued", len(r.commits))
	}
	if len(host.log) == 0 || host.log[0] != "disable" {
		t.Errorf("host calls %q, want a disable first", host.log)
	}
}

// TestIMEListRecycledRowInEvent is the same inside an event handler (a
// search box's callback, here Root.OnEvent called from a real Handle):
// user code can't run until the handler returns, and by then the field
// shows another row's text, so the commit is dropped. No row gets it.
func TestIMEListRecycledRowInEvent(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 300)}
	r := NewRoot(host, testTheme(t, Light))
	il := newIMEList()
	r.SetContent(il.l)
	r.Frame()
	composeIn(t, r, host, il.field(t, 2))

	// Not a click: that would move the focus and commit into row 2
	// before the handler runs.
	r.OnEvent = func(window.Event) {
		il.l.SetCount(0)
		il.l.ScrollToRow(0)
		il.l.SetCount(20)
		il.l.ScrollToRow(0)
		if il.data[2] != "row2" {
			t.Errorf("data[2] = %q inside the handler", il.data[2])
		}
	}
	r.Handle(window.StateEvent{})
	r.Frame()
	il.check(t, "row2")
	if len(r.commits) != 0 {
		t.Errorf("%d commits still queued", len(r.commits))
	}
}

// TestIMEListScrollWhileComposing checks review 6157 S2: scrolling the
// composing row out of view in one step, so that every shown row
// changes in one syncRows pass, must not rebind its field to another
// row while it keeps the focus and the composition. The field leaves
// the tree, the input method is reset, and the commit goes to row 2.
func TestIMEListScrollWhileComposing(t *testing.T) {
	for _, inEvent := range []bool{false, true} {
		t.Run(fmt.Sprintf("inEvent=%v", inEvent), func(t *testing.T) {
			host := &imeLogHost{testHost: newTestHost(400, 300)}
			r := NewRoot(host, testTheme(t, Light))
			il := newIMEList()
			r.SetContent(il.l)
			r.Frame()
			f := il.field(t, 2)
			composeIn(t, r, host, f)

			if inEvent {
				r.OnEvent = func(window.Event) { il.l.ScrollToRow(19) }
				r.Handle(window.StateEvent{})
			} else {
				il.l.ScrollToRow(19)
			}
			r.Frame()
			if _, ok := il.l.rows[19]; !ok {
				t.Fatal("row 19 not shown")
			}
			for i, w := range il.l.rows {
				if w == f {
					t.Errorf("row 2's field is bound to row %d", i)
				}
			}
			if r.Focus() == f {
				t.Error("the field out of view keeps the focus")
			}
			// The input method's own commit, sent before it saw the
			// reset, must reach no field.
			r.Handle(window.IMEEvent{Commit: "にほん", CursorBegin: -1, CursorEnd: -1})
			r.Frame()
			il.check(t, "row2にほん")
			if !slices.Contains(host.log, "disable") {
				t.Errorf("host calls %q, want a disable", host.log)
			}
			if len(r.commits) != 0 {
				t.Errorf("%d commits still queued", len(r.commits))
			}
		})
	}
}

// TestIMEFocusTwiceInEvent checks review 6157 S1: a field that loses the
// focus twice in one event (the user clicks B, a handler sends the
// focus back to A and then opens something that takes it) keeps the
// commit queued at the first loss.
func TestIMEFocusTwiceInEvent(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextField(""), NewTextField("")
	a.SetText("a")
	b.SetText("b")
	var changes []string
	a.OnChange = func(s string) { changes = append(changes, s) }
	r.SetContent(Column(a, b).WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)

	r.OnEvent = func(window.Event) {
		b.Focus()
		a.Focus()
		b.Focus()
		if a.Text() != "a" {
			t.Errorf("old field %q inside the handler, want the commit held", a.Text())
		}
	}
	r.Handle(window.StateEvent{})
	if a.Text() != "aにほん" {
		t.Errorf("old field %q, want the preedit committed into it", a.Text())
	}
	if want := []string{"aにほん"}; !slices.Equal(changes, want) {
		t.Errorf("OnChange calls %q, want %q", changes, want)
	}
	if r.Focus() != b {
		t.Errorf("focus %v, want b", r.Focus())
	}
	if b.Text() != "b" {
		t.Errorf("new field %q, want it untouched", b.Text())
	}
}

// TestIMEFocusTwiceInEventArea is TestIMEFocusTwiceInEvent for a
// TextArea, which keeps showing its preedit after losing the focus: the
// second loss must not commit it twice.
func TestIMEFocusTwiceInEventArea(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 300)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextArea(), NewTextField("")
	a.SetText("a")
	b.SetText("b")
	r.SetContent(Column(a, b).WithPadding(Pad(10)))
	r.Frame()
	a.Focus()
	r.Frame()
	r.Handle(window.IMEEvent{Preedit: "にほん", CursorBegin: -1, CursorEnd: -1})

	r.OnEvent = func(window.Event) {
		b.Focus()
		a.Focus()
		b.Focus()
	}
	r.Handle(window.StateEvent{})
	if n := strings.Count(a.Text(), "にほん"); n != 1 || len(a.Text()) != len("aにほん") {
		t.Errorf("area %q, want the preedit committed once", a.Text())
	}
}

// TestIMEMoveToOtherRoot checks review 6157 N1: a composing field moved
// by Add into a parent under another Root (or in no window) gets its
// commit, and OnChange, once the Add has finished, not while the field
// is already among the new parent's children without a parent or Root.
func TestIMEMoveToOtherRoot(t *testing.T) {
	for _, toWindow := range []bool{true, false} {
		t.Run(fmt.Sprintf("toWindow=%v", toWindow), func(t *testing.T) {
			host := &imeLogHost{testHost: newTestHost(400, 200)}
			r := NewRoot(host, testTheme(t, Light))
			f, g := textFieldWith("a"), NewLabel("g")
			r.SetContent(Column(f, NewLabel("x")))
			r.Frame()
			composeIn(t, r, host, f)

			p := Column()
			var r2 *Root
			if toWindow {
				r2 = NewRoot(newTestHost(400, 200), testTheme(t, Light))
				r2.SetContent(p)
				r2.Frame()
			}
			calls := 0
			f.OnChange = func(string) {
				calls++
				if f.WidgetBase().root != r2 {
					t.Errorf("OnChange with root %p, want %p", f.WidgetBase().root, r2)
				}
				if !containsWidget(p.Children(), g) || g.WidgetBase().root != r2 {
					t.Error("OnChange before the Add finished")
				}
			}
			p.Add(f, g)
			if calls != 1 {
				t.Errorf("OnChange called %d times, want 1", calls)
			}
			if f.Text() != "aにほん" {
				t.Errorf("field %q, want the preedit committed into it", f.Text())
			}
			if len(r.commits) != 0 || r.batch != 0 {
				t.Errorf("old root: %d commits queued, batch %d", len(r.commits), r.batch)
			}
		})
	}
}

// TestIMEListRowDroppedInLayout checks review 6089 S1: a row dropped by
// the layout pass of a Frame gets its commit in that Frame, not at the
// next input event.
func TestIMEListRowDroppedInLayout(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 300)}
	r := NewRoot(host, testTheme(t, Light))
	il := newIMEList()
	r.SetContent(il.l)
	r.Frame()
	f := il.field(t, 2)
	composeIn(t, r, host, f)

	il.l.SetCount(1) // row 2 leaves in the next layout
	r.Frame()
	if len(r.commits) != 0 {
		t.Errorf("%d commits still queued after Frame", len(r.commits))
	}
	if il.data[2] != "row2にほん" {
		t.Errorf("data[2] = %q, want the commit delivered in the Frame", il.data[2])
	}
	if f.ed.preedit != "" {
		t.Errorf("dropped field still shows preedit %q", f.ed.preedit)
	}
	if d := r.Deadline(); d == 0 {
		r.Frame()
		if d = r.Deadline(); d == 0 {
			t.Error("Root never settles after the commit")
		}
	}
}

// TestIMEDeadlineWithQueuedCommit checks the safety net of S1: a commit
// in the queue makes Deadline ask for a Frame, and Frame delivers it.
func TestIMEDeadlineWithQueuedCommit(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(NewLabel("x"))
	r.Frame()
	if d := r.Deadline(); d == 0 {
		t.Fatalf("Deadline %v before the test", d)
	}
	ran := false
	r.commits = append(r.commits, func() { ran = true })
	if d := r.Deadline(); d != 0 {
		t.Errorf("Deadline %v with a commit queued, want 0", d)
	}
	r.Frame()
	if !ran {
		t.Error("Frame did not deliver the queued commit")
	}
}

// TestIMEClickRemovedByCommit checks review 6089 B2: composing in a
// search box whose OnChange filters the rows, a click on a field in a
// row must not reach a widget the commit's OnChange removed.
func TestIMEClickRemovedByCommit(t *testing.T) {
	for _, target := range []string{"field", "button"} {
		t.Run(target, func(t *testing.T) {
			host := &imeLogHost{testHost: newTestHost(400, 300)}
			r := NewRoot(host, testTheme(t, Light))
			q := NewTextField("")
			var hit Widget = textFieldWith("result")
			if target == "button" {
				hit = NewButton("result", nil)
			}
			rows := Column(hit)
			changes := 0
			q.OnChange = func(string) {
				changes++
				rows.SetChildren() // the filter leaves no row
			}
			r.SetContent(Column(q, rows).WithPadding(Pad(10)))
			r.Frame()
			composeIn(t, r, host, q)

			c := hit.WidgetBase().WindowRect()
			click(r, c.X+c.W/2, c.Y+c.H/2) // panicked in TextField.inner
			r.Frame()
			if q.Text() != "にほん" || changes != 1 {
				t.Errorf("search box %q after %d changes, want the preedit committed once", q.Text(), changes)
			}
			if hit.WidgetBase().Root() != nil {
				t.Error("the removed row still has the root")
			}
			if f := r.Focus(); f != nil {
				t.Errorf("focus on %T, want none: the clicked widget is gone", f)
			}
			if hit.WidgetBase().focused || q.focused {
				t.Error("a widget still paints as focused")
			}
			if r.capture != nil {
				t.Errorf("capture left on %T", r.capture)
			}
			// The search box works again.
			q.Focus()
			r.Frame()
			r.Handle(window.IMEEvent{Commit: "x", CursorBegin: -1, CursorEnd: -1})
			if q.Text() != "にほんx" {
				t.Errorf("search box %q after typing again", q.Text())
			}
		})
	}
}

// TestIMECommitSurvivesFocusPanic checks review 6089 N1: when the new
// widget's FocusEvent handler panics, the old field still gets the text
// it showed, and the Root is not left holding.
func TestIMECommitSurvivesFocusPanic(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a := textFieldWith("a")
	p := NewTextField("")
	p.focusHook = func(focused bool) {
		if focused {
			panic("focus handler")
		}
	}
	r.SetContent(Column(a, NewLabel("x")).WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)
	// Attached after composing: SetContent of a new tree would end it.
	r.Content().WidgetBase().Add(p)

	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic from the focus handler")
			}
		}()
		r.SetFocus(p)
	}()
	if a.Text() != "aにほん" {
		t.Errorf("old field %q, want the preedit committed despite the panic", a.Text())
	}
	if r.batch != 0 || len(r.commits) != 0 {
		t.Errorf("batch %d, %d commits queued after the panic", r.batch, len(r.commits))
	}
}

// TestListFocusMovesToListOnScroll checks #71 N1: a focused row scrolled
// out of view hands the focus to the List, so its arrow keys work.
func TestListFocusMovesToListOnScroll(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 300)}
	r := NewRoot(host, testTheme(t, Light))
	il := newIMEList()
	r.SetContent(il.l)
	r.Frame()
	f := il.field(t, 2)
	f.Focus()
	if r.Focus() != Widget(f) {
		t.Fatalf("focus on %v, want the row field", r.Focus())
	}
	il.l.ScrollToRow(19)
	r.Frame()
	if r.Focus() != Widget(il.l) {
		t.Fatalf("focus on %v, want the List", r.Focus())
	}
	if f.WidgetBase().focused || !il.l.focused {
		t.Error("focused flags wrong after the move")
	}
	before := il.l.SelectedIndex()
	keyDown(r, window.KeyDown, 0, false)
	r.Frame()
	if il.l.SelectedIndex() == before {
		t.Errorf("selection stayed at %d after Down", before)
	}
}

// panicWidget panics when it is added. A nil Widget would too, but by a
// memory fault, and on Windows on some processors that ends the program: the
// system puts the processor's state on the goroutine's stack, where Go keeps
// too little room for it.
type panicWidget struct{ Widget }

func (panicWidget) WidgetBase() *Base { panic("no base") }

// TestHoldOtherRootsPanic checks #71 N3: a nil widget after one from
// another Root must not leave that Root holding.
func TestHoldOtherRootsPanic(t *testing.T) {
	host := newTestHost(400, 300)
	r1 := NewRoot(host, testTheme(t, Light))
	r2 := NewRoot(newTestHost(400, 300), testTheme(t, Light))
	other := NewTextField("")
	r2.SetContent(Column(other))
	mine := Column()
	r1.SetContent(mine)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("Add did not panic")
			}
		}()
		mine.Add(other, panicWidget{})
	}()
	if r1.batch != 0 || r2.batch != 0 {
		t.Errorf("holds left: r1 %d, r2 %d, want 0", r1.batch, r2.batch)
	}
}

// TestListFocusMoveSetsCursor checks #71 N2: the cursor goes to the row
// that had the focus, so Down continues from there.
func TestListFocusMoveSetsCursor(t *testing.T) {
	r := NewRoot(&imeLogHost{testHost: newTestHost(400, 300)}, testTheme(t, Light))
	il := newIMEList()
	r.SetContent(il.l)
	r.Frame()
	il.field(t, 2).Focus()
	il.l.ScrollToRow(19)
	r.Frame()
	keyDown(r, window.KeyDown, 0, false)
	r.Frame()
	if got := il.l.SelectedIndex(); got != 3 {
		t.Errorf("Down selected row %d, want 3", got)
	}
}

// TestListFocusMoveKeepsOuterScroll checks #71 S1: the List taking the
// focus does not scroll an enclosing ScrollView.
func TestListFocusMoveKeepsOuterScroll(t *testing.T) {
	r := NewRoot(&imeLogHost{testHost: newTestHost(400, 200)}, testTheme(t, Light))
	il := newIMEList()
	il.l.SetRect(gfx.Rect{H: 300})
	var items []Widget
	for i := 0; i < 8; i++ {
		items = append(items, NewLabel(fmt.Sprintf("label %d", i)))
	}
	items = append(items, il.l)
	sv := NewScrollView(Column(items...))
	r.SetContent(sv)
	r.Frame()
	il.field(t, 2).Focus()
	r.Frame()
	sv.ScrollTo(gfx.Point{Y: 48})
	r.Frame()
	before := sv.Offset()
	il.l.ScrollToRow(19)
	r.Frame()
	if r.Focus() != Widget(il.l) {
		t.Fatalf("focus on %v, want the List", r.Focus())
	}
	if got := sv.Offset(); got != before {
		t.Errorf("outer offset %v, want %v", got, before)
	}
}

// TestTreeRowFocusMovesToTree checks #71 B1: a Tree with row widgets
// gets the focus as the *Tree, not its embedded List.
func TestTreeRowFocusMovesToTree(t *testing.T) {
	r := NewRoot(&imeLogHost{testHost: newTestHost(400, 300)}, testTheme(t, Light))
	var roots []int
	for i := 0; i < 40; i++ {
		roots = append(roots, i*10)
	}
	tree := NewTree(roots, func(n int) []int {
		if n%10 == 0 {
			return []int{n + 1}
		}
		return nil
	}, nil)
	tree.RowHeight = 30
	tree.Row = func(i int, reuse Widget) Widget {
		f, ok := reuse.(*TextField)
		if !ok {
			f = NewTextField("")
		}
		return f
	}
	col := Column(tree)
	r.SetContent(col)
	r.Frame()
	f, ok := tree.rows[2].(*TextField)
	if !ok {
		t.Fatal("row 2 has no field")
	}
	f.Focus()
	tree.ScrollToRow(39)
	r.Frame()
	if r.Focus() != Widget(tree) {
		t.Fatalf("focus on %T, want the *Tree", r.Focus())
	}
	n := len(tree.flat)
	keyDown(r, window.KeyRight, 0, false)
	r.Frame()
	if len(tree.flat) != n+1 || !tree.Expanded(tree.Node(2)) {
		t.Errorf("Right did not expand row 2: %d rows, was %d", len(tree.flat), n)
	}
	col.Remove(tree)
	r.Frame()
	if r.Focus() != nil {
		t.Errorf("focus on %T after Remove, want nil", r.Focus())
	}
}
