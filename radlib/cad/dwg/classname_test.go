package dwg

import (
	"errors"
	"strings"
	"testing"
)

// A file names its classes as it likes, and an entity of one that Read does
// not know costs no more for a long name: there can be millions.
func TestEntityOfLongClass(t *testing.T) {
	f := &rdFile{classes: map[int]rdClass{500: {dxf: strings.Repeat("A", 60000), entity: true}}}
	o := &rdObj{typ: 500, f: f, main: &bitReader{}, hs: &bitReader{}}
	tb := &tables{layers: map[uint64]string{0: "0"}}
	_, err := f.entity(o, tb)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	if n := len(err.Error()); n > 200 {
		t.Errorf("the error has %d bytes", n)
	}
}
