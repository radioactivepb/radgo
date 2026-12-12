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
