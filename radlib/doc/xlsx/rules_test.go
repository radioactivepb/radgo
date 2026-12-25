package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// excelFiles builds a workbook shaped like Excel's output (hand-written
// from ECMA-376 and the structure Excel saves; no file saved by Excel is
// copied): one sheet with the given tail after sheetData, the styles
// part, and extra parts.
func excelFiles(t testing.TB, sheetTail, styles string, sheetRels string, extra map[string]string) []byte {
	t.Helper()
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="png" ContentType="image/png"/><Default Extension="jpeg" ContentType="image/jpeg"/><Default Extension="vml" ContentType="application/vnd.openxmlformats-officedocument.vmlDrawing"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`,
		"_rels/.rels":     `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Data" sheetId="1" r:id="rId1"/><sheet name="Lists" sheetId="2" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet2.xml"/><Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:x14ac="http://schemas.microsoft.com/office/spreadsheetml/2009/9/ac" mc:Ignorable="x14ac"><dimension ref="A1:C3"/><sheetViews><sheetView workbookViewId="0"/></sheetViews><sheetFormatPr defaultRowHeight="15" x14ac:dyDescent="0.25"/>` +
			`<sheetData><row r="1"><c r="A1"><v>7</v></c><c r="B1"><v>-2</v></c></row><row r="2"><c r="A2"><v>3</v></c></row></sheetData>` + sheetTail + `</worksheet>`,
		"xl/worksheets/sheet2.xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData/></worksheet>`,
		"xl/styles.xml":            `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` + styles + `</styleSheet>`,
	}
	if sheetRels != "" {
		files["xl/worksheets/_rels/sheet1.xml.rels"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + sheetRels + `</Relationships>`
	}
	for k, v := range extra {
		files[k] = v
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		w, _ := z.Create(name)
		w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const excelStyles = `<numFmts count="1"><numFmt numFmtId="164" formatCode="0.0%"/></numFmts><fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border/></borders><cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellXfs>` +
	`<dxfs count="2"><dxf><font><b/><color rgb="FF9C0006"/></font><fill><patternFill><bgColor rgb="FFFFC7CE"/></patternFill></fill></dxf>` +
	`<dxf><font><i/><color theme="1"/></font><numFmt numFmtId="164" formatCode="0.0%"/><border><left style="thin"><color rgb="FF00FF00"/></left></border></dxf></dxfs>`

const excelTail = `<conditionalFormatting sqref="A1:A10"><cfRule type="cellIs" dxfId="0" priority="2" operator="greaterThan"><formula>5</formula></cfRule><cfRule type="cellIs" dxfId="1" priority="3" stopIfTrue="1" operator="between"><formula>-1</formula><formula>$B$1</formula></cfRule></conditionalFormatting>` +
	`<conditionalFormatting sqref="C1:C20 E1"><cfRule type="colorScale" priority="4"><colorScale><cfvo type="min"/><cfvo type="percentile" val="50"/><cfvo type="max"/><color rgb="FFF8696B"/><color rgb="FFFFEB84"/><color rgb="FF63BE7B"/></colorScale></cfRule>` +
	`<cfRule type="dataBar" priority="5"><dataBar showValue="0"><cfvo type="num" val="0"/><cfvo type="max"/><color rgb="FF638EC6"/></dataBar><extLst><ext uri="{B025F937-C7B1-47D3-B67F-A62EFF666E3E}" xmlns:x14="http://schemas.microsoft.com/office/spreadsheetml/2009/9/main"><x14:id>{1}</x14:id></ext></extLst></cfRule>` +
	`<cfRule type="expression" dxfId="0" priority="1"><formula>MOD(ROW(),2)=0</formula></cfRule><cfRule type="top10" priority="6" rank="3"/></conditionalFormatting>` +
	`<dataValidations count="3"><dataValidation type="list" allowBlank="1" showInputMessage="1" showErrorMessage="1" promptTitle="Colour" prompt="Pick one" sqref="D2:D10"><formula1>"Red,Green,Blue"</formula1></dataValidation>` +
	`<dataValidation type="decimal" errorStyle="warning" operator="greaterThan" allowBlank="1" showErrorMessage="1" errorTitle="Too small" error="Must be over 1.5" sqref="E2"><formula1>1.5</formula1></dataValidation>` +
	`<dataValidation type="whole" showErrorMessage="1" sqref="F1:F5 G1"><formula1>1</formula1><formula2>10</formula2></dataValidation></dataValidations>` +
	`<pageMargins left="0.7" right="0.7" top="0.75" bottom="0.75" header="0.3" footer="0.3"/>` +
	`<extLst><ext uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}" xmlns:x14="http://schemas.microsoft.com/office/spreadsheetml/2009/9/main"><x14:conditionalFormattings><x14:conditionalFormatting xmlns:xm="http://schemas.microsoft.com/office/excel/2006/main"><x14:cfRule type="dataBar" id="{1}"><x14:dataBar minLength="0" maxLength="100"/></x14:cfRule><xm:sqref>C1:C20</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext>` +
	`<ext uri="{CCE6A557-97BC-4b89-ADB6-D9C93CAAB3DF}" xmlns:x14="http://schemas.microsoft.com/office/spreadsheetml/2009/9/main"><x14:dataValidations count="1" xmlns:xm="http://schemas.microsoft.com/office/excel/2006/main"><x14:dataValidation type="list" allowBlank="1" showInputMessage="1" showErrorMessage="1"><x14:formula1><xm:f>Lists!$A$1:$A$3</xm:f></x14:formula1><xm:sqref>H2:H9</xm:sqref></x14:dataValidation></x14:dataValidations></ext></extLst>`

func openBytes(t testing.TB, data []byte) *Workbook {
	t.Helper()
	wb, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return wb
}

func rgb(r, g, b uint8) color.Color { return color.NRGBA{r, g, b, 255} }

func TestReadRulesExcelShaped(t *testing.T) {
	wb := openBytes(t, excelFiles(t, excelTail, excelStyles, "", nil))
	s := wb.Sheets[0]
	cfs, err := s.ConditionalFormats()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfs) != 2 || len(cfs[0].Rules) != 2 || len(cfs[1].Rules) != 4 {
		t.Fatalf("cfs %+v", cfs)
	}
	r0 := cfs[0].Rules[0]
	if r0.Type != RuleCellIs || r0.Operator != "greaterThan" || !reflect.DeepEqual(r0.Formulas, []string{"5"}) || r0.Priority != 2 {
		t.Errorf("rule 0 %+v", r0)
	}
	if st := r0.Style; st == nil || !st.Bold || st.Color != rgb(0x9C, 0, 6) || st.Fill != rgb(0xFF, 0xC7, 0xCE) {
		t.Errorf("rule 0 style %+v", r0.Style)
	}
	r1 := cfs[0].Rules[1]
	if !r1.StopIfTrue || !reflect.DeepEqual(r1.Formulas, []string{"-1", "$B$1"}) || r1.Style == nil || !r1.Style.Italic || r1.Style.Color != nil || r1.Style.NumFormat != "0.0%" || r1.Style.Border != rgb(0, 255, 0) {
		t.Errorf("rule 1 %+v %+v", r1, r1.Style)
	}
	if !reflect.DeepEqual(cfs[1].Ranges, []Range{{2, 0, 2, 19}, {4, 0, 4, 0}}) {
		t.Errorf("ranges %v", cfs[1].Ranges)
	}
	cs := cfs[1].Rules[0]
	if cs.Type != RuleColorScale || len(cs.Scale) != 3 || cs.Scale[1].At != (Threshold{"percentile", "50"}) || cs.Scale[2].Color != rgb(0x63, 0xBE, 0x7B) {
		t.Errorf("colour scale %+v", cs)
	}
	db := cfs[1].Rules[1]
	if db.Type != RuleDataBar || db.Bar == nil || !db.Bar.HideValue || db.Bar.Min != (Threshold{"num", "0"}) || db.Bar.Max.Type != "max" || db.Bar.Color != rgb(0x63, 0x8E, 0xC6) {
		t.Errorf("data bar %+v %+v", db, db.Bar)
	}
	if ex := cfs[1].Rules[2]; ex.Type != RuleExpression || ex.Formulas[0] != "MOD(ROW(),2)=0" || ex.Priority != 1 {
		t.Errorf("expression %+v", ex)
	}
	if top := cfs[1].Rules[3]; top.Type != "top10" {
		t.Errorf("top10 %+v", top)
	}
	vals, err := s.Validations()
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != 4 {
		t.Fatalf("%d validations", len(vals))
	}
	want0 := Validation{Ranges: []Range{{3, 1, 3, 9}}, Type: "list", Formula1: `"Red,Green,Blue"`, List: []string{"Red", "Green", "Blue"}, AllowBlank: true, PromptTitle: "Colour", Prompt: "Pick one"}
	if !reflect.DeepEqual(vals[0], want0) {
		t.Errorf("validation 0 %+v", vals[0])
	}
	if v := vals[1]; v.Type != "decimal" || v.Operator != "greaterThan" || v.ErrorStyle != "warning" || v.Formula1 != "1.5" || v.Error != "Must be over 1.5" {
		t.Errorf("validation 1 %+v", v)
	}
	if v := vals[2]; v.Type != "whole" || v.Operator != "" || v.Formula2 != "10" || len(v.Ranges) != 2 {
		t.Errorf("validation 2 %+v", v)
	}
	if v := vals[3]; v.Type != "list" || v.Formula1 != "Lists!$A$1:$A$3" || v.List != nil || !reflect.DeepEqual(v.Ranges, []Range{{7, 1, 7, 8}}) {
		t.Errorf("x14 validation %+v", v)
	}
	// Cells still read, and a second call uses the cache.
	rows, _ := s.ReadAll()
	if len(rows) != 2 || rows[0][0] != "7" {
		t.Errorf("rows %v", rows)
	}
	if again, _ := s.ConditionalFormats(); &again[0] != &cfs[0] {
		t.Error("not cached")
	}
}

func rulesWorkbook(t testing.TB) []byte {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("Data")
	for i := 0; i < 20; i++ {
		s.WriteRow(i-3, i*i, float64(i)/2, "", "", "")
	}
	red, green := rgb(0xFF, 0xC7, 0xCE), rgb(0xC6, 0xEF, 0xCE)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{0, 0, 0, 9}}, Rules: []Rule{
		{Type: RuleCellIs, Operator: "greaterThan", Formulas: []string{"5"}, Style: &Style{Fill: green, Bold: true}},
		{Type: RuleCellIs, Operator: "lessThan", Formulas: []string{"=0"}, Style: &Style{Fill: red, Color: rgb(0x9C, 0, 6)}, StopIfTrue: true},
	}}))
	must(s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{2, 0, 2, 19}}, Rules: []Rule{
		{Type: RuleColorScale, Scale: []ColorStop{{Threshold{"min", ""}, rgb(0xF8, 0x69, 0x6B)}, {Threshold{"max", ""}, rgb(0x63, 0xBE, 0x7B)}}},
		{Type: RuleDataBar, Bar: &DataBar{Color: rgb(0x63, 0x8E, 0xC6)}},
	}}))
	must(s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{{1, 0, 1, 19}}, Rules: []Rule{
		{Type: RuleExpression, Formulas: []string{"MOD(B1,2)=0"}, Style: &Style{Italic: true, NumFormat: "0.0"}},
	}}))
	must(s.AddValidation(Validation{Ranges: []Range{{3, 1, 3, 1}}, Type: "list", List: []string{"Red", "Green", "Blue"}, Prompt: "Pick a colour"}))
	must(s.AddValidation(Validation{Ranges: []Range{{4, 1, 4, 1}}, Type: "decimal", Operator: "greaterThanOrEqual", Formula1: "2", Error: "At least 2", ErrorTitle: "Too small"}))
	must(s.AddValidation(Validation{Ranges: []Range{{5, 1, 5, 4}}, Type: "whole", Formula1: "1", Formula2: "10", AllowBlank: true, ErrorStyle: "warning"}))
	must(s.AddValidation(Validation{Ranges: []Range{{5, 6, 5, 6}}, Type: "textLength", Operator: "lessThanOrEqual", Formula1: "5"}))
	must(s.AddValidation(Validation{Ranges: []Range{{5, 7, 5, 7}}, Type: "date", Formula1: "DATE(2026,1,1)", Formula2: "DATE(2026,12,31)"}))
	must(s.AddValidation(Validation{Ranges: []Range{{5, 8, 5, 8}}, Type: "custom", Formula1: "ISNUMBER(F9)"}))
	s.Merge(Range{4, 15, 5, 15})
	must(w.Close())
	return b.Bytes()
}

