package a11y

import "testing"

// TestUIADialogWindowRoot checks UIA's IsDialog: true for a dialog node
// and for a RoleWindow root with the Modal state (a dialog in a window
// of its own), false for a plain window.
func TestUIADialogWindowRoot(t *testing.T) {
	for _, c := range []struct {
		n    Node
		want bool
	}{
		{Node{Role: RoleWindow}, false},
		{Node{Role: RoleWindow, States: Modal}, true},
		{Node{Role: RoleDialog}, true},
		{Node{Role: RoleGroup, States: Modal}, false},
	} {
		if v := property(&c.n, uiaIsDialogPropertyID, false, ""); v != pBool(c.want) {
			t.Errorf("%v states %v: IsDialog %v, want %v", c.n.Role, c.n.States, v, c.want)
		}
		if v := property(&c.n, uiaControlTypePropertyID, false, ""); c.n.Role == RoleWindow && v != pI4(uiaWindowControlTypeID) {
			t.Errorf("window control type %v", v)
		}
	}
}
