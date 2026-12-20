package a11y

import (
	"fmt"
	"slices"
	"testing"
)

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

// TestUIADialogWindowRootProvider reads IsDialog through the root
// element's GetPropertyValue, which answers only a few properties
// itself and leaves the rest to the host provider.
func TestUIADialogWindowRootProvider(t *testing.T) {
	r := newRig(t)
	tr := testTree()
	tr.Nodes[tr.Root].States |= Modal
	r.ad.Update(1, tr)
	r.flush()
	root := r.root(rigHWND)
	if v, hr := prop(root, uiaIsDialogPropertyID); hr != sOK || v != true {
		t.Errorf("modal window root IsDialog %v %#x, want true", v, hr)
	}
	r.u.props = nil
	plain := change(tr, func(n Node) Node { n.States &^= Modal; return n }, tr.Root)
	r.ad.Update(1, plain)
	r.flush()
	if want := fmt.Sprint(uiaIsDialogPropertyID, " false"); !slices.Contains(r.u.props, want) {
		t.Errorf("property events %q, want %q", r.u.props, want)
	}
	if v, _ := prop(root, uiaIsDialogPropertyID); v != nil {
		t.Errorf("plain window root IsDialog %v, want empty (the host answers)", v)
	}
}