func checkRulesWorkbook(t *testing.T, wb *Workbook) {
	t.Helper()
	s := wb.Sheets[0]
	cfs, err := s.ConditionalFormats()
	if err != nil {
		t.Fatal(err)
	}
	var all []Rule
	for _, cf := range cfs {
		all = append(all, cf.Rules...)
	}
	if len(all) != 5 {
		t.Fatalf("%d rules: %+v", len(all), cfs)
	}
	byType := map[RuleType][]Rule{}
	for _, r := range all {
		byType[r.Type] = append(byType[r.Type], r)
	}
	ci := byType[RuleCellIs]
	if len(ci) != 2 || ci[0].Operator != "greaterThan" || ci[0].Formulas[0] != "5" || ci[0].Style == nil || !ci[0].Style.Bold || ci[0].Style.Fill == nil {
		t.Errorf("cellIs %+v", ci)
	}
	if len(ci) == 2 && (ci[1].Formulas[0] != "0" || ci[1].Style == nil || ci[1].Style.Color == nil) {
		t.Errorf("cellIs 2 %+v %+v", ci[1], ci[1].Style)
	}
	if cs := byType[RuleColorScale]; len(cs) != 1 || len(cs[0].Scale) != 2 {
		t.Errorf("colour scale %+v", cs)
	}
	if db := byType[RuleDataBar]; len(db) != 1 || db[0].Bar == nil || db[0].Bar.Color == nil {
		t.Errorf("data bar %+v", db)
	}
	if ex := byType[RuleExpression]; len(ex) != 1 || ex[0].Formulas[0] != "MOD(B1,2)=0" || ex[0].Style == nil || !ex[0].Style.Italic {
		t.Errorf("expression %+v", ex)
	}
	vals, err := s.Validations()
	if err != nil {
		t.Fatal(err)
	}
	byKind := map[string]Validation{}
	for _, v := range vals {
		byKind[string(v.Type)] = v
	}
	if len(vals) != 6 {
		t.Errorf("%d validations: %+v", len(vals), vals)
	}
	if v := byKind["list"]; !reflect.DeepEqual(v.List, []string{"Red", "Green", "Blue"}) || v.Prompt != "Pick a colour" {
		t.Errorf("list %+v", v)
	}
	if v := byKind["decimal"]; v.Operator != "greaterThanOrEqual" || v.Formula1 != "2" || v.Error != "At least 2" {
		t.Errorf("decimal %+v", v)
	}
	if v := byKind["whole"]; v.Formula2 != "10" || !v.AllowBlank || v.ErrorStyle != "warning" || len(v.Ranges) != 1 || v.Ranges[0] != (Range{5, 1, 5, 4}) {
		t.Errorf("whole %+v", v)
	}
	if v := byKind["custom"]; v.Formula1 != "ISNUMBER(F9)" {
		t.Errorf("custom %+v", v)
	}
}

