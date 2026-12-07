package ini

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestDiffConfigparser compares Parse with Python's configparser
// (RawConfigParser, non-strict, bare keys allowed) on mutated INI files.
// Set INI_DIFF to a directory holding in/ (testdata/configparser/gen.py)
// and ref.jsonl (ref.py). Known differences, all on malformed input:
// configparser accepts text after a section header's closing bracket
// ("[a]b" is section a) and reads a line that starts with "[" but has no
// closing bracket as a bare key; ours rejects both.
func TestDiffConfigparser(t *testing.T) {
	dir := os.Getenv("INI_DIFF")
	if dir == "" {
		t.Skip("INI_DIFF not set")
	}
	f, err := os.Open(filepath.Join(dir, "ref.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	n, bad, skipped := 0, 0, 0
	for sc.Scan() {
		var r struct {
			F   string
			Ok  bool
			Err string
			V   map[string]map[string]*string
		}
		json.Unmarshal(sc.Bytes(), &r)
		src, _ := os.ReadFile(filepath.Join(dir, "in", r.F))
		n++
		got, err := Parse(src, Options{NoGlobal: true})
		if err == nil && !r.Ok && hasTrailingHeaderText(src) {
			skipped++
			continue
		}
		if r.Ok && err != nil && hasTrailingHeaderText(src) {
			skipped++
			continue
		}
		if (err == nil) != r.Ok {
			bad++
			if bad < 30 {
				t.Errorf("%s: ours err=%v, configparser ok=%v %s\n%s", r.F, err, r.Ok, r.Err, firstDiffLines(src))
			}
			continue
		}
		if err != nil {
			continue
		}
		have := map[string]map[string]*string{}
		for _, s := range got.Sections[1:] {
			m := have[s.Name]
			if m == nil {
				m = map[string]*string{}
				have[s.Name] = m
			}
			for _, k := range s.Keys {
				if k.HasValue {
					v := k.Value
					m[k.Name] = &v
				} else {
					m[k.Name] = nil
				}
			}
		}
		if len(have) == 0 {
			have = map[string]map[string]*string{}
		}
		if r.V == nil {
			r.V = map[string]map[string]*string{}
		}
		if !reflect.DeepEqual(have, r.V) {
			bad++
			if bad < 30 {
				t.Errorf("%s: values differ\n%s", r.F, valueDiff(have, r.V))
			}
		}
	}
	t.Logf("%d files, %d differences, %d not compared", n, bad, skipped)
	if bad > 0 {
		t.Fail()
	}
}

// hasTrailingHeaderText reports a line that starts with "[" and does not
// end with "]".
func hasTrailingHeaderText(src []byte) bool {
	for _, l := range strings.Split(string(src), "\n") {
		t := strings.Trim(l, " \t\r")
		if len(t) > 0 && t[0] == '[' && t[len(t)-1] != ']' {
			return true
		}
	}
	return false
}

func firstDiffLines(src []byte) string {
	// Lines that start with a blank, which are the interesting ones.
	var out []string
	for i, l := range strings.Split(string(src), "\n") {
		if l == "" || l[0] == ' ' || l[0] == '\t' || strings.ContainsAny(l, "\r") {
			out = append(out, fmt.Sprintf("  %d: %q", i+1, l))
		}
	}
	return strings.Join(out, "\n")
}

func valueDiff(a, b map[string]map[string]*string) string {
	var out []string
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return fmt.Sprintf("%q", *p)
	}
	for sec, m := range a {
		for k, v := range m {
			w, ok := b[sec][k]
			if !ok || (v == nil) != (w == nil) || v != nil && *v != *w {
				out = append(out, fmt.Sprintf("  [%s] %q ours %s ref %s (present %v)", sec, k, str(v), str(w), ok))
			}
		}
	}
	for sec, m := range b {
		for k, w := range m {
			if _, ok := a[sec][k]; !ok {
				out = append(out, fmt.Sprintf("  [%s] %q missing in ours, ref %s", sec, k, str(w)))
			}
		}
	}
	return strings.Join(out, "\n")
}
