package xlsx

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"maps"
	"strings"
	"testing"
)

// writtenPriorities adds the formats and reads back the priority of each
// rule, by its formula.
func writtenPriorities(t *testing.T, formats []ConditionalFormat) map[string]int {
	t.Helper()
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("Data")
	for _, cf := range formats {
		if err := s.AddConditionalFormat(cf); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	cfs, err := openBytes(t, b.Bytes()).Sheets[0].ConditionalFormats()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, cf := range cfs {
		for _, r := range cf.Rules {
			got[r.Formulas[0]] = r.Priority
		}
	}
	return got
}

func exprFormat(row int, rules ...Rule) ConditionalFormat {
	for i := range rules {
		rules[i].Type = RuleExpression
	}
	return ConditionalFormat{Ranges: []Range{{0, row, 0, row}}, Rules: rules}
}

func TestRulePriorityWritten(t *testing.T) {
	got := writtenPriorities(t, []ConditionalFormat{
		exprFormat(0, Rule{Formulas: []string{"none1"}}, Rule{Formulas: []string{"seven"}, Priority: 7}),
		exprFormat(1, Rule{Formulas: []string{"two"}, Priority: 2}, Rule{Formulas: []string{"negative"}, Priority: -3}),
		exprFormat(2, Rule{Formulas: []string{"seven again"}, Priority: 7}, Rule{Formulas: []string{"none2"}}),
	})
	want := map[string]int{"two": 1, "seven": 2, "seven again": 3, "none1": 4, "negative": 5, "none2": 6}
	if !maps.Equal(got, want) {
		t.Errorf("priorities %v, want %v", got, want)
	}

	// Copying formats in file order keeps which rule wins.
	wb := openBytes(t, excelFiles(t, `<conditionalFormatting sqref="A1"><cfRule type="expression" priority="2"><formula>FIRST</formula></cfRule></conditionalFormatting>`+
		`<conditionalFormatting sqref="A1"><cfRule type="expression" priority="1"><formula>SECOND</formula></cfRule></conditionalFormatting>`, "", "", nil))
	cfs, err := wb.Sheets[0].ConditionalFormats()
	if err != nil {
		t.Fatal(err)
	}
	if got := writtenPriorities(t, cfs); got["FIRST"] != 2 || got["SECOND"] != 1 {
		t.Errorf("copy: priorities %v", got)
	}
}

// A refused format takes no rule numbers and leaves no styles.
func TestRefusedConditionalFormat(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("Data")
	styled := Rule{Type: RuleExpression, Formulas: []string{"1"}, Style: &Style{Bold: true, NumFormat: "0.000"}}
	err := s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{0, 0, 0, 0}}, Rules: []Rule{styled, styled, {Type: "nonsense"}}})
	if err == nil {
		t.Fatal("no error")
	}
	if s.nRules != 0 {
		t.Errorf("%d rules counted after a refused format", s.nRules)
	}
	if err := s.AddConditionalFormat(exprFormat(0, Rule{Formulas: []string{"1"}})); err != nil {
		t.Fatal(err)
	}
	if s.nRules != 1 {
		t.Errorf("%d rules counted, want 1", s.nRules)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for part, unwanted := range map[string]string{"xl/styles.xml": "0.000", "xl/worksheets/sheet1.xml": `priority="2"`} {
		p, err := fs.ReadFile(z, part)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(p), unwanted) {
			t.Errorf("%s holds %s: %s", part, unwanted, p)
		}
	}
}
