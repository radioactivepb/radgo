package duration

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/intl/number"
)

type nodeCase struct {
	L  string         `json:"l"`
	O  map[string]any `json:"o"`
	D  map[string]any `json:"d"`
	R  map[string]any `json:"r"`
	F  *string        `json:"f"`
	P  [][]string     `json:"p"`
	E  string         `json:"e"`
	CE string         `json:"ce"`
}

func optsOf(o map[string]any) Options {
	var r Options
	str := func(k string) string { s, _ := o[k].(string); return s }
	r.Style, r.NumberingSystem = str("style"), str("numberingSystem")
	set := func(u *Unit, name string) { u.Style, u.Display = str(name), str(name+"Display") }
	set(&r.Years, "years")
	set(&r.Months, "months")
	set(&r.Weeks, "weeks")
	set(&r.Days, "days")
	set(&r.Hours, "hours")
	set(&r.Minutes, "minutes")
	set(&r.Seconds, "seconds")
	set(&r.Milliseconds, "milliseconds")
	set(&r.Microseconds, "microseconds")
	set(&r.Nanoseconds, "nanoseconds")
	if v, ok := o["fractionalDigits"].(float64); ok {
		r.FractionalDigits = Int(int(v))
	}
	return r
}

func durOf(m map[string]any) Duration {
	var d Duration
	get := func(k string) float64 {
		switch v := m[k].(type) {
		case float64:
			return v
		case string:
			switch v {
			case "NaN":
				return math.NaN()
			case "Infinity":
				return math.Inf(1)
			}
		}
		return 0
	}
	d.Years, d.Months, d.Weeks, d.Days, d.Hours = get("years"), get("months"), get("weeks"), get("days"), get("hours")
	d.Minutes, d.Seconds, d.Milliseconds, d.Microseconds, d.Nanoseconds = get("minutes"), get("seconds"), get("milliseconds"), get("microseconds"), get("nanoseconds")
	return d
}

func resolvedMap(r Resolved) map[string]any {
	m := map[string]any{"locale": r.Locale, "numberingSystem": r.NumberingSystem, "style": r.Style}
	for name, u := range map[string]Unit{"years": r.Years, "months": r.Months, "weeks": r.Weeks, "days": r.Days, "hours": r.Hours,
		"minutes": r.Minutes, "seconds": r.Seconds, "milliseconds": r.Milliseconds, "microseconds": r.Microseconds, "nanoseconds": r.Nanoseconds} {
		m[name], m[name+"Display"] = u.Style, u.Display
	}
	if r.FractionalDigits >= 0 {
		m["fractionalDigits"] = float64(r.FractionalDigits)
	}
	return m
}

func TestReference(t *testing.T) {
	file := os.Getenv("DUR_FILE")
	if file == "" {
		file = "testdata/bun-duration.jsonl.gz"
	}
	fh, err := os.Open(file)
	if err != nil {
		t.Skip(err)
	}
	defer fh.Close()
	zr, err := gzip.NewReader(fh)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(nil, 1<<22)
	var n, bad, skipped int
	cats := map[string]int{}
	for sc.Scan() {
		var c nodeCase
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		n++
		// The reference predates ES2025's rules for fractional units
		// (display "always" is now a RangeError, and an explicit
		// "numeric" defaults display to "auto"); those are tested by hand.
		old := false
		for _, u := range []string{"milliseconds", "microseconds", "nanoseconds"} {
			if c.O[u] == "numeric" || c.O[u+"Display"] == "always" {
				old = true
			}
		}
		// ES2025 also drops minutes that are zero with display "auto" even
		// when seconds follow; the reference still shows them. And ICU's
		// sr-Cyrl-ME data is the Latin one (see intl/datetime knownDiff).
		if c.O["minutesDisplay"] == "auto" || strings.HasPrefix(c.L, "sr-Cyrl-ME") {
			old = true
		}
		if old {
			skipped++
			continue
		}
		desc := fmt.Sprintf("%s %v %v", c.L, c.O, c.D)
		fail := func(cat, f string, a ...any) {
			bad++
			cats[cat]++
			if bad <= 40 {
				t.Errorf("%s\n\t"+f, append([]any{desc}, a...)...)
			}
		}
		f, err := New(c.L, optsOf(c.O))
		if c.CE != "" {
			if err == nil {
				fail("ce", "want constructor error %s, got none", c.CE)
			}
			continue
		}
		if err != nil {
			fail("ce", "unexpected error %v", err)
			continue
		}
		res := resolvedMap(f.Resolved())
		// Non-default numbering systems: ICU's CLDR sources carry
		// locale-specific symbols (nb, sv, ms, ...) that cldr-json leaves
		// out, so only compare locales known to have none.
		if def, _ := number.New(c.L[:strings.IndexAny(c.L+"-", "-")], number.Options{}); def != nil &&
			def.Resolved().NumberingSystem != f.Resolved().NumberingSystem &&
			!strings.Contains(" en de fr ja hi ar ru es it pt zh ko tr pl uk ", " "+c.L[:strings.IndexAny(c.L+"-", "-")]+" ") {
			skipped++
			continue
		}
		if want, _ := c.R["locale"].(string); want != res["locale"] {
			skipped++ // the reference lacks this locale's data
			continue
		}
		for k, v := range c.R {
			if res[k] != v {
				fail("resolved", "resolved %s = %v, want %v", k, res[k], v)
				break
			}
		}
		parts, err := f.FormatToParts(durOf(c.D))
		if c.E != "" {
			if err == nil {
				fail("e", "want format error %s, got %q", c.E, parts)
			}
			continue
		}
		if err != nil {
			fail("e", "unexpected error %v", err)
			continue
		}
		var got strings.Builder
		for _, p := range parts {
			got.WriteString(p.Value)
		}
		if got.String() != *c.F {
			fail("format", "got  %q\n\twant %q", got.String(), *c.F)
			continue
		}
		var gp [][]string
		for _, p := range parts {
			if p.Unit != "" {
				gp = append(gp, []string{p.Type, p.Value, p.Unit})
			} else {
				gp = append(gp, []string{p.Type, p.Value})
			}
		}
		if fmt.Sprint(gp) != fmt.Sprint(c.P) {
			fail("parts", "parts\n\tgot  %v\n\twant %v", gp, c.P)
		}
	}
	t.Logf("%d cases, %d skipped, %d differ: %v", n, skipped, bad, cats)
}
