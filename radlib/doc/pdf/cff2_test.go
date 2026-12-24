package pdf

import (
	"bytes"
	"errors"
	"os"
	"regexp"
	"strings"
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

// Instances of a variable TrueType font are embedded each as a font of
// its own, with the instance's outlines and widths.
func TestAddFontInstance(t *testing.T) {
	b, err := os.ReadFile("../../font/sfnt/testdata/notosansmono-vf-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var insts []*sfnt.Font
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	p := w.NewPage(A4)
	for i, axes := range []map[string]float64{nil, {"wght": 700}, {"wght": 700, "wdth": 70}} {
		inst := sf.Instance(axes)
		insts = append(insts, inst)
		f, err := w.AddFont(inst)
		if err != nil {
			t.Fatal(err)
		}
		p.Text(f, 24, 10, 40+40*float64(i), "Aaa")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if txt, err := pg.Text(); err != nil || strings.Join(strings.Fields(txt), " ") != "Aaa Aaa Aaa" {
		t.Errorf("text %q, %v", txt, err)
	}
	names := map[string]bool{}
	for _, m := range regexp.MustCompile(`/FontName ?/([^ /]+)`).FindAllStringSubmatch(buf.String(), -1) {
		names[m[1]] = true
	}
	if len(names) != len(insts) {
		t.Errorf("%d fonts have the names %v", len(insts), names)
	}
}
