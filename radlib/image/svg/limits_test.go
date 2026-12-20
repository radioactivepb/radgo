package svg

import (
	"fmt"
	"strings"
	"testing"
)

// countNodes counts the nodes under g, g included.
func countNodes(g *Group) int {
	n := 1
	for _, c := range g.Children {
		if cg, ok := c.(*Group); ok {
			n += countNodes(cg)
		} else {
			n++
		}
	}
	return n
}

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default (100,000)
// and a negative value means no limit, for MaxNodes.
func TestNegativeMaxNodesUnlimited(t *testing.T) {
	// A <use> fan-out of 40^3 (64,000) rects, which resolves to over
	// 140,000 nodes (each <use> adds a group).
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><defs><rect id="l0" width="1" height="1"/>`)
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(&b, `<g id="l%d">`, i)
		for j := 0; j < 40; j++ {
			fmt.Fprintf(&b, `<use xlink:href="#l%d"/>`, i-1)
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</defs><use xlink:href="#l3"/></svg>`)
	src := b.String()
	def, err := ParseString(src, &Options{MaxNodes: 0})
	if err != nil {
		t.Fatal(err)
	}
	all, err := ParseString(src, &Options{MaxNodes: -1})
	if err != nil {
		t.Fatal(err)
	}
	nd, na := countNodes(def.Root), countNodes(all.Root)
	t.Logf("MaxNodes 0: %d nodes; -1: %d nodes", nd, na)
	if nd > 110_000 {
		t.Errorf("MaxNodes 0: %d nodes, want at most about 100,000", nd)
	}
	if na < 120_000 {
		t.Errorf("MaxNodes -1: %d nodes, want the whole tree (over 120,000)", na)
	}
}
