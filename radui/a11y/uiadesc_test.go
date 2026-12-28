package a11y

import (
	"fmt"
	"slices"
	"testing"
)

// Narrator reads a row's Name only, and nothing of a new HelpText: a row's
// Description is in its Name, and a new one of another node with the focus
// is raised as a notification, a text field's once the typing pauses
// (radgo #657).
func TestUIADescription(t *testing.T) {
	r := newRig(t)
	root := r.root(rigHWND)
	show := func(focus uint64, typed, match, value, hint string) {
		t := &Tree{Root: 1, Focus: focus, Nodes: map[uint64]*Node{
			1: {ID: 1, Role: RoleWindow, Name: "Settings", States: Active, Children: []uint64{2, 3, 5}},
			2: {ID: 2, Role: RoleTextField, Name: "Search", Description: match, States: Focusable | Editable, Text: &Text{Value: typed}},
			3: {ID: 3, Role: RoleList, Name: "All", Children: []uint64{4}},
			4: {ID: 4, Role: RoleListItem, Name: "Size", Description: value, Pos: 1, SetSize: 1, States: Focusable},
			5: {ID: 5, Role: RoleButton, Name: "Colour", Description: hint, States: Focusable},
		}}
		t.Nodes[focus].States |= Focused
		r.ad.Update(1, t)
	}
	show(4, "", "", "12", "red")
	r.flush()
	row, button := r.element(root, 4), r.element(root, 5) // a client has seen them
	r.element(root, 2)
	for id, want := range map[int32]any{uiaNamePropertyID: "Size, 12", uiaHelpTextPropertyID: nil} {
		if v, _ := prop(row, id); v != want {
			t.Errorf("row property %d = %v, want %v", id, v, want)
		}
	}
	if v, _ := prop(button, uiaHelpTextPropertyID); v != "red" {
		t.Errorf("button help %v", v)
	}
	step := func(what string, notes, props []string, focus uint64, typed, match, value, hint string) {
		t.Helper()
		r.flush()
		r.u.mu.Lock()
		r.u.notes, r.u.noteHow, r.u.props = nil, nil, nil
		r.u.mu.Unlock()
		show(focus, typed, match, value, hint)
		got := r.notesOf(len(notes))
		r.flush()
		r.u.mu.Lock()
		defer r.u.mu.Unlock()
		if !slices.Equal(got, notes) {
			t.Errorf("%s: notifications %q, want %q", what, got, notes)
		}
		if props != nil && !slices.Equal(r.u.props, props) {
			t.Errorf("%s: property events %q, want %q", what, r.u.props, props)
		}
	}
	how := fmt.Sprintf(" (%d %d %s)", notificationKindActionCompleted, notificationProcessingMostRecent, descriptionActivity)
	step("a row's value", nil, []string{fmt.Sprint(uiaNamePropertyID, ` "Size, 12.5"`)}, 4, "", "", "12.5", "red")
	step("to the button", nil, nil, 5, "", "", "12.5", "red")
	step("its description", []string{"blue" + how}, []string{fmt.Sprint(uiaHelpTextPropertyID, ` "blue"`)}, 5, "", "", "12.5", "blue")
	step("without the focus", nil, nil, 4, "", "", "12.5", "green")
	step("to the field", nil, nil, 2, "", "", "12.5", "green")
	step("typed", []string{"New Tab" + how}, nil, 2, "n", "New Tab", "12.5", "green")
}
