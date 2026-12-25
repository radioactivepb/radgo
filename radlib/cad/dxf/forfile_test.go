package dxf

import (
	"errors"
	"strings"
	"testing"
)

// A file of a few hundred bytes must not stand for a million entities unless
// the caller asks for that.
func TestCopiesByFileSize(t *testing.T) {
	array := file("", "0 BLOCK|2 B|0 LINE|11 1|0 ENDBLK", "0 INSERT|2 B|70 600|71 600|44 2|45 2")
	_, err := Read(strings.NewReader(array), &ReadOptions{Expand: true})
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("360,000 copies of %d bytes: %v", len(array), err)
	}
	for _, o := range []*ReadOptions{
		{Expand: true, MaxEntities: 400000},
		{Expand: true, MaxEntities: -1},
	} {
		d, err := Read(strings.NewReader(array), o)
		if err != nil || len(d.Entities) != 360000 {
			t.Errorf("with MaxEntities %d: %v", o.MaxEntities, err)
		}
	}
	d, err := Read(strings.NewReader(file("", "0 BLOCK|2 B|0 LINE|11 1|0 ENDBLK", "0 INSERT|2 B|70 500|71 500|44 2|45 2")), &ReadOptions{Expand: true})
	if err != nil || len(d.Entities) != 250000 {
		t.Errorf("250,000 copies: %v", err)
	}
}
