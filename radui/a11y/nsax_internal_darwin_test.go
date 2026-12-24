//go:build darwin

package a11y

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

var parentBox = gfx.Rect{W: 300, H: 200}

// These check the mapping onto NSAccessibility without AppKit, so they
// run on any Mac (and need no window or RADUI_E2E).

// An expander's header is a disclosure triangle whose value says
// whether it is open; a button with a popup stays a menu button.
func TestAXDisclosureTriangle(t *testing.T) {
	n := &Node{Role: RoleButton, Name: "More", States: Expandable}
	p := propsOf(n, parentBox)
	if p.role != "AXDisclosureTriangle" || p.valueKind != valNumber || p.num != 0 {
		t.Errorf("collapsed: %+v", p)
	}
	n.States |= Expanded
	if p := propsOf(n, parentBox); p.num != 1 {
		t.Errorf("expanded: %+v", p)
	}
	n.States = HasPopup | Expandable
	if p := propsOf(n, parentBox); p.role != "AXMenuButton" {
		t.Errorf("popup button: %+v", p)
	}
	if p := propsOf(&Node{Role: RoleButton, Name: "OK"}, parentBox); p.role != "AXButton" || p.valueKind != valNone {
		t.Errorf("plain button: %+v", p)
	}
}

// Formatted read-only text stays static text with its text as the value,
// and a heading keeps its level as the value.
func TestAXReadOnlyText(t *testing.T) {
	tx := &Text{Value: "Big day", Runs: []TextRun{}}
	if p := propsOf(&Node{Role: RoleLabel, Name: "Big day", Text: tx}, parentBox); p.role != "AXStaticText" ||
		p.valueKind != valString || p.str != "Big day" || p.label != "" || !p.text {
		t.Errorf("label: %+v", p)
	}
	if p := propsOf(&Node{Role: RoleLabel, Name: "Notes", Text: tx}, parentBox); p.str != "Big day" || p.label != "Notes" {
		t.Errorf("label with a name of its own: %+v", p)
	}
	if p := propsOf(&Node{Role: RoleHeading, Level: 2, Name: "Big day", Text: tx}, parentBox); p.role != "AXHeading" ||
		p.valueKind != valNumber || p.num != 2 || p.label != "Big day" || !p.text {
		t.Errorf("heading: %+v", p)
	}
}

// A toast is announced when it appears and when its text changes, not
// on every update.
func TestAXAnnouncement(t *testing.T) {
	n := &Node{Role: RoleAlert, Name: "Saved"}
	p := propsOf(n, parentBox)
	if got := announcement(n, nil, &p); got != "Saved" {
		t.Errorf("new toast announced %q", got)
	}
	if got := announcement(n, &p, &p); got != "" {
		t.Errorf("unchanged toast announced %q", got)
	}
	n2 := &Node{Role: RoleAlert, Name: "Saved twice"}
	p2 := propsOf(n2, parentBox)
	if got := announcement(n2, &p, &p2); got != "Saved twice" {
		t.Errorf("changed toast announced %q", got)
	}
	b := &Node{Role: RoleButton, Name: "OK"}
	pb := propsOf(b, parentBox)
	if got := announcement(b, nil, &pb); got != "" {
		t.Errorf("button announced %q", got)
	}
}

// A spin button that is also an editable field (a SpinBox's field)
// keeps its numeric value as AXValue; the text only sets the text
// attributes, and the shown text is the value description.
func TestAXSpinButtonValue(t *testing.T) {
	n := &Node{Role: RoleSpinButton, Name: "Copies",
		Value: &Value{Min: 1, Max: 99, Step: 1, Now: 3, Text: "3"},
		Text:  &Text{Value: "3", Caret: 1}}
	p := propsOf(n, parentBox)
	if p.role != "AXIncrementor" {
		t.Errorf("role %q, want AXIncrementor", p.role)
	}
	if p.valueKind != valNumber || p.num != 3 || !p.hasRange || p.min != 1 || p.max != 99 || p.valueDesc != "3" {
		t.Errorf("value: %+v", p)
	}
	if !p.text || p.chars != 1 {
		t.Errorf("text attributes: %+v", p)
	}
	f := propsOf(&Node{Role: RoleTextField, Text: &Text{Value: "abc"}}, parentBox)
	if f.valueKind != valString || f.str != "abc" {
		t.Errorf("text field value: %+v", f)
	}
}

// A terminal is a text area, as Terminal.app exposes its screen, with
// its text as the value.
func TestAXTerminal(t *testing.T) {
	screen := "$ ls\nfile\n$ "
	n := &Node{Role: RoleTerminal, Name: "Terminal", States: Focusable | Editable | Multiline,
		Text: &Text{Value: screen, Caret: len(screen)}}
	p := propsOf(n, parentBox)
	if p.role != "AXTextArea" || p.subrole != "" {
		t.Errorf("role %q subrole %q, want AXTextArea", p.role, p.subrole)
	}
	if p.valueKind != valString || p.str != screen || !p.text || p.chars != uint64(len(screen)) || p.line != 2 {
		t.Errorf("text: %+v", p)
	}
}

// Expanding a row is announced, but not that the rows below it moved into
// other elements (#246): with A closed, B open over B1, and C closed,
// opening A puts A1 into B's element and B into that of C.
func TestAXToggled(t *testing.T) {
	row := func(name string, level int, s State) *axProps {
		p := propsOf(&Node{Role: RoleTreeItem, Name: name, Level: level, States: s}, parentBox)
		return &p
	}
	const open = Expandable | Expanded
	for _, c := range []struct {
		old, p *axProps
		want   bool
	}{
		{row("A", 1, Expandable), row("A", 1, open), true},
		{row("A", 1, open), row("A", 1, Expandable), true},
		{row("A", 1, open), row("A", 1, open), false},
		{row("B", 1, open), row("A1", 2, Expandable), false},
		{row("C", 1, Expandable), row("B", 1, open), false},
		{row("src", 1, Expandable), row("src", 2, open), false},
		{row("A", 1, 0), row("A", 1, open), false},
	} {
		if got := toggled(c.old, c.p); got != c.want {
			t.Errorf("%s (expanded %v) to %s (%v): toggled %v, want %v", c.old.label, c.old.expanded, c.p.label, c.p.expanded, got, c.want)
		}
	}
}
