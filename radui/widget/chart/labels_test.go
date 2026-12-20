package chart

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/number"
)

func TestLabelsNumbers(t *testing.T) {
	for _, c := range []struct {
		tag  string
		want string
	}{
		{"en-US", `["0.0" "0.5" "1,234.5" "-2.5" "25K" "12.5K" "1.2M"]`},
		{"de-DE", `["0,0" "0,5" "1.234,5" "-2,5" "25.000" "12.500" "1,2\u00a0Mio."]`},
		{"ar-EG", `["٠٫٠" "٠٫٥" "١٬٢٣٤٫٥" "\u061c-٢٫٥" "٢٥\u00a0ألف" "١٢٫٥\u00a0ألف" "١٫٢\u00a0مليون"]`},
		{"ja-JP", `["0.0" "0.5" "1,234.5" "-2.5" "2.5万" "1.25万" "120万"]`},
	} {
		var l labeler
		l.setLocale(c.tag)
		var got []string
		for _, v := range []float64{0, 0.5, 1234.5, -2.5} {
			got = append(got, l.number(&Axis{}, v, 0.5, 2000))
		}
		got = append(got, l.number(&Axis{}, 25000, 5000, 60000))
		got = append(got, l.number(&Axis{}, 12500, 2500, 20000))
		got = append(got, l.number(&Axis{}, 1.2e6, 2e5, 2e6))
		if s := fmt.Sprintf("%q", got); s != c.want {
			t.Errorf("%s: %s\n want %s", c.tag, s, c.want)
		}
	}
}

func TestLabelsOptions(t *testing.T) {
	var l labeler
	l.setLocale("en-US")
	pct := &Axis{Number: &number.Options{Style: "percent"}}
	if got := l.number(pct, 0.25, 0.05, 1); got != "25%" {
		t.Errorf("percent %q", got)
	}
	bad := &Axis{Number: &number.Options{Style: "nonsense"}}
	if got := l.number(bad, 1.5, 0.5, 2); got != "1.5" {
		t.Errorf("bad options %q", got)
	}
	f := &Axis{Format: func(v float64) string { return fmt.Sprintf("<%v>", v) }}
	if got := l.number(f, 3, 1, 3); got != "<3>" {
		t.Errorf("Format %q", got)
	}
	if got := l.time(&Axis{Time: true, Format: f.Format}, 3, unitDay); got != "<3>" {
		t.Errorf("time Format %q", got)
	}
	if got := l.value(&Axis{}, 1.2345, 0.5, unitNone); got != "1.23" {
		t.Errorf("value %q", got)
	}
	if got := l.value(&Axis{}, 123456, 50000, unitNone); got != "123K" {
		t.Errorf("value compact %q", got)
	}
	if got := l.number(&Axis{}, nan(), 1, 1); got != "-" {
		t.Errorf("NaN %q", got)
	}
	// Axes set again and again do not grow the cache without end.
	for range 100 {
		a := (&Axis{Number: &number.Options{Style: "percent"}}).copied()
		l.number(&a, 0.5, 0.1, 1)
	}
	if len(l.custom) > maxCustom {
		t.Errorf("%d custom formatters kept", len(l.custom))
	}
	// A locale change drops the cache.
	l.setLocale("de-DE")
	if got := l.number(&Axis{}, 1.5, 0.5, 2); got != "1,5" {
		t.Errorf("after locale change %q", got)
	}
	if got := l.number(pct, 0.25, 0.05, 1); got != "25\u00a0%" {
		t.Errorf("percent after change %q", got)
	}
}

func TestLabelsTime(t *testing.T) {
	x := TimeX(time.Date(2026, 3, 8, 14, 5, 9, 0, time.UTC))
	a := &Axis{Time: true, Location: time.UTC}
	for _, c := range []struct {
		tag  string
		want string
	}{
		{"en-US", `["2:05:09\u202fPM" "2:05\u202fPM" "Mar 8" "Mar 2026" "2026"]`},
		{"de-DE", `["14:05:09" "14:05" "8. März" "März 2026" "2026"]`},
		{"ja-JP", `["14:05:09" "14:05" "3月8日" "2026年3月" "2026年"]`},
	} {
		var l labeler
		l.setLocale(c.tag)
		var got []string
		for _, u := range []timeUnit{unitSecond, unitMinute, unitDay, unitMonth, unitYear} {
			got = append(got, l.time(a, x, u))
		}
		if s := fmt.Sprintf("%q", got); s != c.want {
			t.Errorf("%s: %s\n want %s", c.tag, s, c.want)
		}
	}
	// Tooltip values on a time axis carry the date when ticks are days
	// or longer apart.
	var lv labeler
	lv.setLocale("en-US")
	var vals []string
	for _, u := range []timeUnit{unitMinute, unitDay, unitMonth} {
		vals = append(vals, lv.value(a, x, 86400, u))
	}
	if s := fmt.Sprintf("%q", vals); s != `["2:05:09\u202fPM" "Mar 8, 2:05\u202fPM" "Mar 8, 2026"]` {
		t.Errorf("values %s", s)
	}
	// Out of range: a number.
	var l labeler
	l.setLocale("en-US")
	if got := l.time(a, 1e15, unitYear); got != "1,000,000,000,000,000" {
		t.Errorf("far future %q", got)
	}
}

func TestFracDigits(t *testing.T) {
	for _, c := range []struct {
		step float64
		want int
	}{{1, 0}, {5, 0}, {0.5, 1}, {0.25, 2}, {0.1, 1}, {0.02, 2}, {1e-7, 7}, {0, 0}} {
		if got := fracDigits(c.step); got != c.want {
			t.Errorf("fracDigits(%v) = %d, want %d", c.step, got, c.want)
		}
	}
}
