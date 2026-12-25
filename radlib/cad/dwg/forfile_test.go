package dwg

import (
	"bytes"
	"errors"
	"testing"
)

// A small file must not stand for a million entities unless the caller asks
// for that.
func TestCopiesByFileSize(t *testing.T) {
	for _, v := range allVersions {
		x := newBlockFile(t, v)
		square := x.block("S", [3]float64{}, linePart(1, 0, 2, 0))
		x.model(insertion{block: square, cols: 900, rows: 900, col: 2, row: 2}.part())
		b := x.file(t)
		if len(b) > 30000 {
			t.Fatalf("%s: the file has %d bytes", v, len(b))
		}
		if _, err := Read(bytes.NewReader(b), &ReadOptions{Expand: true}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: 810,000 copies of %d bytes: %v", v, len(b), err)
		}
		d, err := Read(bytes.NewReader(b), &ReadOptions{Expand: true, MaxEntities: -1})
		if err != nil || len(d.Entities) != 810000 {
			t.Errorf("%s with no limit: %v", v, err)
		}
	}
}
