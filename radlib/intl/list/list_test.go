package list

import (
	"bufio"
	"compress/gzip"
	"os"
	"strings"
	"testing"
)

// TestNode compares with Node 22's Intl.ListFormat (ICU 78.3, CLDR 48.2);
// see testdata/node_list.js. Parts are encoded as type initial + value.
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
	n, fail := 0, 0
	for sc.Scan() {
		fs := strings.Split(sc.Text(), "\t")
		if len(fs) != 5 {
			t.Fatalf("bad line %q", sc.Text())
		}
		lf, err := New(fs[0], Options{Type: fs[1], Style: fs[2]})
		if err != nil {
			t.Fatal(err)
		}
		var elems []string
		if fs[3] != "" {
			elems = strings.Split(fs[3], "|")
		}
		var enc []string
		for _, p := range lf.FormatToParts(elems) {
			enc = append(enc, p.Type[:1]+p.Value)
		}
		n++
		if got := strings.Join(enc, "|"); got != fs[4] {
			fail++
			if fail < 30 {
				t.Errorf("%s %s %s %q: got %q, want %q", fs[0], fs[1], fs[2], fs[3], got, fs[4])
			}
		}
	}
	if fail > 0 {
		t.Errorf("%d of %d differ", fail, n)
	}
}

func TestErrors(t *testing.T) {
	for _, o := range []Options{{Type: "x"}, {Style: "tiny"}} {
		if _, err := New("en", o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	f, _ := New("en", Options{})
	if got := f.Format([]string{"red", "green", "blue"}); got != "red, green, and blue" {
		t.Errorf("got %q", got)
	}
}
