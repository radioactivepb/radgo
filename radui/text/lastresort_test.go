package text

import (
	"os"
	"testing"
)

// #213: Catalog.UI documents "a font file that cannot be parsed is skipped" and
// an error only "when ... none could be parsed". When no preferred or
// fallback family is installed, loadStyle tried only the first family of
// the scan; if that file fails to open, UI failed although other installed
// fonts parse.
func TestCatalogLastResortSkipsBadFont(t *testing.T) {
	c := testCatalog(t, "dejavu.ttf", "inter.otf")
	if len(c.all) < 2 {
		t.Fatalf("scan found %d fonts", len(c.all))
	}
	// Strip the names the fallback lists know, so the last-resort path runs.
	for i := range c.all {
		c.all[i].Family = "Test Family " + string(rune('A'+i))
	}
	// The first font's file goes bad after the scan (a package update, a
	// truncated download).
	if err := os.WriteFile(c.all[0].Path, []byte("not a font"), 0o644); err != nil {
		t.Fatal(err)
	}
	fonts, err := c.UI(400)
	if err != nil || len(fonts) == 0 {
		t.Errorf("UI(400) = %d fonts, %v; want the font that still parses (%s)", len(fonts), err, c.all[1].Path)
	}
}
