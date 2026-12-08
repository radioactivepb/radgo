package locale

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// knownDiffs are tags where CLDR 48.2's JSON data, which this package uses,
// differs from the alias data built into ICU 78.
var knownDiffs = map[string]bool{
	"tw": true, "sgn-NO": true, "bh": true, // CLDR 48.2 aliases tw->ak, sgn-NO->nsi, bh->bho
	"en-u-tz-cst6cdt": true, "en-u-tz-est5edt": true, // POSIX zones deprecated
	"en-u-tz-mst7mdt": true, "en-u-tz-pst8pdt": true, // in CLDR 48.2 bcp47 data
}

// icuMinimizeQuirk reports tags ICU returns unchanged from minimize: "und"
// with a region and variants but no script ("und-DE-fonipa"), where
// Remove Likely Subtags gives "de-fonipa".
func icuMinimizeQuirk(t Tag) bool {
	return t.Language == "und" && t.Script == "" && t.Region != "" && len(t.Variants) > 0
}

type nodeCase struct {
	Tag   string `json:"tag"`
	Canon string `json:"canon"`
	Max   string `json:"max"`
	Min   string `json:"min"`
	Err   bool   `json:"err"`
	RTL   bool   `json:"rtl"`
	Week  *struct {
		FirstDay    int   `json:"firstDay"`
		Weekend     []int `json:"weekend"`
		MinimalDays int   `json:"minimalDays"`
	} `json:"week"`
}

// TestAgainstICU compares with Node 22's Intl (ICU 78.3, CLDR 48.2):
// Intl.getCanonicalLocales and Intl.Locale maximize/minimize over every
// alias and likely-subtags key plus random combinations. The expected
// values were generated with testdata/node_locale.js.
func TestAgainstICU(t *testing.T) {
	f, err := os.Open("testdata/node-icu78.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	var cases []nodeCase
	if err := json.NewDecoder(zr).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	var bad [6]int
	skipped, quirks, lenient := 0, 0, 0
	for _, c := range cases {
		tag, err := Parse(c.Tag)
		if knownDiffs[c.Tag] {
			skipped++
			continue
		}
		if c.Err {
			if err == nil {
				if bad[0] < 20 {
					t.Errorf("parse %q: accepted, ICU rejects", c.Tag)
				}
				bad[0]++
			}
			continue
		}
		if err != nil {
			if bad[0] < 20 {
				t.Errorf("parse %q: %v", c.Tag, err)
			}
			bad[0]++
			continue
		}
		canon := tag.Canonical()
		if got := canon.String(); got != c.Canon {
			if bad[1] < 40 {
				t.Errorf("canonical %q: got %q want %q", c.Tag, got, c.Canon)
			}
			bad[1]++
		}
		if m, _ := canon.Maximize(); m.String() != c.Max {
			if bad[2] < 40 {
				t.Errorf("maximize %q: got %q want %q", c.Tag, m.String(), c.Max)
			}
			bad[2]++
		}
		if c.Week != nil {
			w := canon.WeekInfo()
			got := fmt.Sprintf("%d %v %d", isoDay(w.FirstDay), isoDays(w.Weekend), w.MinimalDays)
			want := fmt.Sprintf("%d %v %d", c.Week.FirstDay, c.Week.Weekend, c.Week.MinimalDays)
			if got != want {
				if bad[4] < 40 {
					t.Errorf("week info %q: got %s want %s", c.Tag, got, want)
				}
				bad[4]++
			}
		}
		if got := canon.IsRightToLeft(); got != c.RTL {
			if bad[5] < 40 {
				t.Errorf("right to left %q: got %v", c.Tag, got)
			}
			bad[5]++
		}
		if icuMinimizeQuirk(canon) {
			quirks++
			continue
		}
		if m, _ := canon.Minimize(); m.String() != c.Min {
			// ICU sometimes keeps "und" (und-CW, und-Hant) where Remove
			// Likely Subtags finds a shorter tag. Accept a result that is
			// no longer than ICU's and maximizes back to the same tag.
			mx, _ := canon.Maximize()
			back, _ := m.Maximize()
			if back.String() == mx.String() && len(m.String()) <= len(c.Min) {
				lenient++
				continue
			}
			if bad[3] < 40 {
				t.Errorf("minimize %q: got %q want %q", c.Tag, m.String(), c.Min)
			}
			bad[3]++
		}
	}
	t.Logf("%d cases; mismatches: parse %d, canonical %d, maximize %d, minimize %d, week %d, direction %d; not compared: %d known data differences, %d minimize quirks; minimize accepted as equivalent: %d", len(cases), bad[0], bad[1], bad[2], bad[3], bad[4], bad[5], skipped, quirks, lenient)
}

// isoDay numbers days as ECMA-402 does: 1 = Monday ... 7 = Sunday.
func isoDay(d time.Weekday) int {
	if d == time.Sunday {
		return 7
	}
	return int(d)
}

func isoDays(ds []time.Weekday) []int {
	out := make([]int, len(ds))
	for i, d := range ds {
		out[i] = isoDay(d)
	}
	return out
}

func ExampleTag_WeekInfo() {
	for _, s := range []string{"en-US", "de", "ar-EG", "en-u-fw-mon"} {
		t, _ := Parse(s)
		w := t.WeekInfo()
		fmt.Println(s, w.FirstDay, w.Weekend, w.MinimalDays)
	}
	// Output:
	// en-US Sunday [Saturday Sunday] 1
	// de Monday [Saturday Sunday] 4
	// ar-EG Saturday [Friday Saturday] 1
	// en-u-fw-mon Monday [Saturday Sunday] 1
}
