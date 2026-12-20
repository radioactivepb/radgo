package reltime

import (
	"bufio"
	"compress/gzip"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestNode compares with Node 22's Intl.RelativeTimeFormat (ICU 78.3,
// CLDR 48.2); see testdata/node_reltime.js.
func TestNode(t *testing.T) {
	f, err := os.Open("testdata/node-icu78.tsv.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	fmts := map[string]*Formatter{}
	n, fail := 0, 0
	for sc.Scan() {
		fs := strings.Split(sc.Text(), "\t")
		key := fs[0] + "|" + fs[1] + "|" + fs[2]
		rf := fmts[key]
		if rf == nil {
			if rf, err = New(fs[0], Options{Style: fs[1], Numeric: fs[2]}); err != nil {
				t.Fatal(err)
			}
			fmts[key] = rf
		}
		v, _ := strconv.ParseFloat(fs[4], 64)
		ps, err := rf.FormatToParts(v, fs[3])
		if err != nil {
			t.Fatal(err)
		}
		var enc []string
		for _, p := range ps {
			u := ""
			if p.Unit != "" {
				u = "u"
			}
			enc = append(enc, p.Type[:1]+u+p.Value)
		}
		n++
		if got := strings.Join(enc, "|"); got != fs[5] {
			fail++
			if fail < 30 {
				t.Errorf("%s %s %s %s %s: got %q, want %q", fs[0], fs[1], fs[2], fs[3], fs[4], got, fs[5])
			}
		}
	}
	if fail > 0 {
		t.Errorf("%d of %d differ", fail, n)
	}
}

func TestErrors(t *testing.T) {
	f, _ := New("en", Options{Numeric: "auto"})
	if _, err := f.Format(1, "fortnight"); err == nil {
		t.Error("accepted fortnight")
	}
	if s, _ := f.Format(-1, "days"); s != "yesterday" {
		t.Errorf("got %q", s)
	}
	for _, o := range []Options{{Style: "x"}, {Numeric: "x"}} {
		if _, err := New("en", o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}
