package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// An ordered list right after another one starts again at its own number,
// also when that is 1 (CommonMark: "1." and "1)" are two lists).
func TestRichListStartsAgainAtOne(t *testing.T) {
	numbers := func(e *RichEditor) (ns []int) {
		for k, f := range e.doc.paras {
			if f.Kind == BlockItem && f.Ordered {
				ns = append(ns, e.number(k))
			}
		}
		return ns
	}
	for _, c := range []struct {
		md   string
		want []int
	}{
		{"1. a\n\n1) b\n", []int{1, 1}},
		{"1. a\n2. b\n\n1) x\n2) y\n\n1. z\n", []int{1, 2, 1, 2, 1}},
		{"3. a\n\n1) b\n", []int{3, 1}},
		{"1. a\n   1. x\n   2. y\n\n   1) z\n2. b\n", []int{1, 1, 2, 1, 2}},
		{"> 1. a\n>\n> 1) b\n", []int{1, 1}},
		{"1. a\n\ntext\n\n1. b\n", []int{1, 1}},
		{"- a\n\n1. b\n", []int{1}},
		{"> 1. a\n\n> 1. b\n", []int{1, 1}},
	} {
		e, _ := richEditorRoot(t, c.md)
		if got := numbers(e); !slices.Equal(got, c.want) {
			t.Errorf("%q shows %v, want %v", c.md, got, c.want)
		}
		e3, _ := richEditorRoot(t, "")
		e3.SetBlocks(e.Blocks())
		if got := numbers(e3); !slices.Equal(got, c.want) || e3.Markdown() != e.Markdown() {
			t.Errorf("%q through Blocks shows %v and writes %q, want %v", c.md, got, e3.Markdown(), c.want)
		}
		out := e.Markdown()
		e2, _ := richEditorRoot(t, out)
		if got := numbers(e2); !slices.Equal(got, c.want) || e2.HTML() != e.HTML() || e2.Markdown() != out {
			t.Errorf("%q writes %q, which shows %v, want %v", c.md, out, got, c.want)
		}
	}

	// Typed: Enter in the empty item ends the list, an empty line stays.
	e, r := richEditorRoot(t, "")
	for _, k := range "1. a\n\n\n1. b" {
		if k == '\n' {
			press(r, window.KeyEnter, 0)
		} else {
			typeText(r, string(k))
		}
	}
	e2, _ := richEditorRoot(t, e.Markdown())
	if got := numbers(e2); !slices.Equal(got, []int{1, 1}) {
		t.Errorf("typed 1, 1; %q shows %v", e.Markdown(), got)
	}
}
