package xlsx

import (
	"bytes"
	"math"
	"testing"
)

// DOC-1: a number that rounds past MaxFloat64 at 15 digits panics in General.
func TestB4GeneralMaxFloatPanics(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("FormatNumber(MaxFloat64, \"General\") panics: %v", r)
		}
	}()
	if got := FormatNumber(math.MaxFloat64, "General", false); got != "1.79769313486232E+308" {
		t.Errorf("got %q", got)
	}
}

func TestB4ReadAllMaxFloatPanics(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	sh, _ := w.NewSheet("S")
	sh.WriteRow(math.MaxFloat64)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	wb, err := Open(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("ReadAll panics on a file this package wrote: %v", r)
		}
	}()
	wb.Sheets[0].ReadAll()
}
