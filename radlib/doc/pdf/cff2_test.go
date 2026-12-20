package pdf

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// A CFF2 (variable) font, which font/sfnt can draw but not subset, is
// refused when added, so that Close never fails on it later.
func TestLoadFontCFF2Unsupported(t *testing.T) {
	b, err := os.ReadFile("../../font/sfnt/testdata/cff2-vf.otf")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	if _, err := w.LoadFont(b); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("LoadFont: %v, want errors.ErrUnsupported", err)
	}
	w.NewPage(A4)
	if err := w.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// An instance of a variable TrueType font is refused too, because its
// subset would hold the default instance's outlines; the default
// instance embeds as before.
func TestAddFontInstanceUnsupported(t *testing.T) {
	b, err := os.ReadFile("../../font/sfnt/testdata/notosansmono-vf-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	if _, err := w.AddFont(sf.Instance(map[string]float64{"wght": 700})); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("AddFont(instance): %v, want errors.ErrUnsupported", err)
	}
	if _, err := w.AddFont(sf.Instance(map[string]float64{"wght": 400})); err != nil {
		t.Errorf("AddFont(default instance): %v", err)
	}
	w.NewPage(A4)
	if err := w.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
