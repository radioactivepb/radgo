package diff

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// IgnoreCase folds letters only: two different invalid UTF-8 bytes (a
// legacy 8-bit encoding) must not compare equal (#565).
func TestIgnoreCaseInvalidBytes(t *testing.T) {
	a := []byte("caf\xe9\n") // Latin-1 "café"
	b := []byte("caf\xe8\n") // Latin-1 "cafè"
	fp, err := Unified("a/f", "b/f", a, b, &UnifiedOptions{Options: Options{IgnoreCase: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fp.Hunks) == 0 {
		t.Errorf("IgnoreCase: %q and %q compare equal: no hunks", a, b)
	}
	o := &Options{IgnoreCase: true}
	for _, u := range []struct {
		name string
		unit Unit
	}{{"Lines", Lines}, {"Words", Words}, {"Runes", Runes}} {
		if s, err := Text(a, b, u.unit, o); err != nil || len(s.Edits) == 1 && s.Edits[0].Op == Equal {
			t.Errorf("%s: %q and %q compare equal: %+v", u.name, a, b, s.Edits)
		}
		// Case still folds next to invalid bytes, and an invalid byte
		// equals itself.
		if s, err := Text([]byte("CAF\xe9\n"), []byte("caf\xe9\n"), u.unit, o); err != nil || len(s.Edits) != 1 || s.Edits[0].Op != Equal {
			t.Errorf("%s: %q and %q differ: %+v", u.name, "CAF\xe9", "caf\xe9", s.Edits)
		}
	}
	// An invalid byte is not U+FFFD written out.
	if s, err := Text([]byte("\xe9\n"), []byte("\uFFFD\n"), Lines, o); err != nil || len(s.Edits) == 1 && s.Edits[0].Op == Equal {
		t.Errorf("invalid byte equals U+FFFD: %+v", s.Edits)
	}
}

// A hunk whose header puts it far past the end of the text must not
// make the offset search step through every line number up to it
// without spending MaxWork (#567).
func TestApplyFarStart(t *testing.T) {
	var b strings.Builder
	b.WriteString("--- f\n+++ f\n")
	const hunks = 3
	for i := 0; i < hunks; i++ {
		s := 1<<30 - 100 + 10*i
		fmt.Fprintf(&b, "@@ -%d,7 +%d,7 @@\n x\n x\n x\n-y\n+z\n x\n x\n x\n", s, s)
	}
	p, err := Parse([]byte(b.String()), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := []byte(strings.Repeat("a\n", 10))
	for _, o := range []*ApplyOptions{nil, {Reverse: true, Fuzz: 3}} {
		t0 := time.Now()
		_, err = Apply(text, p.Files[0], o)
		if d := time.Since(t0); d > time.Second {
			t.Errorf("Apply(%+v) took %v: the offset search is not bounded", o, d)
		}
		if err == nil {
			t.Errorf("Apply(%+v) applied hunks that fit nowhere", o)
		}
	}
	// A far hunk still applies where it fits, searching back from the
	// header's line number.
	q, err := Parse([]byte("--- f\n+++ f\n@@ -1000000000,3 +1000000000,3 @@\n a\n-b\n+B\n c\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Apply([]byte("x\na\nb\nc\ny\n"), q.Files[0], nil)
	if err != nil || string(res.Text) != "x\na\nB\nc\ny\n" {
		t.Errorf("far hunk: %q, %v", res.Text, err)
	}
}
