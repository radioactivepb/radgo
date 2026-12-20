package duration

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/intl/number"
)

// TestServiceFallbackIssue107: DurationFormat takes NumberFormat's
// locales, as V8 does (JSDurationFormat::GetAvailableLocales returns
// JSNumberFormat's; Node 22 has no DurationFormat to compare with), so a
// locale without ICU NumberElements (lag) or not shipped by ICU (jbo)
// gives en-US.
func TestServiceFallbackIssue107(t *testing.T) {
	d := Duration{Hours: 1, Minutes: 2, Seconds: 3}
	for _, c := range []struct{ tag, want, loc string }{
		{"lag", "1 hr, 2 min, 3 sec", "en-US"},
		{"jbo", "1 hr, 2 min, 3 sec", "en-US"},
		{"art-lojban", "1 hr, 2 min, 3 sec", "en-US"},
		{"la", "1 hr, 2 min, 3 sec", "en-US"},
	} {
		f, err := New(c.tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Format(d)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
		if l := f.Locale(); l != c.loc {
			t.Errorf("%s: Locale = %q, want %q", c.tag, l, c.loc)
		}
	}
}

// TestListPatternsIssue107: unit lists use ICU's patterns for the resolved
// locale, falling back to root's where ICU has none, as ICU's
// ListFormatter does inside DurationFormat (checked against Bun 1.4.4,
// whose DurationFormat uses ICU the same way), not Intl.ListFormat's
// en-US: bo keeps root's "{0}, {1}".
func TestListPatternsIssue107(t *testing.T) {
	f, err := New("bo", Options{Style: "narrow"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.Format(Duration{Minutes: -57, Nanoseconds: 0})
	if err != nil {
		t.Fatal(err)
	}
	if got != "-57 min" {
		t.Errorf("bo narrow = %q", got)
	}
	got, err = f.Format(Duration{Hours: 1, Minutes: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got != "1 h, 2 min" {
		t.Errorf("bo narrow = %q, want root's list pattern %q", got, "1 h, 2 min")
	}
}

// TestFallbackAgreesWithNumberIssue107: New decides the fallback from
// sepData while its locale comes from number.New; both must fall back for
// exactly the same tags.
func TestFallbackAgreesWithNumberIssue107(t *testing.T) {
	tags := append(sepData.Locales(), "zz", "und", "agq", "lag", "jbo", "art-lojban", "az-Arab", "bo", "ff-Latn-SN")
	for _, tag := range tags {
		if tag == "und" {
			continue
		}
		f, err := New(tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		n, err := number.New(tag, number.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if (f.Locale() == "en-US") != (n.Resolved().Locale == "en-US") {
			t.Errorf("%s: duration locale %q, number locale %q", tag, f.Locale(), n.Resolved().Locale)
		}
	}
}

// TestScriptVariantListIssue107: a CLDR-only script variant (ku-Arab,
// which ICU does not ship) joins with its language's ICU list patterns:
// V8 hands ICU's ListFormatter the resolved locale (ku), so CLDR's own
// ku-Arab data is never seen (Bun 1.4.4; review comment 2398).
func TestScriptVariantListIssue107(t *testing.T) {
	d := Duration{Hours: 1, Minutes: 2, Seconds: 3}
	for _, c := range []struct{ tag, want string }{
		{"ku-Arab", "1 st, 2 d û 3 sn"},
		{"ms-Arab", "1 j, 2 min dan 3 saat"},
		{"mn-Mong", "1 цаг 2 мин 3 сек"},
		{"zh-Latn", "1小时2分钟3秒"},
		{"en-Shaw", "1 hr, 2 min, 3 sec"},
		{"mni-Mtei", "১ h, ২ min অমসুং ৩ s"},
	} {
		f, err := New(c.tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Format(d)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
	}
}
