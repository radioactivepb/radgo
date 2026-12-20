package toml

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDiffTomllib compares the TOML 1.0 parser with Python's tomllib on
// a corpus of mutated toml-test files. Set TOML_DIFF to a directory with
// in/ (from testdata/tomllib/gen.py) and ref.jsonl (from ref.py). Expected
// differences: tomllib rejects year 0000 (Python's datetime cannot hold it)
// and accepts integers beyond int64, which TOML requires to be an error.
func TestDiffTomllib(t *testing.T) {
	dir := os.Getenv("TOML_DIFF")
	if dir == "" {
		t.Skip()
	}
	f, _ := os.Open(filepath.Join(dir, "ref.jsonl"))
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	n, bad := 0, 0
	for sc.Scan() {
		var r struct {
			F   string
			Ok  bool
			Err string
			V   any
		}
		json.Unmarshal(sc.Bytes(), &r)
		src, _ := os.ReadFile(filepath.Join(dir, "in", r.F))
		m, err := parse(src, false)
		n++
		switch {
		case (err == nil) != r.Ok:
			bad++
			if bad < 40 {
				t.Errorf("%s: ours err=%v, tomllib ok=%v %s\n%q", r.F, err, r.Ok, r.Err, src)
			}
		case r.Ok:
			if e := compareTagged(m, r.V, ""); e != nil {
				bad++
				if bad < 40 {
					t.Errorf("%s: %v\n%q", r.F, e, src)
				}
			}
		}
	}
	t.Logf("%d files, %d differences", n, bad)
}
