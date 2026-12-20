package message

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestDiffMessageFormat compares with npm @messageformat/core on random
// patterns made by testdata/mfref/gen.mjs: MF_DIFF=file.jsonl. Cases the
// reference rejects are skipped (it refuses plural keywords the locale does
// not have, which ICU accepts; and negative plural values, see below). Known differences: it rounds ties up and ICU
// to even, so the generator keeps clear of ties.
func TestDiffMessageFormat(t *testing.T) {
	path := os.Getenv("MF_DIFF")
	if path == "" {
		t.Skip("set MF_DIFF to a file made by testdata/mfref/gen.mjs")
	}
	fh, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(nil, 1<<22)
	fmts := map[string]*Formatter{}
	var total, skipped, bad int
	for sc.Scan() {
		var c struct {
			Pattern string
			Loc     string
			Args    map[string]any
			Expect  string
			Error   bool
		}
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		total++
		if c.Error {
			skipped++
			continue
		}
		// The reference selects plurals from the signed value; CLDR and ICU
		// use the absolute value. Compare only where the sign cannot matter.
		if nv, _ := c.Args["n"].(float64); nv < 0 || (nv < 1 && strings.Contains(c.Pattern, "offset:")) {
			skipped++
			continue
		}
		f := fmts[c.Loc]
		if f == nil {
			if f, err = New(c.Loc, Options{}); err != nil {
				t.Fatal(err)
			}
			fmts[c.Loc] = f
		}
		args := Args{}
		for k, v := range c.Args {
			if x, ok := v.(float64); ok && x == float64(int64(x)) {
				args[k] = int64(x)
			} else {
				args[k] = v
			}
		}
		got, err := f.Format(c.Pattern, args)
		if err != nil || got != c.Expect {
			bad++
			if bad <= 15 {
				t.Errorf("[%s] %q args %v\n got %q (%v)\nwant %q", c.Loc, c.Pattern, c.Args, got, err, c.Expect)
			}
		}
	}
	t.Logf("%d cases, %d skipped, %d differences", total, skipped, bad)
}
