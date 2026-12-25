package widget

import (
	"image"
	"runtime"
	"slices"
	"strings"
	"testing"
	"weak"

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

// The runs say where in the text each picture with a node is (#436), as
// they do for a link. A linked picture is its link's.
func TestRichEditorPicturePlace(t *testing.T) {
	e := NewRichEditor(nil)
	e.SetMarkdown("see ![a kite](k.png) and ![](d.png)\n\n# ![a cat](c.png)\n\n[![a dog](f.png)](http://dog)")
	r, _ := newTestRoot(t, 400, 300, e)
	places := func() (pictures []string, linked int) {
		t.Helper()
		tree := r.AccessTree("x")
		for _, n := range tree.Nodes {
			if n.Text == nil {
				continue
			}
			for _, run := range n.Text.Runs {
				if run.Link != 0 {
					linked++
				}
				if run.Image == 0 {
					continue
				}
				pic := tree.Nodes[run.Image]
				if run.Link != 0 || pic == nil || pic.Role != a11y.RoleImage || !slices.Contains(n.Children, run.Image) {
					t.Fatalf("run %+v: node %+v", run, pic)
				}
				if got := n.Text.Value[run.Start:run.End]; got != "\ufffc" {
					t.Errorf("%s is at %q", pic.Name, got)
				}
				before := n.Text.Value[:run.Start]
				pictures = append(pictures, before[strings.LastIndexByte(before, '\n')+1:]+pic.Name)
			}
		}
		return pictures, linked
	}
	pictures, linked := places()
	if want := []string{"see a kite", "a cat"}; !slices.Equal(pictures, want) || linked != 1 {
		t.Errorf("pictures %q and %d linked runs, want %q and 1", pictures, linked, want)
	}
	// Typing before a picture moves its place with it.
	e.Select(0, 0)
	e.area.ed.insert("so ", 0)
	if pictures, _ = places(); !slices.Equal(pictures, []string{"so see a kite", "a cat"}) {
		t.Errorf("after typing %q", pictures)
	}
}

// accessParts returns the link and image nodes of r's window.
func accessParts(r *Root) map[string]*a11y.Node {
	out := map[string]*a11y.Node{}
	for _, n := range r.AccessTree("x").Nodes {
		if n.Role == a11y.RoleLink || n.Role == a11y.RoleImage {
			out[n.Name] = n
		}
	}
	return out
}

// A picture that becomes a link is another node, since the adapters tell
// nobody of a changed role; as a picture again it has its first node.
func TestRichEditorPictureToLink(t *testing.T) {
	e := NewRichEditor(nil)
	e.SetMarkdown("![cat](c.png)")
	r, _ := newTestRoot(t, 400, 300, e)
	pic := accessParts(r)["cat"]
	e.SelectAll()
	e.SetLink("http://x")
	link := accessParts(r)["cat"]
	if pic == nil || link == nil || pic.Role != a11y.RoleImage || link.Role != a11y.RoleLink {
		t.Fatalf("picture %+v, link %+v", pic, link)
	}
	if link.ID == pic.ID {
		t.Error("the link has the picture's node")
	}
	e.Undo()
	if n := accessParts(r)["cat"]; n == nil || n.ID != pic.ID || n.Role != a11y.RoleImage {
		t.Errorf("after Undo %+v, want the node %d", n, pic.ID)
	}
	e.Redo()
	if n := accessParts(r)["cat"]; n == nil || n.ID != link.ID || n.Role != a11y.RoleLink {
		t.Errorf("after Redo %+v, want the node %d", n, link.ID)
	}
}

// Blank alternative text is none, as in RichText, and a linked picture
// without any has a name for every kind of target.
func TestRichEditorPictureBlankName(t *testing.T) {
	e := NewRichEditor(nil)
	r, _ := newTestRoot(t, 400, 300, e)
	e.InsertImage(" ", InlineImage{Src: "a.png"})
	if got := accessParts(r); len(got) != 0 {
		t.Errorf("nodes %v for a picture with a blank name", got)
	}
	e.SelectAll()
	e.SetLink(42)
	if got := accessParts(r); len(got) != 1 || got["image"] == nil {
		t.Errorf("nodes %v, want one link named image", got)
	}
}

// The nodes remembered for deleted pictures do not keep the pictures.
func TestRichEditorDeletedPictureFreed(t *testing.T) {
	e := NewRichEditor(nil)
	px := image.NewRGBA(image.Rect(0, 0, 9, 9))
	img := weak.Make(px)
	r, _ := newTestRoot(t, 400, 300, e)
	e.InsertImage("cat", InlineImage{Image: px})
	px = nil
	accessParts(r)
	e.Replace(0, len(e.Text()), "")
	accessParts(r)
	if len(e.ax.gone) != 1 {
		t.Fatalf("%d nodes remembered, want 1", len(e.ax.gone))
	}
	// Later edits push it out of the history and of the model's buffers.
	for range maxUndo + 10 {
		e.InsertText("a")
		e.InsertText("\n")
	}
	r.Frame()
	for range 10 {
		runtime.GC()
		if img.Value() == nil {
			return
		}
	}
	t.Error("the deleted picture is still in memory")
	runtime.KeepAlive(r) // and with it the editor
}
