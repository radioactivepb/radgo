package datetime

import (
	"testing"
	"time"
)

// TestServiceFallbackIssue107: DateTimeFormat takes every locale ICU
// ships, as V8 does (Node 22.23.5, ICU 78.3): CLDR locales ICU does not
// ship give en-US even when CLDR has some data for them (gn's month
// names), and a script variant ICU lacks falls to its language (az-Arab
// to az).
func TestServiceFallbackIssue107(t *testing.T) {
	d := time.Date(2024, 3, 5, 15, 4, 0, 0, time.UTC)
	for _, c := range []struct{ tag, want, loc string }{
		{"jbo", "March 5, 2024 at 3:04 PM", "en-US"},
		{"art-lojban", "March 5, 2024 at 3:04 PM", "en-US"},
		{"la", "March 5, 2024 at 3:04 PM", "en-US"},
		{"gn", "March 5, 2024 at 3:04 PM", "en-US"},
		{"cad", "March 5, 2024 at 3:04 PM", "en-US"},
		{"agq", "5 ndzɔ̀ŋɔ̀tƗ̀dʉ̀ghà 2024 15:04", "agq"},
		{"az-Arab", "5 mart 2024/15:04", "az-Arab"},
	} {
		f, err := New(c.tag, Options{DateStyle: "long", TimeStyle: "short", TimeZone: "UTC"})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(d); got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
		if got := f.Resolved().Locale; got != c.loc {
			t.Errorf("%s: Resolved locale %q, want %q", c.tag, got, c.loc)
		}
	}
}

// TestNumberingKeywordIssue107: the tag's -u-nu- keyword is kept for an
// ICU locale without number data (lag, lkt, mgo, za), which
// DateTimeFormat takes though NumberFormat does not: ICU formats its
// digits with root's number data (Node 22.23.5, review comment 2398;
// format() there gives a space for U+202F, formatToParts does not).
func TestNumberingKeywordIssue107(t *testing.T) {
	d := time.Date(2024, 3, 5, 15, 4, 0, 0, time.UTC)
	for _, c := range []struct{ tag, want, nu string }{
		{"lag-u-nu-arab", "٥ Kʉkeenda ٢٠٢٤ ١٥:٠٤", "arab"},
		{"lkt-u-nu-arab", "Ištáwičhayazaŋ Wí ٥, ٢٠٢٤ ٣:٠٤\u202fPM", "arab"},
		{"mgo-u-nu-arab", "٢٠٢٤ imeg mbəŋchubi ٥ ١٥:٠٤", "arab"},
		{"za-CN-u-nu-hanidec", "二〇二四 ndwensam 五 一五:〇四", "hanidec"},
		{"agq-u-nu-arab", "٥ ndzɔ̀ŋɔ̀tƗ̀dʉ̀ghà ٢٠٢٤ ١٥:٠٤", "arab"},
		{"bo-u-nu-tibt", "སྤྱི་ལོ་༢༠༢༤ ཟླ་བ་གསུམ་པའི་ཚེས་༥ ༡༥:༠༤", "tibt"},
		{"lag", "5 Kʉkeenda 2024 15:04", "latn"},
	} {
		f, err := New(c.tag, Options{DateStyle: "long", TimeStyle: "short", TimeZone: "UTC"})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(d); got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
		r := f.Resolved()
		if r.NumberingSystem != c.nu {
			t.Errorf("%s: NumberingSystem %q, want %q", c.tag, r.NumberingSystem, c.nu)
		}
		if r.Locale != c.tag {
			t.Errorf("%s: Locale %q, want %q", c.tag, r.Locale, c.tag)
		}
	}
}
