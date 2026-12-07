package collate

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
)

func readJSONL(t *testing.T, path string) [][]json.RawMessage {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]json.RawMessage
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for sc.Scan() {
		var rec []json.RawMessage
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		out = append(out, rec)
	}
	return out
}

type nodeOptions struct {
	Usage             string `json:"usage"`
	Sensitivity       string `json:"sensitivity"`
	IgnorePunctuation *bool  `json:"ignorePunctuation"`
	Numeric           *bool  `json:"numeric"`
	CaseFirst         string `json:"caseFirst"`
	Collation         string `json:"collation"`
}

func (o nodeOptions) options() Options { return Options(o) }

// TestNode compares against Node 22's Intl.Collator (testdata/node_collate.js).
func TestNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/options.json")
	if err != nil {
		t.Fatal(err)
	}
	var opts []nodeOptions
	if err := json.Unmarshal(raw, &opts); err != nil {
		t.Fatal(err)
	}
	cache := map[string]*Collator{}
	fails := map[string]int{}
	n := 0
	for _, rec := range readJSONL(t, "testdata/compare.jsonl.gz") {
		var loc, a, b string
		var oi, want int
		json.Unmarshal(rec[0], &loc)
		json.Unmarshal(rec[1], &oi)
		json.Unmarshal(rec[2], &a)
		json.Unmarshal(rec[3], &b)
		json.Unmarshal(rec[4], &want)
		key := fmt.Sprint(loc, oi)
		c := cache[key]
		if c == nil {
			c, err = New([]string{loc}, opts[oi].options())
			if err != nil {
				if fails[key] == 0 {
					t.Errorf("%s %+v: %v", loc, opts[oi], err)
				}
				fails[key]++
				continue
			}
			cache[key] = c
		}
		n++
		if got := c.Compare(a, b); got != want {
			if fails[key] < 3 {
				t.Errorf("%s %s: Compare(%q %U, %q %U) = %d, want %d", loc, raw4(opts[oi]), a, []rune(a), b, []rune(b), got, want)
			}
			fails[key]++
		}
	}
	total := 0
	for k, v := range fails {
		total += v
		t.Logf("%s: %d", k, v)
	}
	if total > 0 {
		t.Errorf("%d of %d comparisons differ", total, n)
	}
}

func raw4(o nodeOptions) string { b, _ := json.Marshal(o); return string(b) }

func TestResolved(t *testing.T) {
	fails := 0
	for _, rec := range readJSONL(t, "testdata/resolved.jsonl.gz") {
		var tag string
		var o nodeOptions
		json.Unmarshal(rec[0], &tag)
		json.Unmarshal(rec[1], &o)
		var want map[string]any
		var wantErr string
		if json.Unmarshal(rec[2], &want) != nil {
			json.Unmarshal(rec[2], &wantErr)
		}
		c, err := New([]string{tag}, o.options())
		if wantErr != "" || err != nil {
			if (wantErr != "") != (err != nil) {
				fails++
				t.Errorf("%s %s: err %v, want %q", tag, raw4(o), err, wantErr)
			}
			continue
		}
		r := c.Resolved()
		got := map[string]any{"locale": r.Locale, "usage": r.Usage, "sensitivity": r.Sensitivity,
			"ignorePunctuation": r.IgnorePunctuation, "collation": r.Collation, "numeric": r.Numeric, "caseFirst": r.CaseFirst}
		if !reflect.DeepEqual(got, want) {
			fails++
			if fails < 30 {
				t.Errorf("%s %s:\n got %v\nwant %v", tag, raw4(o), got, want)
			}
		}
	}
	if fails > 0 {
		t.Errorf("%d differ", fails)
	}
}
