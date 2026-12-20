package property

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"sort"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/css"
)

// maxWPTFailures is the number of WPT parsing cases known to disagree.
const maxWPTFailures = 250

type wptCase struct {
	OK bool   `json:"ok"`
	P  string `json:"p"`
	V  string `json:"v"`
	F  string `json:"f"`
}

func loadWPT(t *testing.T) []wptCase {
	f, err := os.Open("testdata/wpt-parsing.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var cs []wptCase
	if err := json.NewDecoder(z).Decode(&cs); err != nil {
		t.Fatal(err)
	}
	return cs
}

// TestWPTParsing checks validity against WPT's css/*/parsing tests
// (testdata/wpt.py). The grammars come from the specifications, so
// failures point at grammar gaps, matcher bugs or prose-only rules.
func TestWPTParsing(t *testing.T) {
	r := Standard()
	cs := loadWPT(t)
	pass, fail, unknown := 0, 0, 0
	byProp := map[string]int{}
	for _, c := range cs {
		if r.Lookup(c.P) == nil {
			unknown++
			continue
		}
		got := r.Valid(c.P, css.ParseComponentValues(c.V))
		if got == c.OK {
			pass++
			continue
		}
		fail++
		byProp[c.P]++
		if testing.Verbose() {
			t.Logf("%s: %q valid=%v, WPT %v (%s)", c.P, c.V, got, c.OK, c.F)
		}
	}
	var ps []string
	for p := range byProp {
		ps = append(ps, p)
	}
	sort.Slice(ps, func(i, j int) bool { return byProp[ps[i]] > byProp[ps[j]] })
	if len(ps) > 30 {
		ps = ps[:30]
	}
	for _, p := range ps {
		t.Logf("%4d %s", byProp[p], p)
	}
	t.Logf("pass %d, fail %d, unknown property %d", pass, fail, unknown)
	// Most remaining failures are prose-only rules (negative values in
	// filter functions, keywords a <custom-ident> may not be in one
	// property) and draft features; keep them from growing.
	if fail > maxWPTFailures {
		t.Errorf("%d WPT parsing failures, more than the %d allowed", fail, maxWPTFailures)
	}
}
