package widget

import "testing"

// docMarkers collects the bullet text of every docItem under w.
func docMarkers(w Widget, out *[]string) {
	if it, ok := w.(*docItem); ok {
		if l, ok := it.marker.(*Label); ok {
			*out = append(*out, l.Text())
		}
	}
	for _, c := range w.WidgetBase().Children() {
		docMarkers(c, out)
	}
}

// #144: the bullet follows the nesting of the list being built; it is
// carried down the build and does not depend on a search of d.blocks.
func TestDocViewListBulletDepth(t *testing.T) {
	inner := Block{Kind: BlockList, Children: []Block{{Kind: BlockItem}}}
	outer := &Block{Kind: BlockList, Children: []Block{{Kind: BlockItem, Children: []Block{inner}}}}
	d := NewDocView()
	var got []string
	docMarkers(d.list(outer), &got)
	if len(got) != 2 || got[0] != "•" || got[1] != "◦" {
		t.Fatalf("markers %q", got)
	}
	if d.listLevel != 0 {
		t.Fatalf("listLevel %d after build", d.listLevel)
	}
}
