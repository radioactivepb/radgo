package widget

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// richNode returns the accessibility node of e's editing area.
func richNode(t testing.TB, r *Root) (*a11y.Tree, *a11y.Node) {
	tree := r.AccessTree("t")
	for _, n := range tree.Nodes {
		if n.Role == a11y.RoleTextArea {
			return tree, n
		}
	}
	t.Fatal("no text area node")
	return nil, nil
}

// describeRuns writes the runs as their text and attributes.
func describeRuns(n *a11y.Node) (out []string) {
	for _, r := range n.Text.Runs {
		s := fmt.Sprintf("%s:%d", n.Text.Value[r.Start:r.End], r.Attrs)
		if r.Heading > 0 {
			s += fmt.Sprintf(":h%d", r.Heading)
		}
		if r.Block != 0 {
			s += fmt.Sprintf(":b%d", r.Block)
		}
		if r.Link != 0 {
			s += ":link"
		}
		out = append(out, s)
	}
	return out
}

func TestRichEditorAccessRuns(t *testing.T) {
	// An emoji and a combining accent come before the runs.
	e, r := richEditorRoot(t, "# Title\n\n\U0001F600 e\u0301 **bo** *it* ~~no~~ `c` [a **b**](https://x.org)\n\n- one\n\n1) two\n\n> q\n")
	_, n := richNode(t, r)
	want := []string{"Title:0:h1", "bo:1", "it:2", "no:4", "c:8", "a :0:link", "b:1:link", "one:0:b1", "two:0:b2", "q:0:b3"}
	if got := describeRuns(n); !slices.Equal(got, want) {
		t.Errorf("runs %q\nwant %q", got, want)
	}
	// The formats follow an undo and a format command.
	i := strings.Index(e.Text(), "bo")
	e.Select(i, i+2)
	e.ToggleFormat(FormatBold)
	_, n = richNode(t, r)
	if slices.Contains(describeRuns(n), "bo:1") {
		t.Error("bold run after bold was taken off")
	}
	e.Undo()
	_, n = richNode(t, r)
	if !slices.Contains(describeRuns(n), "bo:1") {
		t.Error("no bold run after undo")
	}
}

// A link's node keeps its ID while other text changes, and is followed
// by it: the key goes with the link's start, which edits before it move.
func TestRichEditorAccessLinkIDs(t *testing.T) {
	e, r := richEditorRoot(t, "[one](/1) and [two](/2)\n")
	var opened any
	e.OnLink = func(v any) { opened = v }
	links := func() (ids []uint64, names []string) {
		tree, n := richNode(t, r)
		for _, id := range n.Children {
			ids = append(ids, id)
			names = append(names, tree.Nodes[id].Name)
		}
		return
	}
	ids, names := links()
	if !slices.Equal(names, []string{"one", "two"}) {
		t.Fatalf("links %q", names)
	}
	e.Select(0, 0)
	e.InsertText("x\ny ")
	e.Select(len(e.Text()), len(e.Text()))
	e.InsertText(" z")
	got, _ := links()
	if !slices.Equal(got, ids) {
		t.Errorf("IDs %v became %v", ids, got)
	}
	// Deleting the first link leaves the second its ID.
	i := strings.Index(e.Text(), "one")
	e.Select(i, i+3)
	e.InsertText("")
	got, names = links()
	if !slices.Equal(got, ids[1:]) || !slices.Equal(names, []string{"two"}) {
		t.Errorf("after delete: %v %q, want %v", got, names, ids[1:])
	}
	r.HandleAccess(a11y.Request{Node: ids[1], Kind: a11y.DoAction, Action: a11y.Click})
	if opened != "/2" {
		t.Errorf("opened %v", opened)
	}
	// A request for a link that is gone does nothing.
	opened = nil
	r.HandleAccess(a11y.Request{Node: ids[0], Kind: a11y.DoAction, Action: a11y.Click})
	if opened != nil {
		t.Errorf("opened %v", opened)
	}
}

// One build of the tree per key, on a large text with many links.
func BenchmarkRichEditorAccess(b *testing.B) {
	var sb strings.Builder
	for i := range 5500 {
		fmt.Fprintf(&sb, "Some **plain** words that go on for a while, then a [link %d](https://example.org/%d) and more words after it, to make a long paragraph of it all. %s\n\n", i, i, strings.Repeat("x ", 50))
	}
	e := NewRichEditor(nil)
	root, _ := newTestRoot(b, 600, 400, e)
	if err := e.SetMarkdown(sb.String()); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		e.InsertText("a")
		root.AccessTree("t")
	}
}

