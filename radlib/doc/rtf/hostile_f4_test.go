package rtf

import (
	"strings"
	"testing"
)

// Regression tests for the 0.2.0 confirming review, pass 4 (#384, #385).

// #384: hyperlink() used an index found in strings.ToUpper(instr) on
// instr; upper-casing can lengthen a string, so Read panicked.
func TestHyperlinkFoldedFirstWord(t *testing.T) {
	// "HYPERLIN" + KELVIN SIGN (folds to K), U+0250 x4 (upper-cases
	// longer), then "hyperlink".
	src := `{\rtf1{\field{\*\fldinst HYPERLIN\u8490? \u592?\u592?\u592?\u592? hyperlink}{\fldrslt x}}}`
	if _, err := Read(strings.NewReader(src), nil); err != nil {
		t.Fatal(err)
	}
	for instr, want := range map[string]string{
		` HYPERLINK "http://a.example/"`:       "http://a.example/",
		`hyperlink"http://b.example/"`:         "http://b.example/",
		`HYPERLINK http://c.example/ \o "tip"`: "http://c.example/",
	} {
		if got := hyperlink(instr); got != want {
			t.Errorf("hyperlink(%q) = %q, want %q", instr, got, want)
		}
	}
}

// #385: isCodeFont runs for every run on the current font's name, so it
// examines a bounded prefix of the name.
func TestCodeFontNameScanBound(t *testing.T) {
	if !isCodeFont("Courier New") || isCodeFont("Times New Roman") {
		t.Fatal("isCodeFont misclassifies ordinary names")
	}
	if isCodeFont(strings.Repeat("A", maxFontNameScan) + "Courier") {
		t.Fatal("isCodeFont examined past maxFontNameScan bytes")
	}
	const n = 2000
	src := `{\rtf1{\fonttbl{\f0 ` + strings.Repeat("A", 1<<20) + `;}}\f0 ` + strings.Repeat(`a\b `, n) + `}`
	if _, err := Read(strings.NewReader(src), nil); err != nil {
		t.Fatal(err)
	}
}
