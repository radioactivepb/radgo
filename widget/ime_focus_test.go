package widget

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radui-go/window"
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
