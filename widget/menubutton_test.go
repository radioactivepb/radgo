package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/window"
)

// menuBtnOpen returns the open menu that has the focus, or nil.
func menuBtnOpen(r *Root) *menu {
	m, _ := r.Focus().(*menu)
	return m
}

func TestMenuButtonOpensAndChooses(t *testing.T) {
	var got string
	mb := NewMenuButton("New",
		&MenuItem{Label: "Document", Action: func() { got = "doc" }},
		&MenuItem{Label: "Folder", Action: func() { got = "folder" }})
	plain := NewButton("New", nil)
	r, _ := newTestRoot(t, 300, 200, Column(mb, plain))
	r.Frame()
	if c := Loose(Size{300, 200}); mb.Measure(c).W <= plain.Measure(c).W {
		t.Fatal("menu button not wider than a plain button")
	}
	wr := mb.WindowRect()
	click(r, wr.X+wr.W/2, wr.Y+wr.H/2)
	r.Frame()
	m := menuBtnOpen(r)
	if m == nil {
		t.Fatal("click did not open the menu")
	}
	if n := find(r.AccessTree("t"), a11y.RoleButton, "New"); n == nil || n.States&(a11y.HasPopup|a11y.Expanded) != a11y.HasPopup|a11y.Expanded {
		t.Fatalf("open menu button node: %+v", n)
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if got != "folder" {
		t.Fatalf("chose %q, want folder", got)
	}
	if menuBtnOpen(r) != nil || mb.close != nil || mb.endOpen {
		t.Fatal("menu still open after choosing")
	}
	// Down while focused opens it too; Escape closes it.
	mb.Focus()
	press(r, window.KeyDown, 0)
	if menuBtnOpen(r) == nil {
		t.Fatal("Down did not open the menu")
	}
	press(r, window.KeyEscape, 0)
	if menuBtnOpen(r) != nil || mb.close != nil {
		t.Fatal("Escape did not close the menu")
	}
	// Disabled or empty: nothing opens.
	mb.SetDisabled(true)
	mb.OpenMenu()
	mb.SetDisabled(false)
	mb.Items = nil
	mb.OpenMenu()
	if mb.close != nil {
		t.Fatal("menu opened while disabled or empty")
	}
}

func TestSplitButtonParts(t *testing.T) {
	runs, alt := 0, 0
	sb := NewSplitButton("Commit", func() { runs++ },
		&MenuItem{Label: "Commit and Push", Action: func() { alt++ }})
	r, _ := newTestRoot(t, 300, 200, Column(sb))
	r.Frame()
	wr := sb.WindowRect()
	click(r, wr.X+8, wr.Y+wr.H/2)
	if runs != 1 || menuBtnOpen(r) != nil {
		t.Fatalf("main part: runs %d, menu %v", runs, menuBtnOpen(r) != nil)
	}
	click(r, wr.X+wr.W-4, wr.Y+wr.H/2)
	if runs != 1 || menuBtnOpen(r) == nil {
		t.Fatalf("arrow part: runs %d, menu %v", runs, menuBtnOpen(r) != nil)
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if alt != 1 || runs != 1 {
		t.Fatalf("menu item: alt %d runs %d", alt, runs)
	}
	sb.Focus()
	press(r, window.KeySpace, 0)
	if runs != 2 {
		t.Fatalf("Space: runs %d", runs)
	}
	// Assistive technology: Click runs the main part, Expand opens.
	n := find(r.AccessTree("t"), a11y.RoleButton, "Commit")
	if n == nil || n.States&a11y.HasPopup == 0 {
		t.Fatalf("split button node: %+v", n)
	}
	sb.AccessRequest(-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Expand})
	if sb.close == nil {
		t.Fatal("Expand did not open the menu")
	}
	sb.AccessRequest(-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Collapse})
	if sb.close != nil {
		t.Fatal("Collapse did not close the menu")
	}
}

func TestSplitButtonRTLArrow(t *testing.T) {
	runs := 0
	sb := NewSplitButton("Commit", func() { runs++ }, &MenuItem{Label: "Amend"})
	r, _ := newTestRoot(t, 300, 200, Column(sb))
	r.SetDirection(DirRTL)
	r.Frame()
	wr := sb.WindowRect()
	click(r, wr.X+4, wr.Y+wr.H/2)
	if runs != 0 || menuBtnOpen(r) == nil {
		t.Fatalf("RTL arrow at the left: runs %d, menu %v", runs, menuBtnOpen(r) != nil)
	}
}

func TestActionSplitButton(t *testing.T) {
	commit := NewAction("git.commit", "Commit", nil)
	push := NewAction("git.push", "Commit and Push", nil)
	runs := 0
	commit.OnRun = func() { runs++ }
	sb := commit.SplitButton(push.MenuItem())
	r, _ := newTestRoot(t, 300, 200, Column(sb))
	r.Frame()
	if sb.Text() != "Commit" {
		t.Fatalf("text %q", sb.Text())
	}
	sb.Focus()
	press(r, window.KeyEnter, 0)
	if runs != 1 {
		t.Fatalf("runs %d", runs)
	}
	commit.SetLabel("Commit 3 Files")
	commit.SetEnabled(false)
	r.Frame()
	if sb.Text() != "Commit 3 Files" || !sb.Disabled() {
		t.Fatalf("after change: %q disabled %v", sb.Text(), sb.Disabled())
	}
	sb.OpenMenu()
	if sb.close != nil {
		t.Fatal("menu of a disabled split button opened")
	}
}
