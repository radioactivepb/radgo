package dxf

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestReadTableEntriesAreBounded(t *testing.T) {
	// Every table entry costs memory, and the Ensure* methods search a
	// slice, so a file of many layers was quadratic: entries count
	// against MaxVertices.
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nTABLES\n  0\nTABLE\n  2\nLAYER\n")
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(&b, "  0\nLAYER\n  2\nL%d\n 62\n1\n", i)
	}
	b.WriteString("  0\nENDTAB\n  0\nENDSEC\n  0\nEOF\n")
	if _, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: 50000}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v", err)
	}
	d, err := Read(strings.NewReader(b.String()), nil)
	if err != nil || len(d.Layers) != 60000 {
		t.Errorf("default limits: %v, %d layers", err, len(d.Layers))
	}
}

func TestReadRecordSizeIsBounded(t *testing.T) {
	// One record with endless groups (here in HEADER, whose variables are
	// groups of one record) was kept whole.
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nHEADER\n")
	for i := 0; i < 20000; i++ {
		b.WriteString("  9\n$X\n 70\n1\n")
	}
	b.WriteString("  0\nENDSEC\n  0\nEOF\n")
	if _, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v", err)
	}
}

func TestReadSkippedRecordsAreNotKept(t *testing.T) {
	// A huge record of an unmodelled type is read and dropped, so it
	// cannot trip the record limit.
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nENTITIES\n  0\nINSERT\n")
	for i := 0; i < 20000; i++ {
		b.WriteString(" 10\n1\n")
	}
	b.WriteString("  0\nENDSEC\n  0\nEOF\n")
	if _, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: 10}); err != nil {
		t.Errorf("got %v", err)
	}
}
