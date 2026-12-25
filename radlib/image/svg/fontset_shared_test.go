package svg

import (
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// Two FontSets hold a font file once.
func TestFontSetsShareFiles(t *testing.T) {
	fonts := sysfont.Scan(filepath.Join("..", "..", "..", "radui", "text", "testdata"))
	if len(fonts) == 0 {
		t.Skip("no test fonts")
	}
	k := fontKey{fonts[0].Path, fonts[0].Index}
	a, b := NewFontSet(fonts, nil).load(k), NewFontSet(fonts, nil).load(k)
	if a == nil || b == nil {
		t.Fatal("the font does not open")
	}
	if &a.Table("head")[0] != &b.Table("head")[0] {
		t.Error("the file was read twice")
	}
}
