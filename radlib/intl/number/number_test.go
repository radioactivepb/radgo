package number

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"math"
	"math/big"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/intl/plural"
)

type jsOptions struct {
	Style                    string `json:"style"`
	Currency                 string `json:"currency"`
	CurrencyDisplay          string `json:"currencyDisplay"`
	CurrencySign             string `json:"currencySign"`
	Unit                     string `json:"unit"`
	UnitDisplay              string `json:"unitDisplay"`
	Notation                 string `json:"notation"`
	CompactDisplay           string `json:"compactDisplay"`
	UseGrouping              any    `json:"useGrouping"`
	SignDisplay              string `json:"signDisplay"`
	MinimumIntegerDigits     int    `json:"minimumIntegerDigits"`
	MinimumFractionDigits    *int   `json:"minimumFractionDigits"`
	MaximumFractionDigits    *int   `json:"maximumFractionDigits"`
	MinimumSignificantDigits *int   `json:"minimumSignificantDigits"`
	MaximumSignificantDigits *int   `json:"maximumSignificantDigits"`
	RoundingIncrement        int    `json:"roundingIncrement"`
	RoundingMode             string `json:"roundingMode"`
	RoundingPriority         string `json:"roundingPriority"`
	TrailingZeroDisplay      string `json:"trailingZeroDisplay"`
}

func (j jsOptions) options() Options {
	o := Options{
		Style: j.Style, Currency: j.Currency, CurrencyDisplay: j.CurrencyDisplay, CurrencySign: j.CurrencySign,
		Unit: j.Unit, UnitDisplay: j.UnitDisplay, Notation: j.Notation, CompactDisplay: j.CompactDisplay,
		SignDisplay: j.SignDisplay, MinimumIntegerDigits: j.MinimumIntegerDigits,
		MinimumFractionDigits: j.MinimumFractionDigits, MaximumFractionDigits: j.MaximumFractionDigits,
		MinimumSignificantDigits: j.MinimumSignificantDigits, MaximumSignificantDigits: j.MaximumSignificantDigits,
		RoundingIncrement: j.RoundingIncrement, RoundingMode: j.RoundingMode, RoundingPriority: j.RoundingPriority,
		TrailingZeroDisplay: j.TrailingZeroDisplay,
	}
	switch g := j.UseGrouping.(type) {
	case bool:
		if !g {
			o.UseGrouping = "false"
		} else {
			o.UseGrouping = "always"
		}
	case string:
		o.UseGrouping = g
	}
	return o
}

