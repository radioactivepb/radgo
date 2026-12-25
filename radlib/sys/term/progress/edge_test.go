package progress

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// A size just under a unit is shown in the next one, not as "1024.0".
func TestSizeRounding(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1048524, "1023.9 KiB"},
		{1048575, "1.0 MiB"},
		{1<<30 - 1, "1.0 GiB"},
		{1<<63 - 1, "8192.0 PiB"},
	} {
		if got := size(tc.n); got != tc.want {
			t.Errorf("size(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

// Totals near the end of int64 do not overflow the percentage or the bar.
func TestHugeTotal(t *testing.T) {
	d := &Display{ascii: true}
	b := &Bar{d: d, done: 1 << 61, total: 1 << 62}
	if got := percent(b); got != " 50%" {
		t.Errorf("percent: %q", got)
	}
	if got := d.bar(b, 10); got != "[#####-----]" {
		t.Errorf("bar: %q", got)
	}
	b.done = 1<<63 - 1
	if got := percent(b) + d.bar(b, 10); got != "100%[##########]" {
		t.Errorf("past the total: %q", got)
	}
}

// Plain output keeps Writer's lines whole, as live output does: a bar's
// line never lands in the middle of one.
func TestPlainWriterLines(t *testing.T) {
	var buf bytes.Buffer
	d, _ := plainDisplay(&buf)
	w := d.Writer()
	b := d.Bar("a", 1, nil)
	if n, err := io.WriteString(w, "part one, "); n != 10 || err != nil {
		t.Fatal(n, err)
	}
	b.Done()
	fmt.Fprint(w, "part two\nthree\ntail")
	d.Close()
	want := "done a 0/1\npart one, part two\nthree\ntail"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// A bar still running at Close comes after the held text.
	buf.Reset()
	d, _ = plainDisplay(&buf)
	d.Bar("x", -1, nil)
	fmt.Fprint(d.Writer(), "tail")
	d.Close()
	if got := buf.String(); got != "tail\nx: 0\n" {
		t.Errorf("got %q", got)
	}

	// Writes after Close go straight through.
	buf.Reset()
	fmt.Fprint(d.Writer(), "after")
	if got := buf.String(); got != "after" {
		t.Errorf("after Close: %q", got)
	}

	// Very long text without a line break does not wait.
	buf.Reset()
	d, _ = plainDisplay(&buf)
	long := strings.Repeat("y", 10000)
	io.WriteString(d.Writer(), long)
	if buf.Len() == 0 {
		t.Error("10000 bytes held")
	}
	d.Close()
	if got := strings.ReplaceAll(buf.String(), "\n", ""); got != long {
		t.Errorf("%d bytes of %d", len(got), len(long))
	}
}
