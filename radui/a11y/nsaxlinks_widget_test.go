package a11y_test

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// linkHost is a widget.Host that shows nothing.
type linkHost struct{ s *gfx.Surface }

func (h linkHost) Size() (int, int)          { return h.s.Size() }
func (h linkHost) Scale() float64            { return 1 }
func (h linkHost) Framebuffer() *gfx.Surface { return h.s }
func (h linkHost) Present() error            { return nil }
func (h linkHost) FramePending() bool        { return false }
func (h linkHost) SetCursor(window.Cursor)   {}

// The links of a MarkdownView's paragraphs and list items are siblings of
// the text around them on macOS, not children of static text, which
// VoiceOver does not look into (#467).
func TestAXMarkdownLinks(t *testing.T) {
	v := widget.NewMarkdownView("see the [docs](https://example.com) today\n\n" +
		"- read the [guide](https://example.com/g) first\n\n[only](https://example.com/o)\n")
	fonts, err := testfont.Fonts() // CI has none of its own
	if err != nil {
		t.Fatal(err)
	}
	r := widget.NewRoot(linkHost{gfx.NewSurface(600, 400)}, widget.NewThemeFonts(widget.Light, fonts.Regular, fonts.Bold, fonts.Mono))
	r.SetContent(v)
	r.Layout()
	tr := a11y.SplitLinks(r.AccessTree("links"))
	var got []string
	var walk func(id uint64)
	walk = func(id uint64) {
		n := tr.Nodes[id]
		switch n.Role {
		case a11y.RoleLabel, a11y.RoleLink:
			if n.Name != "•" {
				got = append(got, fmt.Sprintf("%v %s", n.Role == a11y.RoleLink, n.Name))
			}
			if len(n.Children) > 0 {
				t.Errorf("%q still holds %d nodes", n.Name, len(n.Children))
			}
			if n.Role == a11y.RoleLabel && n.Bounds.Empty() {
				t.Errorf("%q has no bounds", n.Name)
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(tr.Root)
	items := 0
	for _, n := range tr.Nodes {
		// The list's item stays one, with its name and its Text, which
		// marks a document's list.
		if n.Role == a11y.RoleListItem {
			items++
			if n.Name != "• read the guide first" || n.Text == nil || len(n.Children) != 3 {
				t.Errorf("the list item is %q, text %v, with %d nodes, want its name, its text, 3", n.Name, n.Text != nil, len(n.Children))
			}
		}
	}
	if items != 1 {
		t.Errorf("%d list items, want 1", items)
	}
	want := []string{"false see the", "true docs", "false today",
		"false • read the", "true guide", "false first", "true only"}
	if !slices.Equal(got, want) {
		t.Errorf("read in turn (is it a link, name):\n got %q\nwant %q", got, want)
	}
}
