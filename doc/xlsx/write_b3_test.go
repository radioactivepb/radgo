package xlsx

import (
	"bytes"
	"strings"
	"testing"
)

func TestLongInvalidUTF8Kept(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	sh, _ := w.NewSheet("S")
	sh.WriteRow(strings.Repeat("a", 100) + "\xff" + strings.Repeat("b", 40000))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rows, err := mfOpen(t, buf.Bytes()).Sheets[0].ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(rows[0][0]); n < 32000 {
		t.Errorf("string cut to %d bytes", n)
	}
}

func TestLongStringNotSplitMidRune(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	sh, _ := w.NewSheet("S")
	// 3-byte runes: 32767 is not a multiple of 3, so the cut lands inside one.
	sh.WriteRow(strings.Repeat("€", 12000))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rows, _ := mfOpen(t, buf.Bytes()).Sheets[0].ReadAll()
	if got := rows[0][0]; len(got) != 32766 || strings.Contains(got, "�") {
		t.Errorf("len %d, replacement char %v", len(got), strings.Contains(got, "�"))
	}
}

// A long run of continuation bytes must not walk the cut back to nothing.
func TestLongContinuationRunKept(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	sh, _ := w.NewSheet("S")
	sh.WriteRow("a" + strings.Repeat("\x80", 40000))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rows, err := mfOpen(t, buf.Bytes()).Sheets[0].ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(rows[0][0]); n < 32000 {
		t.Errorf("string cut to %d bytes", n)
	}
}