func TestWriteRulesRoundTrip(t *testing.T) {
	wb := openBytes(t, rulesWorkbook(t))
	checkRulesWorkbook(t, wb)
	cfs, _ := wb.Sheets[0].ConditionalFormats()
	for i, cf := range cfs {
		for j, r := range cf.Rules {
			if r.Priority == 0 {
				t.Errorf("cf %d rule %d: no priority", i, j)
			}
		}
	}
}

func TestRulesLibreOffice(t *testing.T) {
	re := soffice.Convert(t, "rules.xlsx", rulesWorkbook(t), "xlsx")
	checkRulesWorkbook(t, openBytes(t, re))
}

func TestRulesLibreOfficeFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "interop", "lo-rules.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	checkRulesWorkbook(t, openBytes(t, data))
}

func TestWriteRulesErrors(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("S")
	r := []Range{{0, 0, 0, 0}}
	for _, cf := range []ConditionalFormat{
		{Ranges: r},
		{Rules: []Rule{{Type: RuleExpression, Formulas: []string{"1"}}}},
		{Ranges: r, Rules: []Rule{{Type: "bogus"}}},
		{Ranges: r, Rules: []Rule{{Type: RuleCellIs, Operator: "like", Formulas: []string{"1"}}}},
		{Ranges: r, Rules: []Rule{{Type: RuleCellIs, Operator: "between", Formulas: []string{"1"}}}},
		{Ranges: r, Rules: []Rule{{Type: RuleColorScale, Scale: []ColorStop{{Threshold{"min", ""}, rgb(1, 2, 3)}}}}},
		{Ranges: r, Rules: []Rule{{Type: RuleDataBar}}},
		{Ranges: []Range{{0, 0, MaxCols, 0}}, Rules: []Rule{{Type: RuleExpression, Formulas: []string{"1"}}}},
		{Ranges: r, Rules: []Rule{{Type: RuleCellIs, Operator: "greaterThan", Formulas: []string{"="}}}},
	} {
		if err := s.AddConditionalFormat(cf); err == nil {
			t.Errorf("accepted %+v", cf)
		}
	}
	long := strings.Repeat("x", 100)
	for _, v := range []Validation{
		{Type: "list", List: []string{"a"}},
		{Ranges: r, Type: "list", List: []string{long, long, long}},
		{Ranges: r, Type: "list", List: []string{"a,b"}},
		{Ranges: r, Type: "whole", Formula1: "1"},
		{Ranges: r, Type: "regex", Formula1: "1"},
		{Ranges: r, Type: "decimal"},
		{Ranges: r, Type: "whole", Operator: "equal", Formula1: "1", ErrorStyle: "loud"},
		{Ranges: r, Type: "custom", Formula1: "1", Prompt: strings.Repeat("x", 256)},
		{Ranges: r, Type: "custom", Formula1: "1", ErrorTitle: strings.Repeat("x", 33)},
		{Ranges: r, Type: "custom", Formula1: "1", Prompt: strings.Repeat("\U0001F600", 200)},
		{Ranges: r, Type: "list", List: strings.Split(strings.Repeat("\U0001F600,", 127)+"\U0001F600", ",")},
	} {
		if err := s.AddValidation(v); err == nil {
			t.Errorf("accepted %+v", v)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// Nothing was added: the sheet has no rules.
	wb := openBytes(t, b.Bytes())
	if cfs, _ := wb.Sheets[0].ConditionalFormats(); len(cfs) != 0 {
		t.Errorf("rules written: %+v", cfs)
	}
	if err := s.AddValidation(Validation{Ranges: r, Type: "custom", Formula1: "1"}); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

// Hostile input: rule, validation and sqref counts are capped.
func TestRulesCapped(t *testing.T) {
	var tail strings.Builder
	tail.WriteString(`<conditionalFormatting sqref="` + strings.Repeat("A1 ", maxRules+10) + `">`)
	for i := 0; i < maxRules+10; i++ {
		tail.WriteString(`<cfRule type="expression" priority="1"><formula>1</formula></cfRule>`)
	}
	tail.WriteString(`</conditionalFormatting><dataValidations>`)
	for i := 0; i < maxRules+10; i++ {
		tail.WriteString(`<dataValidation type="whole" sqref="A1"><formula1>1</formula1></dataValidation>`)
	}
	tail.WriteString(`</dataValidations>`)
	wb := openBytes(t, excelFiles(t, tail.String(), "", "", nil))
	cfs, err := wb.Sheets[0].ConditionalFormats()
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("conditional formats: %v, want ErrTooLarge", err)
	}
	if len(cfs) != 1 || len(cfs[0].Rules) != maxRules || len(cfs[0].Ranges) != maxRules {
		t.Errorf("%d cfs, %d rules, %d ranges", len(cfs), len(cfs[0].Rules), len(cfs[0].Ranges))
	}
	vals, err := wb.Sheets[0].Validations()
	if len(vals) != maxRules || !errors.Is(err, ErrTooLarge) {
		t.Errorf("%d validations, %v, want ErrTooLarge", len(vals), err)
	}
}

// A sheet at the limits has no error, and going over one kind's limit
// leaves the other kind whole.
func TestRuleLimitsExact(t *testing.T) {
	const rule = `<cfRule type="expression" priority="1"><formula>1</formula></cfRule>`
	const val = `<dataValidation type="whole" sqref="A1"><formula1>1</formula1></dataValidation>`
	for _, tt := range []struct {
		name         string
		rules, vals  int
		cfBad, vlBad bool
	}{
		{"at the limits", maxRules, maxRules, false, false},
		{"rules over", maxRules + 1, 2, true, false},
		{"validations over", 2, maxRules + 1, false, true},
	} {
		tail := strings.Repeat(`<conditionalFormatting sqref="A1">`+rule+`</conditionalFormatting>`, tt.rules) +
			`<dataValidations>` + strings.Repeat(val, tt.vals) + `</dataValidations>`
		s := openBytes(t, excelFiles(t, tail, "", "", nil)).Sheets[0]
		cfs, err := s.ConditionalFormats()
		if errors.Is(err, ErrTooLarge) != tt.cfBad || err != nil != tt.cfBad || len(cfs) != min(tt.rules, maxRules) {
			t.Errorf("%s: %d formats, %v", tt.name, len(cfs), err)
		}
		vals, err := s.Validations()
		if errors.Is(err, ErrTooLarge) != tt.vlBad || err != nil != tt.vlBad || len(vals) != min(tt.vals, maxRules) {
			t.Errorf("%s: %d validations, %v", tt.name, len(vals), err)
		}
	}
}

// A workbook without rules writes the same styles and sheet as before.
func TestWriteNoRulesUnchanged(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("S")
	s.WriteRow("a", 1)
	w.Close()
	z, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	for _, f := range z.File {
		rc, _ := f.Open()
		var x bytes.Buffer
		x.ReadFrom(rc)
		rc.Close()
		if strings.Contains(x.String(), "dxfs") || strings.Contains(x.String(), "dataValidations") || strings.Contains(x.String(), "conditionalFormatting") {
			t.Errorf("%s: %s", f.Name, x.String())
		}
	}
}

func FuzzSheetTail(f *testing.F) {
	f.Add(excelTail, excelStyles)
	f.Add(`<dataValidations><dataValidation type="list"><formula1>"a""b,c"</formula1></dataValidation></dataValidations>`, "")
	f.Fuzz(func(t *testing.T, tail, styles string) {
		data := excelFiles(t, tail, styles, "", nil)
		wb, err := Open(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			return
		}
		cfs, _ := wb.Sheets[0].ConditionalFormats()
		vals, _ := wb.Sheets[0].Validations()
		if len(cfs) > maxRules || len(vals) > maxRules {
			t.Fatal("caps")
		}
	})
}

// The ranges of all of a sheet's rules are budgeted together.
func TestSqrefBudget(t *testing.T) {
	var tail strings.Builder
	cell := strings.Repeat("B2 ", maxRules)
	for i := 0; i < 20; i++ {
		tail.WriteString(`<conditionalFormatting sqref="` + cell + `"><cfRule type="expression" priority="1"><formula>1</formula></cfRule></conditionalFormatting>`)
	}
	wb := openBytes(t, excelFiles(t, tail.String(), "", "", nil))
	cfs, err := wb.Sheets[0].ConditionalFormats()
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
	n := 0
	for _, cf := range cfs {
		n += len(cf.Ranges)
	}
	if n != maxSheetRanges {
		t.Errorf("%d ranges kept", n)
	}
}

// A dxf fill in fgColor (as some writers put it) is read when bgColor has
// no RGB colour.
func TestDxfFillForeground(t *testing.T) {
	styles := `<dxfs count="1"><dxf><fill><patternFill patternType="solid"><fgColor rgb="FFFFC7CE"/><bgColor indexed="64"/></patternFill></fill></dxf></dxfs>`
	wb := openBytes(t, excelFiles(t, `<conditionalFormatting sqref="A1"><cfRule type="expression" dxfId="0" priority="1"><formula>1</formula></cfRule></conditionalFormatting>`, styles, "", nil))
	cfs, _ := wb.Sheets[0].ConditionalFormats()
	if st := cfs[0].Rules[0].Style; st == nil || st.Fill != rgb(0xFF, 0xC7, 0xCE) {
		t.Errorf("style %+v", st)
	}
}

// Formats dropped for having no rules use none of the range budget.
func TestSqrefBudgetDroppedFormats(t *testing.T) {
	var tail strings.Builder
	cell := strings.Repeat("B2 ", maxRules)
	for i := 0; i < 20; i++ {
		tail.WriteString(`<conditionalFormatting sqref="` + cell + `"/>`)
	}
	tail.WriteString(`<conditionalFormatting sqref="C3"><cfRule type="expression" priority="1"><formula>1</formula></cfRule></conditionalFormatting>`)
	wb := openBytes(t, excelFiles(t, tail.String(), "", "", nil))
	cfs, err := wb.Sheets[0].ConditionalFormats()
	if err != nil || len(cfs) != 1 || len(cfs[0].Ranges) != 1 {
		t.Errorf("%+v", cfs)
	}
}

func TestDxfFillSolidPattern(t *testing.T) {
	styles := `<dxfs count="1"><dxf><fill><patternFill patternType="solid"><fgColor rgb="FFFF0000"/><bgColor rgb="FF00FF00"/></patternFill></fill></dxf></dxfs>`
	wb := openBytes(t, excelFiles(t, `<conditionalFormatting sqref="A1"><cfRule type="expression" dxfId="0" priority="1"><formula>1</formula></cfRule></conditionalFormatting>`, styles, "", nil))
	cfs, _ := wb.Sheets[0].ConditionalFormats()
	if st := cfs[0].Rules[0].Style; st == nil || st.Fill != rgb(255, 0, 0) {
		t.Errorf("style %+v", st)
	}
}

// Rules of formats dropped for having no ranges do not count to the cap.
func TestRuleCapDroppedFormats(t *testing.T) {
	var tail strings.Builder
	rule := `<cfRule type="expression" priority="1"><formula>1</formula></cfRule>`
	tail.WriteString(`<conditionalFormatting sqref="!!">` + strings.Repeat(rule, maxRules) + `</conditionalFormatting>`)
	tail.WriteString(`<conditionalFormatting sqref="C3">` + rule + `</conditionalFormatting>`)
	wb := openBytes(t, excelFiles(t, tail.String(), "", "", nil))
	cfs, err := wb.Sheets[0].ConditionalFormats()
	if err != nil || len(cfs) != 1 || len(cfs[0].Rules) != 1 {
		t.Errorf("got %d formats", len(cfs))
	}
}

// Lists past maxInlineList, or past the sheet's item budget, stay in
// Formula1 only.
func TestValidationListBounds(t *testing.T) {
	long := `"` + strings.Repeat(",", maxInlineList) + `"`
	tail := `<dataValidations count="2"><dataValidation type="list" sqref="A1"><formula1>` + long + `</formula1></dataValidation>` +
		`<dataValidation type="list" sqref="A2"><formula1>"a,b"</formula1></dataValidation></dataValidations>`
	vals, err := openBytes(t, excelFiles(t, tail, "", "", nil)).Sheets[0].Validations()
	if err != nil || len(vals) != 2 {
		t.Fatalf("%d validations, %v", len(vals), err)
	}
	if vals[0].List != nil || vals[0].Formula1 != long || len(vals[1].List) != 2 {
		t.Errorf("lists %d %d", len(vals[0].List), len(vals[1].List))
	}
	// The item budget: 300 lists of 4k items each make at most
	// maxListItems items.
	var b strings.Builder
	item := `<dataValidation type="list" sqref="A1"><formula1>"` + strings.Repeat("x,", 4000) + `x"</formula1></dataValidation>`
	b.WriteString(`<dataValidations>`)
	for range 300 {
		b.WriteString(item)
	}
	b.WriteString(`</dataValidations>`)
	vals, err = openBytes(t, excelFiles(t, b.String(), "", "", nil)).Sheets[0].Validations()
	total := 0
	for _, v := range vals {
		total += len(v.List)
	}
	if err != nil || len(vals) != 300 || total > maxListItems || total < maxListItems-4001 || vals[299].List != nil {
		t.Errorf("%d validations, %d items, %v", len(vals), total, err)
	}
}

// Excel writes a list with a comma in an item as x12ac:list, beside a
// formula1 for programs that do not know it.
func TestValidationX12acList(t *testing.T) {
	const open = `<dataValidations><dataValidation type="list" sqref="A1"><mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:x12ac="http://schemas.microsoft.com/office/spreadsheetml/2011/1/ac"><mc:Choice Requires="x12ac"><x12ac:list>`
	for _, tt := range []struct {
		list, fallback, formula string
		want                    []string
	}{
		{`1,"2,3",4,"5""6,"`, `<mc:Fallback><formula1>"1,2,3,4,5""6,"</formula1></mc:Fallback>`, `"1,2,3,4,5""6,"`, []string{"1", "2,3", "4", `5"6,`}},
		{`"a,b",_x005F_x0041_`, ``, `"a,b,_x0041_"`, []string{"a,b", "_x0041_"}},
	} {
		tail := open + tt.list + `</x12ac:list></mc:Choice>` + tt.fallback + `</mc:AlternateContent></dataValidation>` +
			`<dataValidation type="whole" sqref="B1"><formula1>1</formula1></dataValidation></dataValidations>`
		vals, err := openBytes(t, excelFiles(t, tail, "", "", nil)).Sheets[0].Validations()
		if err != nil || len(vals) != 2 {
			t.Fatalf("%q: %+v, %v", tt.list, vals, err)
		}
		if v := vals[0]; !slices.Equal(v.List, tt.want) || v.Formula1 != tt.formula {
			t.Errorf("%q: list %q, formula %q", tt.list, v.List, v.Formula1)
		}
		if v := vals[1]; v.Formula1 != "1" || v.List != nil {
			t.Errorf("%q: validation after it %+v", tt.list, v)
		}
	}
}

// A validation whose messages are off stays off when copied: with
// showErrorMessage off Excel takes any value.
func TestValidationMessagesOff(t *testing.T) {
	val := func(attrs string) string {
		return `<dataValidation type="whole" sqref="A1"` + attrs + `><formula1>1</formula1><formula2>2</formula2></dataValidation>`
	}
	tail := `<dataValidations>` + val(``) + val(` showInputMessage="1" showErrorMessage="1"`) +
		val(` showInputMessage="true" showErrorMessage="0"`) + val(` showInputMessage="false" showErrorMessage="true"`) + `</dataValidations>`
	vals, err := openBytes(t, excelFiles(t, tail, "", "", nil)).Sheets[0].Validations()
	if err != nil || len(vals) != 4 {
		t.Fatalf("%+v, %v", vals, err)
	}
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, err := w.NewSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vals {
		if err := s.AddValidation(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	copied, err := openBytes(t, b.Bytes()).Sheets[0].Validations()
	if err != nil || len(copied) != 4 {
		t.Fatalf("%+v, %v", copied, err)
	}
	// The error message and the input message off, per validation.
	for i, want := range [][2]bool{{true, true}, {false, false}, {true, false}, {false, true}} {
		for _, v := range []Validation{vals[i], copied[i]} {
			if got := [2]bool{v.NoErrorMessage, v.NoInputMessage}; got != want {
				t.Errorf("validation %d: off %v, want %v", i, got, want)
			}
		}
	}
}

func TestAddValidationQuotedListLimit(t *testing.T) {
	s, err := NewWriter(io.Discard, nil).NewSheet("s")
	if err != nil {
		t.Fatal(err)
	}
	v := Validation{Ranges: []Range{{FromCol: 0, FromRow: 0, ToCol: 0, ToRow: 0}}, Type: "list",
		Formula1: `"` + strings.Repeat("a", 256) + `"`}
	if err := s.AddValidation(v); err == nil {
		t.Error("a list of 256 characters written out was accepted")
	}
}
