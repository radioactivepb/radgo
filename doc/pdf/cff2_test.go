package pdf

import (
	"bytes"
	"errors"
	"os"
	"testing"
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
