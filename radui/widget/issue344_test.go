package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// #344: a Tree taken out of the Root while files are on their way, its
// nodes changed without a Refresh and put back, still gives them to the
// node they were let go on.
func TestLateDropTreeReattached344(t *testing.T) {
	kids := map[string][]string{"a": {"a1", "a2"}}
	tr := NewTree([]string{"a", "b"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.SetExpanded("a", true)
	var got []string
	tr.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	tr.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) { got = append(got, tr.Node(at.Index)) }
	r, _ := dnd235Root(t, 300, 300, tr)
	ev := late342(r, dnd235Row(&tr.List, 2, 0.5)) // on a2
	r.SetContent(NewLabel("elsewhere"))
	r.Layout()
	kids["a"] = []string{"a0", "a1", "a2"}
	r.SetContent(tr)
	r.Layout()
	r.Handle(ev)
	if !slices.Equal(got, []string{"a2"}) {
		t.Errorf("dropped on %v, want a2", got)
	}
}
