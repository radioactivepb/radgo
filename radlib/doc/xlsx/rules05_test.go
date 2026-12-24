package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// partOf returns a part of a written file, "" when it is not there, and
// checks that XML parts are well formed.
func partOf(t testing.TB, data []byte, name string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".rels") {
			for d := xml.NewDecoder(bytes.NewReader(b)); ; {
				if _, err := d.Token(); err == io.EOF {
					break
				} else if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
		}
		return string(b)
	}
	return ""
}

// inOrder checks that the parts follow each other in s.
func inOrder(t testing.TB, s string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(s[at:], p)
		if i < 0 {
			t.Fatalf("no %q after offset %d in %s", p, at, s)
		}
		at += i + len(p)
	}
}

// keep writes data to $XLSX_KEEP, to look at it by hand.
func keep(t testing.TB, name string, data []byte) {
	if dir := os.Getenv("XLSX_KEEP"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func moreRules() []Rule {
	red := &Style{Fill: rgb(0xFF, 0xC7, 0xCE)}
	return []Rule{
		{Type: RuleContainsText, Text: `an "a" *?~`, Style: red},
		{Type: RuleNotContainsText, Text: "zz", Style: red},
		{Type: RuleBeginsWith, Text: "<ap>", Style: red},
		{Type: RuleEndsWith, Text: "le", Style: red},
		{Type: RuleTop10, Style: red},
		{Type: RuleTop10, Rank: 25, Percent: true, Bottom: true, Style: red},
		{Type: RuleAboveAverage, Style: red},
		{Type: RuleAboveAverage, Below: true, EqualAverage: true, Style: red},
		{Type: RuleAboveAverage, StdDev: 2, Style: red},
		{Type: RuleDuplicateValues, Style: red},
		{Type: RuleUniqueValues, Style: red, StopIfTrue: true},
		{Type: RuleContainsBlanks, Style: red},
		{Type: RuleNotContainsBlanks, Style: red},
		{Type: RuleContainsErrors, Style: red},
		{Type: RuleNotContainsErrors, Style: red},
		{Type: RuleTimePeriod, Period: PeriodLastWeek, Style: red},
		{Type: RuleIconSet, Icons: &IconSet{}},
		{Type: RuleIconSet, Icons: &IconSet{Set: Icons5Arrows, Reverse: true, HideValue: true}},
		{Type: RuleIconSet, Icons: &IconSet{Set: Icons4Rating,
			Thresholds: []Threshold{{"num", "0"}, {"num", "5"}, {"formula", "$A$1+10"}, {"percentile", "90"}},
			Strict:     []bool{false, true, false, false}}},
	}
}

func moreRulesWorkbook(t testing.TB) []byte {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("More")
	rules := moreRules()
	// One column per rule, over the same values.
	for i := range 12 {
		row := make([]any, len(rules))
		for c := range row {
			row[c] = i % 9
			if c < 4 {
				row[c] = []string{"apple", "banana", "<ap>ricot", `an "a" *?~ here`}[i%4]
			}
			if rules[c].Type == RuleTimePeriod {
				row[c] = time.Now().AddDate(0, 0, -i*2)
			}
		}
		s.WriteRow(row...)
	}
	for c, r := range rules {
		if err := s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{c, 0, c, 11}}, Rules: []Rule{r}}); err != nil {
			t.Fatalf("%s: %v", r.Type, err)
		}
	}
	s.AutoFit()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func checkMoreRules(t *testing.T, data []byte) {
	t.Helper()
	cfs, err := openBytes(t, data).Sheets[0].ConditionalFormats()
	if err != nil {
		t.Fatal(err)
	}
	want := moreRules()
	got := map[int]Rule{}
	for _, cf := range cfs {
		for _, r := range cf.Rules {
			got[cf.Ranges[0].FromCol] = r
		}
	}
	for i, w := range want {
		g := got[i]
		if g.Type != w.Type || g.Text != w.Text || g.Percent != w.Percent || g.Bottom != w.Bottom ||
			g.Below != w.Below || g.EqualAverage != w.EqualAverage || g.StdDev != w.StdDev || g.Period != w.Period {
			t.Errorf("rule %d: %+v, want %+v", i, g, w)
		}
		if w.Type == RuleTop10 && g.Rank != max(w.Rank, 0)+10*b2i(w.Rank == 0) {
			t.Errorf("rule %d: rank %d", i, g.Rank)
		}
		if w.Style != nil && (g.Style == nil || g.Style.Fill == nil) {
			t.Errorf("rule %d: no style", i)
		}
		if w.Icons == nil {
			continue
		}
		ic := g.Icons
		if ic == nil {
			t.Errorf("rule %d: no icons", i)
			continue
		}
		set := w.Icons.Set
		if set == "" {
			set = "3TrafficLights1"
		}
		if ic.Set != set || ic.Reverse != w.Icons.Reverse || ic.HideValue != w.Icons.HideValue || len(ic.Thresholds) != int(set[0]-'0') {
			t.Errorf("rule %d: icons %+v", i, ic)
		}
		if w.Icons.Thresholds != nil && (!reflect.DeepEqual(ic.Thresholds, w.Icons.Thresholds) || !reflect.DeepEqual(ic.Strict, w.Icons.Strict)) {
			t.Errorf("rule %d: thresholds %+v %v", i, ic.Thresholds, ic.Strict)
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestWriteMoreRules(t *testing.T) {
	data := moreRulesWorkbook(t)
	keep(t, "more-rules.xlsx", data)
	checkMoreRules(t, data)
	sheet := partOf(t, data, "xl/worksheets/sheet1.xml")
	inOrder(t, sheet,
		`<cfRule type="containsText" operator="containsText" text="an &quot;a&quot; *?~" dxfId="0" priority="1"><formula>NOT(ISERROR(SEARCH(&quot;an &quot;&quot;a&quot;&quot; ~*~?~~&quot;,A1)))</formula>`,
		`type="notContainsText" operator="notContains"`, `<formula>ISERROR(SEARCH(&quot;zz&quot;,B1))</formula>`,
		`<formula>LEFT(C1,LEN(&quot;&lt;ap&gt;&quot;))=&quot;&lt;ap&gt;&quot;</formula>`,
		`<formula>RIGHT(D1,LEN(&quot;le&quot;))=&quot;le&quot;</formula>`,
		`type="top10" rank="10"`, `type="top10" percent="1" bottom="1" rank="25"`,
		`type="aboveAverage" aboveAverage="0" equalAverage="1"`, `stdDev="2"`,
		`<formula>LEN(TRIM(L1))=0</formula>`, `timePeriod="lastWeek"`,
		`<cfRule type="iconSet" priority="17"><iconSet iconSet="3TrafficLights1"><cfvo type="percent" val="0"/><cfvo type="percent" val="33"/><cfvo type="percent" val="67"/></iconSet></cfRule>`,
		`<iconSet iconSet="5Arrows" showValue="0" reverse="1">`,
		`<cfvo type="num" val="5" gte="0"/><cfvo type="formula" val="$A$1+10"/>`)
}

func TestWriteMoreRulesErrors(t *testing.T) {
	w := NewWriter(io.Discard, nil)
	s, _ := w.NewSheet("S")
	num := Threshold{"num", "1"}
	for _, r := range []Rule{
		{Type: RuleContainsText},
		{Type: RuleBeginsWith, Text: strings.Repeat("x", 256)},
		// Escaped, these are over 255 characters.
		{Type: RuleContainsText, Text: strings.Repeat("*", 128)},
		{Type: RuleNotContainsText, Text: strings.Repeat("x", 254) + "?"},
		{Type: RuleTop10, Rank: -1},
		{Type: RuleTop10, Rank: 1001},
		{Type: RuleTop10, Rank: 101, Percent: true},
		{Type: RuleAboveAverage, StdDev: 4},
		{Type: RuleTimePeriod},
		{Type: RuleTimePeriod, Period: `x"/>`},
		{Type: RuleIconSet},
		{Type: RuleIconSet, Icons: &IconSet{Set: `3Arrows"/>`}},
		{Type: RuleIconSet, Icons: &IconSet{Set: "3Stars"}},
		{Type: RuleIconSet, Icons: &IconSet{Thresholds: []Threshold{num}}},
		{Type: RuleIconSet, Icons: &IconSet{Thresholds: []Threshold{{"min", ""}, num, num}}},
	} {
		if err := s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{0, 0, 0, 0}}, Rules: []Rule{r}}); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	// Up to 255 when escaped, and for the rules that escape nothing.
	for _, r := range []Rule{
		{Type: RuleContainsText, Text: strings.Repeat("~", 127) + "x"},
		{Type: RuleBeginsWith, Text: strings.Repeat("*", 255)},
	} {
		if err := s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{0, 0, 0, 0}}, Rules: []Rule{r}}); err != nil {
			t.Error(err)
		}
	}
	// A text rule without Text keeps its formula, as Excel writes rules
	// that look for another cell's text.
	err := s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{0, 0, 0, 0}}, Rules: []Rule{
		{Type: RuleContainsText, Formulas: []string{"NOT(ISERROR(SEARCH($B$1,A1)))"}}}})
	if err != nil {
		t.Error(err)
	}
}

