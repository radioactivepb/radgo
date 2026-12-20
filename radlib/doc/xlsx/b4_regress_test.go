package xlsx

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"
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

// DOC-2: TimeSerial goes through time.Duration, which saturates at 292 years.
func TestB4TimeSerialFarDates(t *testing.T) {
	for _, tc := range []struct {
		t    time.Time
		want float64
	}{
		{time.Date(3000, 1, 1, 0, 0, 0, 0, time.UTC), 401769},
		{time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC), 2958465},
	} {
		if got := TimeSerial(tc.t); got != tc.want {
			t.Errorf("TimeSerial(%s) = %v, want %v", tc.t.Format("2006-01-02"), got, tc.want)
		}
	}
}

func TestB4WriteTimeFarDate(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	sh, _ := w.NewSheet("S")
	sh.WriteRow(time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC))
	w.Close()
	wb, _ := Open(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	rows, _ := wb.Sheets[0].ReadAll()
	if rows[0][0] != "9999-12-31" {
		t.Errorf("read back %q, want 9999-12-31", rows[0][0])
	}
}

// DOC-3: a carriage return is written raw, so the XML parser turns it into \n.
func TestB4CarriageReturnRoundTrip(t *testing.T) {
	for _, s := range []string{"a\rb", "a\r\nb"} {
		var b bytes.Buffer
		w := NewWriter(&b, nil)
		sh, _ := w.NewSheet("S")
		sh.WriteRow(s)
		w.Close()
		wb, _ := Open(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
		rows, _ := wb.Sheets[0].ReadAll()
		if rows[0][0] != s {
			t.Errorf("%q read back as %q", s, rows[0][0])
		}
	}
}

// DOC-4: the #285 cap lived in the reader only; FormatNumber was quadratic
// in the decimals of a code.
func TestB4FormatNumberHugeCode(t *testing.T) {
	code := "0." + strings.Repeat("0", 1<<20)
	if got := FormatNumber(1234.5678, code, false); got != "1234.5678" {
		t.Errorf("got %.20q, want the General rendering", got)
	}
}
