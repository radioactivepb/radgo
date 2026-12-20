package widget

import "testing"

// A hierarchy with a cycle (/a/b links back to /a) must not make
// flatten recurse forever when the looping node is expanded (#218): the
// repeated node is shown as a leaf.
func TestIssue218TreeCycle(t *testing.T) {
	kids := map[string][]string{"/a": {"/a/b"}, "/a/b": {"/a"}}
	calls := 0
	tr := NewTree([]string{"/a"}, func(n string) []string {
		calls++
		if calls > 10000 {
			panic("Children called more than 10000 times: unbounded recursion")
		}
		return kids[n]
	}, func(n string) string { return n })
	newTestRoot(t, 300, 300, tr)
	tr.SetExpanded("/a", true)
	tr.SetExpanded("/a/b", true)
	if len(tr.flat) != 3 {
		t.Fatalf("rows = %d, want 3 (/a, /a/b, /a again)", len(tr.flat))
	}
	r := tr.flat[2]
	if r.node != "/a" || r.depth != 2 || r.parent != 1 || r.kids {
		t.Errorf("repeated row = %+v, want /a at depth 2 under row 1, as a leaf", r)
	}
	// A sibling repeated elsewhere (not an ancestor) still expands.
	kids["/c"] = []string{"/a"}
	tr.SetRoots([]string{"/a", "/c"})
	tr.SetExpanded("/c", true)
	var got []string
	for _, r := range tr.flat {
		got = append(got, r.node)
	}
	want := []string{"/a", "/a/b", "/a", "/c", "/a", "/a/b", "/a"}
	if len(got) != len(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rows = %v, want %v", got, want)
		}
	}
	if !tr.flat[4].kids || tr.flat[6].kids {
		t.Errorf("under /c, /a should be expandable and its repeat a leaf: %+v", tr.flat)
	}
}