func unesc(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\t`, "\t", `\n`, "\n").Replace(s)
}

func encParts(ps []Part) string {
	var b []string
	for _, p := range ps {
		b = append(b, p.Type+"="+strings.NewReplacer(`\`, `\\`, `|`, `\|`).Replace(p.Value))
	}
	return strings.Join(b, "|")
}

// knownDiff lists where ICU's data converter resolves CLDR differently
// from cldr-json, which this package uses: kok and wo compact long
// patterns, sr-Cyrl-ME long unit names (ICU has Latin), and my currency
// name order (ICU takes root's "{0} {1}" for the mymr default system).
func knownDiff(loc string, o jsOptions) bool {
	switch loc {
	case "kok", "kok-Deva", "wo":
		return o.Notation == "compact" && o.CompactDisplay == "long"
	case "sr-Cyrl-ME":
		return o.UnitDisplay == "long"
	case "my":
		return o.CurrencyDisplay == "name"
	}
	return false
}

// TestNode compares with Node 22's Intl.NumberFormat (ICU 78.3, CLDR 48.2);
// see testdata/node_number.js.
func TestNode(t *testing.T) {
	ob, err := os.ReadFile("testdata/options.json")
	if err != nil {
		t.Fatal(err)
	}
	var opts []jsOptions
	if err := json.Unmarshal(ob, &opts); err != nil {
		t.Fatal(err)
	}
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
	sc.Buffer(nil, 1<<20)
	type key struct {
		loc string
		i   int
	}
	fmts := map[key]*Formatter{}
	n, fail, skipped := 0, 0, 0
	for sc.Scan() {
		fs := strings.Split(sc.Text(), "\t")
		for i := range fs {
			fs[i] = unesc(fs[i])
		}
		loc := fs[0]
		idx, _ := strconv.Atoi(fs[1])
		val, want, wantParts := fs[2], fs[3], fs[4]
		k := key{loc, idx}
		nf, ok := fmts[k]
		if !ok {
			var err error
			nf, err = New(loc, opts[idx].options())
			if err != nil {
				nf = nil
				if want != "ERR" {
					t.Errorf("%s %s: %v", loc, ob2s(opts[idx]), err)
				}
			}
			fmts[k] = nf
		}
		if nf == nil || want == "ERR" || knownDiff(loc, opts[idx]) {
			skipped++
			continue
		}
		n++
		var parts []Part
		switch {
		case strings.HasPrefix(val, "s:"):
			parts, err = nf.FormatStringToParts(val[2:])
		case strings.HasPrefix(val, "b:"):
			b, _ := new(big.Int).SetString(val[2:], 10)
			parts = nf.parts(fromBig(b))
		default:
			v, _ := strconv.ParseFloat(val, 64)
			parts = nf.FormatToParts(v)
		}
		got := join(parts)
		if err != nil || got != want || (wantParts != "" && encParts(parts) != wantParts) {
			fail++
			if fail <= 60 {
				if got == want {
					t.Errorf("%s %s %s: parts\n got %q\nwant %q", loc, ob2s(opts[idx]), val, encParts(parts), wantParts)
				} else {
					t.Errorf("%s %s %s: got %q, want %q (err %v)", loc, ob2s(opts[idx]), val, got, want, err)
				}
			}
		}
	}
	if fail > 0 {
		t.Errorf("%d of %d cases differ", fail, n)
	}
	t.Logf("%d cases compared, %d skipped (ICU errors and known data differences)", n, skipped)
}

func ob2s(o jsOptions) string {
	b, _ := json.Marshal(o)
	s := string(b)
	for _, z := range []string{`"style":"",`, `"currency":"",`, `"currencyDisplay":"",`, `"currencySign":"",`, `"unit":"",`, `"unitDisplay":"",`,
		`"notation":"",`, `"compactDisplay":"",`, `"useGrouping":null,`, `"signDisplay":"",`, `"minimumIntegerDigits":0,`,
		`"minimumFractionDigits":null,`, `"maximumFractionDigits":null,`, `"minimumSignificantDigits":null,`, `"maximumSignificantDigits":null,`,
		`"roundingIncrement":0,`, `"roundingMode":"",`, `"roundingPriority":"",`, `,"trailingZeroDisplay":""`} {
		s = strings.Replace(s, z, "", 1)
	}
	return s
}

func TestAPI(t *testing.T) {
	f, err := New("en-US", Options{Style: "currency", Currency: "usd"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Format(-1234.5); got != "-$1,234.50" {
		t.Errorf("Format = %q", got)
	}
	if got := f.FormatInt(math.MaxInt64); got != "$9,223,372,036,854,775,807.00" {
		t.Errorf("FormatInt = %q", got)
	}
	b, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	if got := f.FormatBig(b); got != "$123,456,789,012,345,678,901,234,567,890.00" {
		t.Errorf("FormatBig = %q", got)
	}
	if _, err := f.FormatString("12a"); err == nil {
		t.Error("FormatString accepted 12a")
	}
	r := f.Resolved()
	if r.Currency != "USD" || r.MinimumFractionDigits != 2 || r.MaximumFractionDigits != 2 || r.Locale != "en-US" || r.NumberingSystem != "latn" {
		t.Errorf("Resolved = %+v", r)
	}
	g, _ := New("ar-EG-u-nu-latn", Options{})
	if g.Resolved().NumberingSystem != "latn" || g.Resolved().Locale != "ar-EG-u-nu-latn" {
		t.Errorf("Resolved = %+v", g.Resolved())
	}
	if CurrencyDigits("JPY") != 0 || CurrencyDigits("KWD") != 3 || CurrencyDigits("XXQ") != 2 {
		t.Error("CurrencyDigits")
	}
	for _, o := range []Options{
		{Style: "money"},
		{Style: "currency"},
		{Style: "currency", Currency: "US"},
		{Style: "unit"},
		{Style: "unit", Unit: "furlong"},
		{MinimumFractionDigits: Int(3), MaximumFractionDigits: Int(2)},
		{MaximumSignificantDigits: Int(22)},
		{MinimumSignificantDigits: Int(3), MaximumSignificantDigits: Int(2)},
		{RoundingIncrement: 3},
		{RoundingIncrement: 5, MaximumSignificantDigits: Int(2)},
		{RoundingIncrement: 5, MinimumFractionDigits: Int(0), MaximumFractionDigits: Int(2)},
		{MinimumIntegerDigits: 22},
		{NumberingSystem: "x"},
	} {
		if _, err := New("en", o); err == nil {
			t.Errorf("New accepted %+v", o)
		}
	}
	if _, err := New("not a tag", Options{}); err == nil {
		t.Error("New accepted a bad tag")
	}
}

func FuzzFormatString(f *testing.F) {
	for _, s := range []string{"0", "-1.5", "1e21", "123456789.987654321", "NaN", "-Infinity", "0x1f", "9.995"} {
		f.Add(s, 0)
	}
	opts := []Options{
		{}, {Style: "percent"}, {Notation: "compact"}, {Notation: "scientific"}, {Notation: "engineering"},
		{Style: "currency", Currency: "EUR", CurrencyDisplay: "name"}, {Style: "unit", Unit: "kilometer-per-hour", UnitDisplay: "long"},
		{MaximumSignificantDigits: Int(3), RoundingMode: "halfEven"}, {MinimumFractionDigits: Int(100)},
		{RoundingIncrement: 25, MinimumFractionDigits: Int(2), MaximumFractionDigits: Int(2)},
	}
	fs := make([]*Formatter, len(opts))
	for i, o := range opts {
		var err error
		if fs[i], err = New("ar-EG", o); err != nil {
			f.Fatal(err)
		}
	}
	f.Fuzz(func(t *testing.T, s string, i int) {
		if len(s) > 200 {
			return
		}
		nf := fs[uint(i)%uint(len(fs))]
		p, err := nf.FormatStringToParts(s)
		if err != nil {
			return
		}
		if len(p) == 0 {
			t.Fatalf("%q: no parts", s)
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			nf.Format(v)
		}
	})
}

func TestPluralOperand(t *testing.T) {
	f, _ := New("en", Options{MinimumFractionDigits: Int(2)})
	for v, want := range map[float64]string{1: "1.00", -2.3456: "2.346", 1234567: "1234567.00"} {
		if got := f.PluralOperand(v); got != want {
			t.Errorf("PluralOperand(%v) = %q, want %q", v, got, want)
		}
	}
	// Numbers that are not finite select "other", as in
	// Intl.PluralRules; they gave "0", which is "one" in French.
	fr, _ := New("fr", Options{})
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := plural.Cardinal("fr").SelectString(fr.PluralOperand(v)); got != plural.Other {
			t.Errorf("fr plural of PluralOperand(%v) = %v, want other", v, got)
		}
	}
}

// TestGroupingLinear checks that grouping a huge integer costs memory
// linear in its digits. Prepending each group to a slice copied the
// slice every time: FormatBig of 160,000 digits took 50 s.
func TestGroupingLinear(t *testing.T) {
	f, err := New("en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{3000, 30000} {
		b, _ := new(big.Int).SetString(strings.Repeat("9", n), 10)
		want := strings.Repeat("999,", n/3-1) + "999"
		if got := f.FormatBig(b); got != want {
			t.Fatalf("FormatBig(%d nines) is wrong (%d bytes)", n, len(got))
		}
		// The input itself takes about 5n bytes to print (digits, parts,
		// output); quadratic copying would take n*n/9 * 16.
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		f.FormatBig(b)
		runtime.ReadMemStats(&m1)
		if alloc := m1.TotalAlloc - m0.TotalAlloc; alloc > uint64(200*n) {
			t.Errorf("FormatBig(%d digits) allocated %d bytes", n, alloc)
		}
	}
}

// TestHexBeyondFloat checks that a non-decimal literal beyond the float64
// range is infinite, as ECMA-402 ToIntlMathematicalValue makes every
// string numeric literal, and that a huge one is cheap. It printed every
// digit (100,000 hex digits took 20 s).
func TestHexBeyondFloat(t *testing.T) {
	f, err := New("en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"0x" + strings.Repeat("f", 256):                                 "∞",
		"0x1" + strings.Repeat("0", 256):                                "∞", // 2^1024
		"0b1" + strings.Repeat("0", 1024):                               "∞",
		"0x" + strings.Repeat("f", 100000):                              "∞",
		"0x" + strings.Repeat("f", 13) + "c" + strings.Repeat("0", 242): "∞", // 2^1024 - 2^970 rounds to 2^1024
		"0x1F":  "31",
		"0o777": "511",
	} {
		got, err := f.FormatString(in)
		if err != nil || got != want {
			t.Errorf("FormatString(%.20q...) = %q, %v; want %q", in, got, err, want)
		}
	}
	// The largest float64, 2^1024 - 2^971, is finite.
	max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 1024), new(big.Int).Lsh(big.NewInt(1), 971))
	got, err := f.FormatString("0x" + max.Text(16))
	if err != nil || !strings.HasPrefix(got, "179,769,313,486,231,570,814,527,423,731") {
		t.Errorf("FormatString(MaxFloat64 in hex) = %.40q, %v", got, err)
	}
}

// TestLiteralSeparators checks that "_" is rejected in 0x/0o/0b strings
// as in decimal ones: JavaScript's StringToNumber("0x1_0") is NaN, and
// big.Int.SetString accepted it as 16.
func TestLiteralSeparators(t *testing.T) {
	f, _ := New("en", Options{})
	for _, s := range []string{"0x1_0", "0x_10", "0b1_1", "0o7_7", "1_0"} {
		if got, err := f.FormatString(s); err == nil {
			t.Errorf("FormatString(%q) = %q, want an error", s, got)
		}
	}
	if got, err := f.FormatString("0X1F"); err != nil || got != "31" {
		t.Errorf("FormatString(0X1F) = %q, %v", got, err)
	}
}
