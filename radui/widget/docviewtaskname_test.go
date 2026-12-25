package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// A task's check box is named after its task, and in the tree the task's
// text follows it, or is the text of the list item it is in, by which the
// Linux adapter relates the two (#468).
func TestDocViewTaskNames(t *testing.T) {
	task := func(blocks ...Block) Block { return Block{Kind: BlockItem, Task: true, Children: blocks} }
	para := func(spans ...Span) Block { return Block{Kind: BlockParagraph, Spans: spans} }
	custom := task(para(Plain("Own body")))
	dv := NewDocView(Block{Kind: BlockList, Children: []Block{
		task(para(Plain("finished task"))),
		task(para(Plain("see the "), Link("docs", "https://x.org"), Plain(" today")),
			para(Plain("more"))),
		task(),
		custom,
	}})
	dv.Custom = func(b *Block) Widget {
		if len(b.Children) == 1 && joinSpans(b.Children[0].Spans) == "Own body" {
			return NewLabel("drawn by the app")
		}
		return nil
	}
	r, _ := newTestRoot(t, 600, 600, dv)
	tr := r.AccessTree("w")
	var names []string
	for _, n := range tr.Nodes {
		if n.Role != a11y.RoleCheckBox {
			continue
		}
		names = append(names, n.Name)
	}
	slices.Sort(names)
	if want := []string{"Done", "Own body", "finished task", "see the docs today"}; !slices.Equal(names, want) {
		t.Errorf("check boxes %q, want %q\n%s", names, want, dump(tr))
	}
	for _, p := range tr.Nodes {
		for i, id := range p.Children {
			box := tr.Nodes[id]
			if box.Role != a11y.RoleCheckBox || box.Name == "Done" || box.Name == "Own body" {
				continue
			}
			if p.Role == a11y.RoleListItem && p.Text != nil && p.Text.Value == box.Name {
				continue
			}
			if i+1 == len(p.Children) {
				t.Errorf("no text follows %q\n%s", box.Name, dump(tr))
				continue
			}
			if next := tr.Nodes[p.Children[i+1]]; next.Role != a11y.RoleLabel || next.Name != box.Name {
				t.Errorf("%q is followed by %q\n%s", box.Name, next.Name, dump(tr))
			}
		}
	}
}
