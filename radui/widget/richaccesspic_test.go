package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// A picture in a RichEditor is named by its alternative text, in a link
// or not, and never by the U+FFFC that stands for it in the text (#312).
func TestRichEditorPictureNames(t *testing.T) {
	e := NewRichEditor(nil)
	e.SetMarkdown("see [![build passing](b.png)](http://ci) now\n\n![a cat](c.png) and ![](d.png)\n\n[![](e.png)](http://bare) [a ![dog](f.png) here](http://dog)")
	r, _ := newTestRoot(t, 400, 300, e)
	// The nodes under the editing area, in their order there.
	nodes := func() (links, images []string, ids []uint64) {
		tree := r.AccessTree("x")
		var walk func(id uint64)
		walk = func(id uint64) {
			n := tree.Nodes[id]
			switch n.Role {
			case a11y.RoleLink:
				links = append(links, n.Name)
				ids = append(ids, n.ID)
			case a11y.RoleImage:
				images = append(images, n.Name)
				ids = append(ids, n.ID)
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(tree.Root)
		return
	}
	links, images, ids := nodes()
	if want := []string{"build passing", "http://bare", "a dog here"}; !slices.Equal(links, want) {
		t.Errorf("links %q, want %q", links, want)
	}
	if want := []string{"a cat"}; !slices.Equal(images, want) {
		t.Errorf("images %q, want %q", images, want)
	}
	// Typing before them leaves each its node.
	e.Select(0, 0)
	e.area.ed.insert("so ", 0)
	_, _, after := nodes()
	if !slices.Equal(ids, after) {
		t.Errorf("node IDs changed with typing: %v, then %v", ids, after)
	}
}
