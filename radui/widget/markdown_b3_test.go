package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
)

func blocksDepth(bs []Block) int {
	d := 0
	for i := range bs {
		d = max(d, 1+blocksDepth(bs[i].Children))
	}
	return d
}

func blocksText(bs []Block) string {
	var sb strings.Builder
	for i := range bs {
		sb.WriteString(joinSpans(bs[i].Spans))
		sb.WriteString(blocksText(bs[i].Children))
	}
	return sb.String()
}

// #143: nesting is bounded, the rest is shown as plain text.
func TestMarkdownBlocksDepthLimit(t *testing.T) {
	for _, k := range []string{">", "- ", "1. "} {
		src := strings.Repeat(k, 5000) + "deep\n"
		bl := MarkdownBlocks(markdown.Parse([]byte(src), nil))
		if d := blocksDepth(bl); d > markdownMaxDepth+1 {
			t.Fatalf("%q: depth %d", k, d)
		}
		if !strings.Contains(blocksText(bl), "deep") {
			t.Fatalf("%q: text lost", k)
		}
	}
	// Ordinary nesting is untouched.
	bl := MarkdownBlocks(markdown.Parse([]byte("> - a\n>   - b\n"), nil))
	if d := blocksDepth(bl); d < 5 || d > 7 {
		t.Fatalf("shallow depth %d", d)
	}
}