// A link keeps its node when the text around it goes with it in one
// edit, as Replace All and autoformat make, and when that is undone. A
// deleted link's node does not pass to the next.
func TestRichEditorAccessLinkIDsReplaced(t *testing.T) {
	e, r := richEditorRoot(t, "aa [one](/1) aa [two](/2) aa\n")
	links := func() (ids []uint64) {
		_, n := richNode(t, r)
		return slices.Clone(n.Children)
	}
	ids := links()
	var edits []richEdit
	for _, i := range []int{0, strings.Index(e.Text(), " aa ") + 1, strings.LastIndex(e.Text(), "aa")} {
		edits = append(edits, richEdit{a: i, b: i + 2, s: "b", lo: i, hi: i + 2})
	}
	e.replaceMany(edits, nil)
	if got := links(); !slices.Equal(got, ids) {
		t.Errorf("after replacing all: %v, want %v", got, ids)
	}
	e.Undo()
	if got := links(); !slices.Equal(got, ids) {
		t.Errorf("after undo: %v, want %v", got, ids)
	}
	// Delete the first link and the space after it.
	i := strings.Index(e.Text(), "one")
	e.Select(i, i+4)
	e.InsertText("")
	if got := links(); !slices.Equal(got, ids[1:]) {
		t.Errorf("after delete: %v, want %v", got, ids[1:])
	}
}

// Links that were replaced are found again by target, not by going
// through them all for each new one, which took many seconds here.
func TestRichAccessManyReplacedLinks(t *testing.T) {
	var ax richAccess
	for i := range maxGone {
		ax.key(i, i)
	}
	ax.shift(0, maxGone, 0)
	start := time.Now()
	for i := range maxGone {
		ax.key(i, -1-i)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("%d new links after %d replaced ones took %v", maxGone, maxGone, d)
	}
	// Two links to one target take their keys back in order.
	ax = richAccess{}
	a, b := ax.key(0, "u"), ax.key(2, "u")
	ax.shift(0, 4, 4)
	if x, y := ax.key(0, "u"), ax.key(2, "u"); x != a || y != b {
		t.Errorf("keys %d, %d after the links came back, want %d, %d", x, y, a, b)
	}
}

// taskNodes returns the check box nodes of the text area, as "name" or
// "name [x]".
func taskNodes(t *testing.T, r *Root) (out []string, ids []uint64) {
	tree, n := richNode(t, r)
	for _, id := range n.Children {
		if c := tree.Nodes[id]; c.Role == a11y.RoleCheckBox {
			s := c.Name
			if c.States&a11y.Checked != 0 {
				s += " [x]"
			}
			out, ids = append(out, s), append(ids, id)
		}
	}
	return out, ids
}

// Each checklist item has a check box node that says whether it is
// ticked, keeps its ID as the text around it changes and can be clicked.
func TestRichEditorAccessTasks(t *testing.T) {
	e, r := richEditorRoot(t, "- [ ] [milk](u)\n- [x] eggs\n- bread\n")
	got, ids := taskNodes(t, r)
	if want := []string{"milk", "eggs [x]"}; !slices.Equal(got, want) {
		t.Fatalf("check boxes %q, want %q", got, want)
	}
	e.Select(0, 0)
	typeText(r, "oat ")
	press(r, window.KeyHome, window.ModPrimary)
	press(r, window.KeyEnter, 0) // an item above
	got, after := taskNodes(t, r)
	if want := []string{"Done", "oat milk", "eggs [x]"}; !slices.Equal(got, want) {
		t.Fatalf("after edits: %q, want %q", got, want)
	}
	if after[2] != ids[1] {
		t.Errorf("the item under the edits changed its node: %d, was %d", after[2], ids[1])
	}
	e.area.AccessRequest(int(uint32(after[2]))-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click})
	if got, _ := taskNodes(t, r); got[2] != "eggs" {
		t.Errorf("after Click: %q", got)
	}
	e.Undo()
	if got, _ := taskNodes(t, r); got[2] != "eggs [x]" {
		t.Errorf("after Undo: %q", got)
	}
	e.SetReadOnly(true)
	_, ids = taskNodes(t, r)
	e.area.AccessRequest(int(uint32(ids[2]))-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click})
	tree, _ := richNode(t, r)
	if n := tree.Nodes[ids[2]]; len(n.Actions) != 0 || n.States&a11y.Checked == 0 {
		t.Errorf("read-only: actions %v, states %v", n.Actions, n.States)
	}
}

// Primary+Enter ticks the caret's checklist item and says so; where
// Primary+Enter submits, Primary+Shift+Enter does.
func TestRichEditorTickTaskByKeyboard(t *testing.T) {
	ad := &announceFake{fakeAdapter: &fakeAdapter{active: true}}
	r := announceRoot(t, ad)
	e := NewRichEditor(nil)
	r.SetContent(e)
	r.Layout()
	e.SetMarkdown("- [ ] milk\n")
	e.Focus()
	r.Step(nil)
	ad.take()
	press(r, window.KeyEnter, window.ModPrimary)
	r.Step(nil)
	if got := e.Markdown(); got != "- [x] milk\n" {
		t.Errorf("Primary+Enter: %q", got)
	}
	if got := strings.Join(ad.take(), "|"); !strings.Contains(got, ":Checked:") {
		t.Errorf("announced %q", got)
	}
	sent := 0
	e.OnSubmit = func() { sent++ }
	press(r, window.KeyEnter, window.ModPrimary)
	press(r, window.KeyEnter, window.ModPrimary|window.ModShift)
	r.Step(nil)
	if got := e.Markdown(); sent != 1 || got != "- [ ] milk\n" {
		t.Errorf("with OnSubmit: sent %d, %q", sent, got)
	}
	if got := strings.Join(ad.take(), "|"); !strings.Contains(got, ":Not checked:") {
		t.Errorf("announced %q", got)
	}
}