// LibreOffice keeps every rule when it saves the workbook again. It
// writes the rules for blanks as expressions, and drops the standard
// deviations and strict thresholds from what it writes (it draws them).
func TestMoreRulesLibreOffice(t *testing.T) {
	re := soffice.Convert(t, "more-rules.xlsx", moreRulesWorkbook(t), "xlsx")
	keep(t, "more-rules-lo.xlsx", re)
	cfs, err := openBytes(t, re).Sheets[0].ConditionalFormats()
	if err != nil {
		t.Fatal(err)
	}
	want := moreRules()
	if len(cfs) != len(want) {
		t.Fatalf("%d rules after LibreOffice, want %d", len(cfs), len(want))
	}
	for _, cf := range cfs {
		g, w := cf.Rules[0], want[cf.Ranges[0].FromCol]
		typ := w.Type
		if typ == RuleContainsBlanks || typ == RuleNotContainsBlanks {
			typ = RuleExpression
		}
		if g.Type != typ || g.Text != w.Text || g.Percent != w.Percent || g.Bottom != w.Bottom || g.Period != w.Period {
			t.Errorf("column %d: %+v, want %+v", cf.Ranges[0].FromCol, g, w)
		}
		if w.Icons != nil && (g.Icons == nil || g.Icons.Reverse != w.Icons.Reverse) {
			t.Errorf("column %d: icons %+v", cf.Ranges[0].FromCol, g.Icons)
		}
	}
}
