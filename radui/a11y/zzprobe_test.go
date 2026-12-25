package a11y

// PROBE CODE, throwaway: see zzprobe.go.

import (
	"fmt"
	"slices"
	"testing"
)

func TestZZProbe(t *testing.T) {
	defer func(was string) { zzTry = was }(zzTry)
	const list, apple, pass = 100, 101, 102
	for _, try := range []string{"", "sel", "focus", "lct"} {
		zzTry = try
		r := newRig(t)
		tr := testTree()
		tr.Nodes[1].Children = append(tr.Nodes[1].Children, list, pass)
		tr.Nodes[list] = &Node{ID: list, Role: RoleList, Children: []uint64{apple}}
		tr.Nodes[apple] = &Node{ID: apple, Role: RoleListItem, Name: "Apple", States: Selectable | Focusable}
		tr.Nodes[pass] = &Node{ID: pass, Role: RolePassword, Name: "Secret word"}
		tr.Focus = apple
		r.ad.Update(1, tr)
		r.flush()
		r.element(r.root(rigHWND), apple) // a client has seen it
		r.u.events, r.u.structs, r.u.props = nil, nil, nil
		r.ad.Update(1, change(tr, func(n Node) Node { n.States |= Selected; return n }, apple))
		r.flush()

		events := []int32{uiaSelectionItemElementSelectedEventID}
		var props []string
		if try == "sel" {
			props = []string{fmt.Sprint(zzSelectionItemIsSelectedPropertyID, " ", true)}
		}
		if try == "focus" {
			events = append(events, uiaAutomationFocusChangedEventID)
		}
		if !slices.Equal(r.u.events, events) || !slices.Equal(r.u.props, props) {
			t.Errorf("%q: events %v, properties %q; want %v, %q", try, r.u.events, r.u.props, events, props)
		}
		v, _ := prop(r.element(r.root(rigHWND), pass), uiaLocalizedControlTypePropertyID)
		if want := try == "lct"; (v == "password box") != want {
			t.Errorf("%q: LocalizedControlType %v", try, v)
		}
	}
}
