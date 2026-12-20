package html

import "testing"

// TestFindStopsEarly checks that Find and a broken All loop stop at the
// match and visit nothing after it (#194).
func TestFindStopsEarly(t *testing.T) {
	doc := ParseString("<div><p id=a><span>x</span></p><template><p id=t></p></template><p id=b></p><p id=c></p></div>")
	var visited []*Node
	got := doc.Find(func(n *Node) bool {
		visited = append(visited, n)
		v, _ := n.Attrib("id")
		return v == "b"
	})
	if v, _ := got.Attrib("id"); v != "b" {
		t.Fatalf("Find = %v, want p#b", got)
	}
	if visited[len(visited)-1] != got {
		t.Error("Find visited nodes after the match")
	}
	for _, n := range visited {
		if v, _ := n.Attrib("id"); v == "t" || v == "c" {
			t.Errorf("Find visited p#%s", v)
		}
	}
	if doc.Find(func(*Node) bool { return false }) != nil {
		t.Error("Find with no match is not nil")
	}
	if (&Node{Type: ElementNode}).Find(func(*Node) bool { return true }) != nil {
		t.Error("Find on a childless node is not nil")
	}

	// All gives the same order as Descendants, and break stops it.
	var want []*Node
	doc.Descendants(func(n *Node) bool { want = append(want, n); return true })
	i := 0
	for n := range doc.All() {
		if n != want[i] {
			t.Fatalf("All node %d differs from Descendants", i)
		}
		i++
	}
	if i != len(want) {
		t.Fatalf("All visited %d nodes, want %d", i, len(want))
	}
	i = 0
	for range doc.All() {
		i++
		if i == 3 {
			break
		}
	}
	if i != 3 {
		t.Errorf("break: %d iterations", i)
	}

	// The loop body may detach the node it is given.
	frag := ParseString("<p>1</p><p>2</p><p>3</p>")
	body := frag.Find(func(n *Node) bool { return n.IsHTML("body") })
	for n := range body.All() {
		if n.IsHTML("p") {
			n.Remove()
		}
	}
	if body.FirstChild != nil {
		t.Errorf("removing in the loop left %s", OuterHTML(body))
	}
}
