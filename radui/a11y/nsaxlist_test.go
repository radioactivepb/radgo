package a11y

import (
	"strings"
	"testing"
)

// The parts of macOS's handling of a document's list items that run
// anywhere (#300).
func TestListItemTextMacOS300(t *testing.T) {
	text := &Text{Value: "• link", Runs: []TextRun{{Start: 4, End: 8, Link: 9}}}
	for _, c := range []struct {
		n    Node
		want bool
	}{
		{Node{}, false}, // no text
		{Node{Text: text}, true},
		{Node{Text: text, Children: []uint64{9}}, true},
		{Node{Text: text, Children: []uint64{9, 10}}, false}, // a nested list too
		{Node{Text: &Text{Value: "• x"}, Children: []uint64{10}}, false},
		{Node{Text: &Text{Value: "• \ufffc", Runs: []TextRun{{Start: 4, End: 7, Image: 9}}}, Children: []uint64{9}}, true},
	} {
		if got := onlyTextParts(&c.n); got != c.want {
			t.Errorf("onlyTextParts(%+v) = %v", c.n, got)
		}
	}
	// A dialog's message has its document's list items in it, but not the
	// rows of a list box.
	tr := &Tree{Nodes: map[uint64]*Node{
		2: {ID: 2, Role: RoleList, Children: []uint64{3, 4}},
		3: {ID: 3, Role: RoleListItem, Name: "• first", Text: &Text{Value: "• first"}},
		4: {ID: 4, Role: RoleListItem, Name: "row"},
	}}
	got := dialogText(tr, &Node{Name: "Notes", Children: []uint64{2}}, "dialog")
	if !strings.Contains(got, "• first") || strings.Contains(got, "row") {
		t.Errorf("dialog text %q", got)
	}
}

// A document's list stays a list on macOS, although its items say how
// many they are: as a table's row, an item with a link would show the
// link alone (#300, #272).
func TestDocumentListIsNoTable300(t *testing.T) {
	tr := &Tree{Nodes: map[uint64]*Node{
		2: {ID: 2, Role: RoleList, Children: []uint64{3, 4}},
		3: {ID: 3, Role: RoleListItem, Name: "•", Pos: 1, SetSize: 2, Text: &Text{Value: "•"}},
		4: {ID: 4, Role: RoleListItem, Name: "• b", Pos: 2, SetSize: 2, Text: &Text{Value: "• b"}},
	}}
	if listTable(tr, tr.Nodes[2]) {
		t.Error("a document's list is a table")
	}
	if !documentList(tr, tr.Nodes[2]) {
		t.Error("a document's list is not marked as one")
	}
	tr.Nodes[3].Text, tr.Nodes[4].Text = nil, nil
	if !listTable(tr, tr.Nodes[2]) {
		t.Error("a list of rows is no table")
	}
	if documentList(tr, tr.Nodes[2]) {
		t.Error("a list of rows is marked as a document's")
	}
}
