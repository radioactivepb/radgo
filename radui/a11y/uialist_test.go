package a11y

import (
	"fmt"
	"slices"
	"testing"
)

// A document's list item is one element with its text, which starts with
// the marker, and says where in the list it is (#300).
func TestUIADocumentListItem300(t *testing.T) {
	r := newRig(t)
	const s, list, item, link = "• see the link", 100, 101, 102
	// The marker and space are 4 bytes, "see the " 8, "link" 4.
	tr := testTree()
	tr.Nodes[1].Children = append(tr.Nodes[1].Children, list)
	tr.Nodes[list] = &Node{ID: list, Role: RoleList, Children: []uint64{item}}
	tr.Nodes[item] = &Node{ID: item, Role: RoleListItem, Name: s, Pos: 2, SetSize: 3, Children: []uint64{link},
		Text: &Text{Value: s, Runs: []TextRun{{Start: 12, End: 16, Link: link}}}}
	tr.Nodes[link] = &Node{ID: link, Role: RoleLink, Name: "link", Actions: []Action{Click}}
	r.ad.Update(1, tr)
	r.flush()
	el := r.element(r.root(rigHWND), item)
	for id, want := range map[int32]any{
		uiaControlTypePropertyID:   int32(uiaListItemControlTypeID),
		uiaNamePropertyID:          s,
		uiaPositionInSetPropertyID: int32(2),
		uiaSizeOfSetPropertyID:     int32(3),
	} {
		if v, hr := prop(el, id); hr != sOK || v != want {
			t.Errorf("property %d = %v (%#x), want %v", id, v, hr, want)
		}
	}
	// Only a list item with a place has one.
	for _, id := range []uint64{list, link} {
		if v, _ := prop(r.element(r.root(rigHWND), id), uiaPositionInSetPropertyID); v != nil {
			t.Errorf("node %d has a place: %v", id, v)
		}
	}
	if r.pattern(el, uiaValuePatternID) != 0 || r.pattern(el, uiaInvokePatternID) != 0 || r.pattern(el, uiaSelectionItemPatternID) != 0 {
		t.Error("a document's list item serves more than Text")
	}
	tp := r.pattern(el, uiaTextPatternID)
	if tp == 0 {
		t.Fatal("no Text pattern")
	}
	out := testMem.alloc(ptrSize)
	comCall(tp, 7, out) // DocumentRange
	doc := r.keep(readWord(out))
	if hr := hresult(comCall(doc, 20, out)); hr != sOK { // GetChildren
		t.Fatalf("GetChildren: %#x", hr)
	}
	sa := readWord(out)
	if k := len(arrayWords(sa)); k != 1 {
		t.Errorf("the item's text has %d children", k)
	}
	outside.destroyArray(sa)
	// The link is one Format unit, the marker before it plain text.
	for b := 12; b < 16; b++ {
		if st, en := formatSpan(tr.Nodes[item].Text, b); st != 12 || en != 16 {
			t.Errorf("format unit at %d: [%d %d)", b, st, en)
		}
	}
}

// A list item that moves in its list says so.
func TestUIAListPlaceEvents300(t *testing.T) {
	if pos, size, ok := placeInList(&Node{Role: RoleListItem, Pos: 1, SetSize: 1}); !ok || pos != 1 || size != 1 {
		t.Fatalf("placeInList: %d of %d, %v", pos, size, ok)
	}
	for _, n := range []*Node{
		{Role: RoleListItem},
		{Role: RoleListItem, Pos: 3, SetSize: 2},
		{Role: RoleTreeItem, Pos: 1, SetSize: 2}, // a tree's rows are not siblings
		{Role: RoleTableRow, Pos: 1, SetSize: 2},
	} {
		if _, _, ok := placeInList(n); ok {
			t.Errorf("%+v has a place", n)
		}
	}

	r := newRig(t)
	tr := testTree()
	tr.Nodes[1].Children = append(tr.Nodes[1].Children, 101)
	tr.Nodes[101] = &Node{ID: 101, Role: RoleListItem, Name: "• a", Pos: 1, SetSize: 1}
	r.ad.Update(1, tr)
	r.flush()
	r.element(r.root(rigHWND), 101) // a client has seen it
	r.u.events, r.u.structs, r.u.props = nil, nil, nil
	r.ad.Update(1, change(tr, func(n Node) Node { n.Pos, n.SetSize = 2, 3; return n }, 101))
	r.flush()
	want := []string{
		fmt.Sprint(uiaPositionInSetPropertyID, " ", 2),
		fmt.Sprint(uiaSizeOfSetPropertyID, " ", 3),
	}
	if !slices.Equal(r.u.props, want) {
		t.Errorf("property events %q, want %q", r.u.props, want)
	}
}
