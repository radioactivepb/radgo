package number

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

func encRangeParts(ps []RangePart) string {
	r := strings.NewReplacer(`\`, `\\`, `|`, `\|`, `=`, `\=`)
	var b []string
	for _, p := range ps {
		b = append(b, r.Replace(p.Type)+"="+r.Replace(p.Value)+"="+r.Replace(p.Source))
	}
	return strings.Join(b, "|")
}

// TestNodeRange compares FormatRange with Node 22's
// Intl.NumberFormat.prototype.formatRange (ICU 78.3); see
// testdata/node_range.js.
func TestNodeRange(t *testing.T) {
	f, err := os.Open("testdata/node-range-icu78.tsv.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(nil, 1<<20)
	fmts := map[string]*Formatter{}
	n, fail, skipped := 0, 0, 0
	for sc.Scan() {
		fs := strings.Split(sc.Text(), "\t")
		for i := range fs {
			fs[i] = unesc(fs[i])
		}
		loc, oj, xs, ys, want, wantParts := fs[0], fs[1], fs[2], fs[3], fs[4], fs[5]
		var jo jsOptions
		if err := json.Unmarshal([]byte(oj), &jo); err != nil {
			t.Fatal(err)
		}
		if knownDiff(loc, jo) {
			skipped++
			continue
		}
		nf, ok := fmts[loc+oj]
		if !ok {
			nf, err = New(loc, jo.options())
			if err != nil {
				t.Errorf("%s %s: %v", loc, oj, err)
			}
			fmts[loc+oj] = nf
		}
		if nf == nil {
			continue
		}
		n++
		var parts []RangePart
		if strings.HasPrefix(xs, "s:") {
			parts, err = nf.FormatRangeStringToParts(xs[2:], ys[2:])
		} else {
			x, _ := strconv.ParseFloat(xs, 64)
			y, _ := strconv.ParseFloat(ys, 64)
			parts, err = nf.FormatRangeToParts(x, y)
		}
		got := joinRange(parts)
		if err != nil || got != want || (wantParts != "" && encRangeParts(parts) != wantParts) {
			fail++
			if fail <= 40 {
				if got == want {
					t.Errorf("%s %s %s..%s: parts\n got %s\nwant %s", loc, oj, xs, ys, encRangeParts(parts), wantParts)
				} else {
					t.Errorf("%s %s %s..%s: got %q, want %q (%v)", loc, oj, xs, ys, got, want, err)
				}
			}
		}
	}
	if fail > 0 {
		t.Errorf("%d of %d cases differ", fail, n)
	}
	t.Logf("%d cases compared, %d skipped (known data differences)", n, skipped)
}

func TestRangeAPI(t *testing.T) {
	nf, err := New("en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nf.FormatRange(1, nan()); err != ErrRangeNaN {
		t.Errorf("NaN: %v", err)
	}
	if _, err := nf.FormatRangeString("NaN", "1"); err != ErrRangeNaN {
		t.Errorf("NaN string: %v", err)
	}
	if got := nf.FormatRangeBig(big.NewInt(3), new(big.Int).Lsh(big.NewInt(1), 70)); got != "3–1,180,591,620,717,411,303,424" {
		t.Errorf("big: %q", got)
	}
}

func nan() float64 { v, _ := strconv.ParseFloat("NaN", 64); return v }

func FuzzRange(f *testing.F) {
	f.Add("en", 3.0, 5.0, "1.5", "2e3", uint8(0))
	f.Add("sw", 1000.0, 5000.0, "-0", "0", uint8(5))
	styles := []Options{{}, {Style: "currency", Currency: "USD"}, {Notation: "compact"}, {Notation: "scientific"},
		{Style: "unit", Unit: "kilometer", UnitDisplay: "long"}, {Style: "unit", Unit: "byte", Notation: "compact", UnitDisplay: "long"},
		{Style: "currency", Currency: "EUR", CurrencyDisplay: "name"}, {SignDisplay: "exceptZero"}}
	f.Fuzz(func(t *testing.T, loc string, x, y float64, xs, ys string, si uint8) {
		nf, err := New(loc, styles[int(si)%len(styles)])
		if err != nil {
			return
		}
		nf.FormatRangeToParts(x, y)
		nf.FormatRangeStringToParts(xs, ys)
	})
}
