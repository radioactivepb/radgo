package widget

import "testing"

// Radui-go issue #174: edits inside a long line add chunks to the cache,
// which only Paint trimmed, so an editor edited but not painted (a
// hidden tab) grew it without bound.
func TestCodeEditorChunkCacheUnpainted(t *testing.T) {
	c, _, _ := newTestCode(t, longLine(200000))
	c.row(0)
	for k := 0; k < 2000; k++ {
		p := 1000 + (k*7919)%190000
		c.Replace(p, p, "x")
	}
	if pieces := len(c.rows[0].pieces); len(c.chunks) > pieces+2*codeChunkSlack {
		t.Errorf("chunk cache holds %d chunks for a row of %d", len(c.chunks), pieces)
	}
}
