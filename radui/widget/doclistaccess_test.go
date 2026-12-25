package widget

import (
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// outline is the tree below n, one line a node: indent, role, name and,
// for a list item, its place.
func outline(t *a11y.Tree, id uint64, depth int, out *[]string) {
	n := t.Nodes[id]
	roles := map[a11y.Role]string{a11y.RoleList: "list", a11y.RoleListItem: "item", a11y.RoleLabel: "label",
		a11y.RoleHeading: "heading", a11y.RoleLink: "link", a11y.RoleCheckBox: "checkbox"}
	s := strings.Repeat(" ", max(depth, 0)) + roles[n.Role]
	if n.Name != "" {
		s += " " + n.Name
	}
	if n.Pos > 0 {
		s += " " + string(rune('0'+n.Pos)) + "/" + string(rune('0'+n.SetSize))
	}
	if depth >= 0 {
		*out = append(*out, s)
	}
	for _, c := range n.Children {
		outline(t, c, depth+1, out)
	}
}

func outlineOf(t *a11y.Tree) string {
	var out []string
	outline(t, t.Root, -1, &out)
	return strings.Join(out, "\n")
}

// orphans counts the nodes of t that no parent lists.
func orphans(t *a11y.Tree) int {
	seen := map[uint64]bool{}
	var walk func(uint64)
	walk = func(id uint64) {
		seen[id] = true
		for _, c := range t.Nodes[id].Children {
			walk(c)
		}
	}
	walk(t.Root)
	return len(t.Nodes) - len(seen)
}

// A list in a document is a list of items, each one node that reads its
// marker and text together and says its place (#300). Before, the marker
// was a stop of its own.
func TestDocViewListAccess300(t *testing.T) {
	v := NewMarkdownView("- first item\n- see [the docs](https://x.org)\n  - nested **bold**\n\n" +
		"3. three\n4. four\n\nbetween\n\n- [x] done\n\n- # head\n- one\n\n  two\n")
	r, _ := newTestRoot(t, 600, 800, v)
	tr := r.AccessTree("doc")
	want := `list
 item • first item 1/2
 item • see the docs 2/2
  link the docs
  list
   item ◦ nested bold 1/1
list
 item 3. three 1/2
 item 4. four 2/2
label between
list
 item done 1/3
  checkbox done
 item • 2/3
  heading head
 item • one 3/3
  label two`
	if got := outlineOf(tr); got != want {
		t.Errorf("tree:\n%s\nwant:\n%s", got, want)
	}
	if p := a11y.Check(tr); len(p) != 0 {
		t.Errorf("Check: %v", p)
	}
	if n := orphans(tr); n != 0 {
		t.Errorf("%d nodes are no one's child", n)
	}

	// The item's text is the marker and the paragraph, with the runs and
	// the link where they are in it.
	it := find(tr, a11y.RoleListItem, "• see the docs")
	if it == nil || it.Text == nil || it.Text.Value != it.Name {
		t.Fatalf("item %+v", it)
	}
	link := find(tr, a11y.RoleLink, "the docs")
	if got := runText(it); len(got) != 1 || got[0] != "the docs:L" || it.Text.Runs[0].Link != link.ID {
		t.Errorf("runs %q, link %#x", got, link.ID)
	}
	if n := find(tr, a11y.RoleListItem, "◦ nested bold"); n == nil || n.Text == nil || strings.Join(runText(n), ",") != "bold:b" {
		t.Errorf("nested item %+v", n)
	}

	// Its one line starts with the marker, to the left of the text.
	if len(it.Text.Lines) != 1 {
		t.Fatalf("%d lines", len(it.Text.Lines))
	}
	ln := it.Text.Lines[0]
	after := len("• ")
	if ln.Start != 0 || ln.End != len(it.Name) || len(ln.X) != len(it.Name)+1 {
		t.Fatalf("line %d to %d with %d places, for %d bytes", ln.Start, ln.End, len(ln.X), len(it.Name))
	}
	if !(ln.X[0] < ln.X[len("•")] && ln.X[len("•")] <= ln.X[after] && ln.X[after] < ln.X[after+1]) || !math.IsNaN(ln.X[1]) {
		t.Errorf("places %v", ln.X[:after+2])
	}
	if ln.Bounds.X != ln.X[0] || ln.Bounds.X < it.Bounds.X {
		t.Errorf("line at %v, item at %v", ln.Bounds, it.Bounds)
	}
	if !strings.HasPrefix(link.Name, "the") || link.Bounds.X <= ln.X[after] {
		t.Errorf("link at %v", link.Bounds)
	}

	// Requests: the link is followed, and a selection is of the
	// paragraph, the marker not being part of it.
	var got any
	v.OnLink = func(target any) { got = target }
	r.HandleAccess(a11y.Request{Node: link.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if got != "https://x.org" {
		t.Errorf("followed %v", got)
	}
	var para *RichText
	Walk(v, func(w Widget) bool {
		if rt, ok := w.(*RichText); ok && rt.Text() == "see the docs" {
			para = rt
		}
		return true
	})
	for _, c := range []struct {
		start, end int // in the item's text
		want       string
		a, b       int // in the item's text, as told afterwards
	}{
		{4, 7, "see", 4, 7},
		{0, 7, "see", 4, 7}, // from the marker
		{0, 2, "", 4, 4},    // only the marker
	} {
		r.HandleAccess(a11y.Request{Node: it.ID, Kind: a11y.SetSelection, Start: c.start, End: c.end})
		tx := find(r.AccessTree("doc"), a11y.RoleListItem, it.Name).Text
		if para.SelectedText() != c.want || tx.SelStart != c.a || tx.SelEnd != c.b || tx.Caret != c.b {
			t.Errorf("select %d to %d: %q, %d to %d, caret %d", c.start, c.end, para.SelectedText(), tx.SelStart, tx.SelEnd, tx.Caret)
		}
	}
}

// The item's node follows the document and what is set on its paragraph,
// and leaves no node behind.
func TestDocViewListAccessUpdate300(t *testing.T) {
	v := NewMarkdownView("- one\n- two\n")
	r, _ := newTestRoot(t, 600, 400, v)
	first := find(r.AccessTree("doc"), a11y.RoleListItem, "• one")
	check := func(want string) *a11y.Tree {
		t.Helper()
		tr := r.AccessTree("doc")
		if got := outlineOf(tr); got != want {
			t.Errorf("tree:\n%s\nwant:\n%s", got, want)
		}
		if n := orphans(tr); n != 0 {
			t.Errorf("%d nodes are no one's child in:\n%s", n, outlineOf(tr))
		}
		return tr
	}
	v.SetMarkdown("- one\n- two\n\nafter\n")
	tr := check("list\n item • one 1/2\n item • two 2/2\nlabel after")
	if first == nil || find(tr, a11y.RoleListItem, "• one").ID != first.ID {
		t.Error("an unchanged item got a new node")
	}
	v.SetMarkdown("1. one\n2. three\n3. two\n")
	check("list\n item 1. one 1/3\n item 2. three 2/3\n item 3. two 3/3")
	// A name the app gives the paragraph is heard: it gets its own node
	// back, under an item named by the marker.
	var para *RichText
	Walk(v, func(w Widget) bool {
		if rt, ok := w.(*RichText); ok && para == nil {
			para = rt
		}
		return true
	})
	para.SetLabel("named")
	check("list\n item 1. 1/3\n  label named\n item 2. three 2/3\n item 3. two 3/3")
	para.SetLabel("")
	check("list\n item 1. one 1/3\n item 2. three 2/3\n item 3. two 3/3")
	v.SetMarkdown("")
	check("")
}

// An item that begins with something else than a paragraph has its marker
// as its text, where the marker is.
func TestDocViewListAccessMarkerOnly300(t *testing.T) {
	head := []Block{{Kind: BlockHeading, Level: 1, Spans: []Span{{Text: "head"}}}}
	v := NewDocView()
	v.SetBlocks([]Block{{Kind: BlockList, Children: []Block{{Children: head}, {}, {Task: true, Children: head}}}})
	r, _ := newTestRoot(t, 300, 300, v)
	tr := r.AccessTree("doc")
	list := tr.Nodes[find(tr, a11y.RoleList, "").ID]
	if len(list.Children) != 3 {
		t.Fatalf("%d items", len(list.Children))
	}
	for i, want := range []string{"•", "•", ""} {
		n := tr.Nodes[list.Children[i]]
		if n.Name != want || n.Text == nil || n.Text.Value != want || n.Text.Runs == nil {
			t.Fatalf("item %d: %q, text %+v", i, n.Name, n.Text)
		}
		if n.Refuses&a11y.KindsOf(a11y.SetSelection) == 0 {
			t.Errorf("item %d takes a selection", i)
		}
		if want == "" {
			continue
		}
		if len(n.Text.Lines) != 1 {
			t.Fatalf("item %d has %d lines", i, len(n.Text.Lines))
		}
		ln := n.Text.Lines[0]
		if ln.Start != 0 || ln.End != len(want) || len(ln.X) != len(want)+1 || !(ln.X[0] < ln.X[len(want)]) ||
			ln.Bounds.X != ln.X[0] || ln.Bounds.X+ln.Bounds.W != ln.X[len(want)] || ln.Bounds.H <= 0 || ln.Bounds.Y < n.Bounds.Y {
			t.Errorf("item %d at %v: line %+v", i, n.Bounds, ln)
		}
	}
}
