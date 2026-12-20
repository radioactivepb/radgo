package plural

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// expandSamples expands a CLDR sample list such as
// "@integer 0, 2~16, 1c3, … @decimal 0.0~1.5" into number strings.
func expandSamples(s string) []string {
	var out []string
	for _, part := range strings.Split(s, "@") {
		part = strings.TrimPrefix(strings.TrimPrefix(part, "integer"), "decimal")
		for _, item := range strings.Split(part, ",") {
			item = strings.TrimSpace(item)
			if item == "" || item == "…" {
				continue
			}
			lo, hi, isRange := strings.Cut(item, "~")
			if !isRange {
				out = append(out, item)
				continue
			}
			// Step by one unit in the last place of lo.
			prec := 0
			if i := strings.IndexByte(lo, '.'); i >= 0 {
				prec = len(lo) - i - 1
			}
			a, _ := strconv.ParseFloat(lo, 64)
			b, _ := strconv.ParseFloat(hi, 64)
			step := 1.0
			for i := 0; i < prec; i++ {
				step /= 10
			}
			for x, n := a, 0; x <= b+step/2 && n < 1000; x, n = x+step, n+1 {
				out = append(out, strconv.FormatFloat(x, 'f', prec, 64))
			}
		}
	}
	return out
}

// TestSamples checks that every CLDR sample selects its own category.
func TestSamples(t *testing.T) {
	loadData()
	if db.err != nil {
		t.Fatal(db.err)
	}
	n := 0
	for kind, m := range map[string]map[string]*Rules{"cardinal": db.cardinal, "ordinal": db.ordinal} {
		for loc, rs := range m {
			for cat, samples := range rs.samples {
				for _, s := range expandSamples(samples) {
					n++
					if got := rs.SelectString(s); got != cat {
						t.Errorf("%s %s %q: got %s want %s", kind, loc, s, got, cat)
					}
				}
			}
		}
	}
	t.Logf("%d samples", n)
}

// TestAgainstICU compares with Intl.PluralRules in Node 22 (ICU 78.3,
// CLDR 48.2); see testdata/node_plural.js.
func TestAgainstICU(t *testing.T) {
	f, err := os.Open("testdata/node-icu78.tsv.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	sc := bufio.NewScanner(zr)
	n, bad, skipped := 0, 0, 0
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if len(p) != 4 {
			continue
		}
		if p[0] == "und" {
			skipped++
			continue // ICU resolves "und" to the default locale
		}
		rs := Cardinal(p[0])
		if p[1] == "o" {
			rs = Ordinal(p[0])
		}
		n++
		if got := rs.SelectString(p[2]).String(); got != p[3] {
			bad++
			if bad < 30 {
				t.Errorf("%s %s %s: got %s want %s", p[0], p[1], p[2], got, p[3])
			}
		}
	}
	t.Logf("%d cases, %d mismatches, %d skipped (und)", n, bad, skipped)
}

func TestOperands(t *testing.T) {
	for s, want := range map[string]Operands{
		"1.50":     {I: 1, V: 2, W: 1, F: 50, T: 5},
		"-3":       {I: 3},
		"1.2c3":    {I: 1200, E: 3},
		"1.0001c3": {I: 1000, V: 1, W: 1, F: 1, T: 1, E: 3},
		"0.010":    {V: 3, W: 2, F: 10, T: 1},
	} {
		got, err := ParseOperands(s)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v want %+v", s, got, err, want)
		}
	}
	huge, _ := ParseOperands("123456789012345678901")
	if !huge.IHuge || huge.I != 456789012345678901 {
		t.Errorf("huge: %+v", huge)
	}
	if Cardinal("ru").SelectString("123456789012345678901") != One || Cardinal("ru").SelectString("123456789012345678905") != Many {
		t.Error("huge ru")
	}
	// ICU keeps the last 18 digits for i, so pt's "i = 0..1" holds for
	// 1e21 (Node: new Intl.PluralRules("pt").select(1e21) is "one").
	if Cardinal("pt").SelectString("1000000000000000000000") != One {
		t.Error("huge pt")
	}
	for _, bad := range []string{"", "x", "1.2.3", "1e", ".5"} {
		if _, err := ParseOperands(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestRangeAndCategories(t *testing.T) {
	if got := fmt.Sprint(Cardinal("ar").Categories()); got != "[zero one two few many other]" {
		t.Errorf("ar categories %s", got)
	}
	if got := fmt.Sprint(Ordinal("en").Categories()); got != "[one two few other]" {
		t.Errorf("en ordinal categories %s", got)
	}
	// Pairs CLDR does not list give Other (Node: selectRange(1, 1) in en
	// and he's one+one are "other").
	if Range("en", One, One) != Other || Range("he", One, One) != Other || Range("xx", One, One) != Other {
		t.Error("unlisted ranges")
	}
	if Range("en", One, Other) != Other || Range("fr", One, One) != One {
		t.Error("ranges")
	}
	// A locale without rules gets en's (#104).
	if Cardinal("en-GB").SelectString("1") != One || Cardinal("xx-unknown").SelectString("1") != One {
		t.Error("fallback")
	}
}

// TestLocaleForms checks that case and deprecated language codes find the
// rules of the canonical locale, as Intl.PluralRules does. Strings that
// are not locales get en's rules, as any locale without rules does (#104;
// Intl.PluralRules throws a RangeError for them).
func TestLocaleForms(t *testing.T) {
	for _, tc := range []struct{ loc, num, want string }{
		{"EN", "1", "one"}, {"En-US", "1", "one"}, {"en_us", "1", "one"},
		{"iw", "2", "two"}, {"ji", "1", "one"}, {"mo", "2", "few"}, {"sh", "2", "few"},
		{"x-foo", "1", "one"}, {"", "1", "one"}, {"!!", "1", "one"},
	} {
		if got := Cardinal(tc.loc).SelectString(tc.num).String(); got != tc.want {
			t.Errorf("Cardinal(%q) %s = %s, want %s", tc.loc, tc.num, got, tc.want)
		}
	}
	if got := Ordinal("EN").SelectString("2").String(); got != "two" {
		t.Errorf("Ordinal(EN) 2 = %s", got)
	}
}

// TestParseOperandsMalformed checks that malformed numbers are
// rejected. A missing mantissa ("e5") became 0 after the exponent shift,
// ".5e1" was accepted while ".5" was not, and "-+1", "1e+3" passed.
func TestParseOperandsMalformed(t *testing.T) {
	for _, s := range []string{"e5", "c3", ".5e1", ".e1", "-+1", "+-1", "1e+3", "1e-0", "1e", "1c", "1e31", "1.e", "", "-", "1e3e3"} {
		if o, err := ParseOperands(s); err == nil {
			t.Errorf("ParseOperands(%q) = %+v, want ErrNumber", s, o)
		}
	}
	for s, want := range map[string]Operands{
		"1e3": {I: 1000, E: 3}, "-1.5c2": {I: 150, E: 2}, "+2": {I: 2}, "1.": {I: 1}, "1.20e1": {I: 12, V: 1, W: 0, F: 0, T: 0, E: 1},
	} {
		if o, err := ParseOperands(s); err != nil || o != want {
			t.Errorf("ParseOperands(%q) = %+v, %v; want %+v", s, o, err, want)
		}
	}
}
