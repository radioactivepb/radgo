package xlsx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image/color"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// RuleType is the kind of a conditional formatting rule.
//
// Experimental: new in 0.3.
type RuleType string

// Rule types Write supports. Read also returns the others Excel has
// ("top10", "aboveAverage", "duplicateValues", "containsText",
// "iconSet", ...) with their formulas and style.
//
// Experimental: new in 0.3.
const (
	RuleCellIs     RuleType = "cellIs"     // compare the cell with Formulas, by Operator
	RuleExpression RuleType = "expression" // Formulas[0] is true for the cell
	RuleColorScale RuleType = "colorScale" // colours from Scale
	RuleDataBar    RuleType = "dataBar"    // a bar from Bar
)

// ConditionalFormat gives cells a look that depends on their values.
//
// Experimental: new in 0.3.
type ConditionalFormat struct {
	// Ranges are the cells the rules apply to.
	Ranges []Range
	// Rules are applied in priority order.
	Rules []Rule
}

// Operator is a comparison in a Rule or a Validation: "between",
// "notBetween", "equal", "notEqual", "greaterThan", "lessThan",
// "greaterThanOrEqual" or "lessThanOrEqual". Other rule types may use
// values of their own ("containsText", ...).
//
// Experimental: new in 0.4.
type Operator string

// ThresholdType says what a Threshold's Value is: "min", "max", "num",
// "percent", "percentile" or "formula".
//
// Experimental: new in 0.4.
type ThresholdType string

// ValidationType is what a Validation allows: "list", "whole",
// "decimal", "date", "time", "textLength" or "custom" ("" when reading
// means any value, used for an input prompt alone).
//
// Experimental: new in 0.4.
type ValidationType string

// ErrorStyle says what happens when a validated value is refused: "" or
// "stop" (the value is refused), "warning" or "information" (the user
// may keep the value).
//
// Experimental: new in 0.4.
type ErrorStyle string

// Rule is one conditional formatting rule.
//
// Experimental: new in 0.3.
type Rule struct {
	Type RuleType
	// Operator compares for RuleCellIs. Other rule types may use it too.
	Operator Operator
	// Formulas are the rule's formulas, without "=", as Excel stores
	// them: references are relative to the top-left cell of the first
	// range.
	Formulas []string
	// Style is the look applied when the rule holds (a differential
	// format): Bold, Italic, Underline, Strike, Color, Fill, Border and
	// NumFormat are used; Read fills colours given as RGB only.
	Style *Style
	// StopIfTrue stops rules of lower priority when this one holds.
	StopIfTrue bool
	// Priority orders rules across the sheet, 1 first. Read fills it;
	// Write numbers rules in the order they are added and ignores it.
	Priority int
	// Scale has the 2 or 3 stops of a RuleColorScale.
	Scale []ColorStop
	// Bar describes a RuleDataBar.
	Bar *DataBar
}

// Threshold is a point of a colour scale or data bar, with Value the
// number or formula for every Type but "min" and "max".
//
// Experimental: new in 0.3.
type Threshold struct {
	Type  ThresholdType
	Value string
}

// ColorStop is a colour of a colour scale at a threshold.
//
// Experimental: new in 0.3.
type ColorStop struct {
	At    Threshold
	Color color.Color
}

// DataBar draws a bar in each cell, from Min to Max.
//
// Experimental: new in 0.3.
type DataBar struct {
	Min, Max Threshold
	Color    color.Color
	// HideValue shows the bar without the cell's value.
	HideValue bool
}

// Validation limits what can be typed into cells.
//
// Experimental: new in 0.3.
type Validation struct {
	// Ranges are the cells validated.
	Ranges []Range
	// Type is what is allowed.
	Type ValidationType
	// Operator compares with Formula1 and Formula2; "" means "between".
	Operator Operator
	// Formula1 and Formula2 are the limits, without "=": numbers, dates
	// as serial numbers, references ("Lists!$A$1:$A$3" for a list), or
	// for "custom" a formula that must be true.
	Formula1, Formula2 string
	// List is an inline list of choices. Read fills it when Formula1 is
	// a quoted list of up to 8 KiB (longer ones, and all past 1,048,576
	// items in a sheet, are in Formula1 only); when writing, a non-empty
	// List is used instead of Formula1 and must fit in 255 characters,
	// without commas or quotes in its items, as Excel requires.
	List []string
	// AllowBlank accepts empty cells; NoDropdown hides a list's
	// drop-down arrow.
	AllowBlank, NoDropdown bool
	// PromptTitle and Prompt are shown when a cell is selected;
	// ErrorTitle and Error when a value is refused.
	PromptTitle, Prompt, ErrorTitle, Error string
	// ErrorStyle is how a refused value is treated; "" means "stop".
	ErrorStyle ErrorStyle
}

// maxRules bounds the conditional formatting rules, validations and
// ranges in one sqref that a sheet may have; more are ErrTooLarge when
// reading and refused when writing. maxSheetRanges bounds the ranges
// read from all of a sheet's rules and validations together.
const (
	maxRules       = 1 << 16
	maxSheetRanges = 1 << 20
)

// tailCache holds the tails read so far, by sheet, and the workbook's
// differential formats, read once.
type tailCache struct {
	mu      sync.Mutex
	m       map[*Sheet]*tail
	dxfOnce sync.Once
	dxfs    []*Style
}

// tail is a sheet's conditional formats and validations, read once.
type tail struct {
	once sync.Once
	cfs  []ConditionalFormat
	vals []Validation
	// cfErr and valErr go with cfs and vals: a limit one of them went
	// over does not concern the other.
	cfErr, valErr error
}

// ConditionalFormats returns the sheet's conditional formatting, in file
// order. The first call of ConditionalFormats or Validations reads the
// sheet part once (skipping its cells) and keeps both; the slices are
// shared with later calls and must not be modified. A sheet with more than
// 65,536 rules, 65,536 ranges in one format, or 1,048,576 ranges in all
// its formats and validations gives an error wrapping ErrTooLarge. On any
// error, the formats read before it are returned with it.
//
// Experimental: new in 0.3.
func (s *Sheet) ConditionalFormats() ([]ConditionalFormat, error) {
	t := s.readTail()
	return t.cfs, t.cfErr
}

// Validations returns the sheet's data validations, including those
// Excel keeps in its extension list (lists from other sheets). It has
// the limits of ConditionalFormats, with 65,536 validations; on any error,
// the validations read before it are returned with it.
//
// Experimental: new in 0.3.
func (s *Sheet) Validations() ([]Validation, error) {
	t := s.readTail()
	return t.vals, t.valErr
}

func (s *Sheet) readTail() *tail {
	c := s.wb.tails
	c.mu.Lock()
	if c.m == nil {
		c.m = map[*Sheet]*tail{}
	}
	t := c.m[s]
	if t == nil {
		t = &tail{}
		c.m[s] = t
	}
	c.mu.Unlock()
	t.once.Do(func() { s.scanTail(t) })
	return t
}

// scanTail reads the conditional formats and validations of the sheet
// part into t, skipping sheetData without building cells. Reading of one
// kind stops at the first limit it goes over.
func (s *Sheet) scanTail(t *tail) {
	// fail ends the scan with an error that concerns both kinds.
	fail := func(err error) {
		err = partErr(s.Name, err)
		if t.cfErr == nil {
			t.cfErr = err
		}
		if t.valErr == nil {
			t.valErr = err
		}
	}
	rc, err := s.wb.pkg.Open(s.part)
	if err != nil {
		fail(err)
		return
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	rules := 0
	budget := maxSheetRanges
	items := maxListItems
	dxf := func(id int) *Style {
		c := s.wb.tails
		c.dxfOnce.Do(func() { c.dxfs = s.wb.readDxfs() })
		if dxfs := c.dxfs; id >= 0 && id < len(dxfs) {
			if st := dxfs[id]; st != nil {
				c := *st
				return &c
			}
		}
		return nil
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			fail(err)
			return
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "sheetData":
			err = d.Skip()
		case "conditionalFormatting":
			if t.cfErr != nil || strings.Contains(se.Name.Space, "schemas.microsoft.com") {
				// x14 conditional formats (icon sets and data bar
				// extensions) are not read.
				err = d.Skip()
				break
			}
			var cf ConditionalFormat
			var more bool // rules past the limit
			if cf, more, err = readCF(d, &rules, dxf); err != nil {
				break
			}
			if len(cf.Rules) == 0 && !more {
				break
			}
			// Ranges are taken from the budget only for a format with
			// rules.
			var cut bool
			cf.Ranges, cut = parseSqref(attr(se, "sqref"), &budget)
			switch {
			case cut:
				t.cfErr = fmt.Errorf("%w: conditional formats with too many ranges", ErrTooLarge)
			case more && len(cf.Ranges) > 0:
				t.cfErr = fmt.Errorf("%w: more than %d conditional formatting rules", ErrTooLarge, maxRules)
			}
			if len(cf.Ranges) > 0 && len(cf.Rules) > 0 {
				t.cfs = append(t.cfs, cf)
			} else {
				// A dropped format gives its rules back to the cap.
				rules -= len(cf.Rules)
			}
		case "dataValidation":
			if t.valErr != nil {
				err = d.Skip()
				break
			}
			var v Validation
			var cut bool
			if v, cut, err = readValidation(d, se, &budget, &items); err != nil {
				break
			}
			switch {
			case cut:
				t.valErr = fmt.Errorf("%w: validations with too many ranges", ErrTooLarge)
			case len(v.Ranges) > 0 && len(t.vals) >= maxRules:
				t.valErr = fmt.Errorf("%w: more than %d validations", ErrTooLarge, maxRules)
			}
			if len(v.Ranges) > 0 && len(t.vals) < maxRules {
				t.vals = append(t.vals, v)
			}
		}
		if err != nil {
			fail(err)
			return
		}
	}
}

// parseSqref parses a space-separated list of ranges, keeping at most
// maxRules and taking them from the sheet's budget; cut reports that one
// more did not fit.
func parseSqref(s string, budget *int) (out []Range, cut bool) {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		if s == "" {
			return out, false
		}
		end := strings.IndexAny(s, " \t\r\n")
		if end < 0 {
			end = len(s)
		}
		if r, err := ParseRange(s[:end]); err == nil {
			if len(out) >= maxRules || *budget <= 0 {
				return out, true
			}
			out = append(out, r)
			*budget--
		}
		s = s[end:]
	}
}

type xCfvo struct {
	Type string `xml:"type,attr"`
	Val  string `xml:"val,attr"`
}

type xColor struct {
	RGB string `xml:"rgb,attr"`
}

type xRule struct {
	Type       string   `xml:"type,attr"`
	DxfID      string   `xml:"dxfId,attr"`
	Priority   string   `xml:"priority,attr"`
	StopIfTrue string   `xml:"stopIfTrue,attr"`
	Operator   string   `xml:"operator,attr"`
	Formulas   []string `xml:"formula"`
	ColorScale *struct {
		Cfvo  []xCfvo  `xml:"cfvo"`
		Color []xColor `xml:"color"`
	} `xml:"colorScale"`
	DataBar *struct {
		ShowValue string   `xml:"showValue,attr"`
		Cfvo      []xCfvo  `xml:"cfvo"`
		Color     []xColor `xml:"color"`
	} `xml:"dataBar"`
}

// readCF reads a conditionalFormatting element rule by rule, keeping at
// most maxRules rules for the sheet (rules counts them); more reports
// that there were others.
func readCF(d *xml.Decoder, rules *int, dxf func(int) *Style) (cf ConditionalFormat, more bool, err error) {
	for {
		tok, err := d.Token()
		if err != nil {
			return cf, more, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return cf, more, nil
		case xml.StartElement:
			if t.Name.Local != "cfRule" || *rules >= maxRules {
				more = more || t.Name.Local == "cfRule"
				if err := d.Skip(); err != nil {
					return cf, more, err
				}
				continue
			}
			var x xRule
			if err := d.DecodeElement(&x, &t); err != nil {
				return cf, more, err
			}
			*rules++
			cf.Rules = append(cf.Rules, x.rule(dxf))
		}
	}
}

func (x *xRule) rule(dxf func(int) *Style) Rule {
	r := Rule{Type: RuleType(x.Type), Operator: Operator(x.Operator), StopIfTrue: xmlBool(x.StopIfTrue)}
	r.Priority, _ = strconv.Atoi(x.Priority)
	// Formulas are bounded by the sheet part's size (MaxPartSize).
	for i, f := range x.Formulas {
		if i >= 3 {
			break
		}
		r.Formulas = append(r.Formulas, f)
	}
	if id, err := strconv.Atoi(x.DxfID); err == nil {
		r.Style = dxf(id)
	}
	if cs := x.ColorScale; cs != nil {
		for i := 0; i < len(cs.Cfvo) && i < len(cs.Color) && i < 3; i++ {
			r.Scale = append(r.Scale, ColorStop{At: Threshold{ThresholdType(cs.Cfvo[i].Type), cs.Cfvo[i].Val}, Color: parseRGB(cs.Color[i].RGB)})
		}
	}
	if db := x.DataBar; db != nil {
		b := &DataBar{HideValue: db.ShowValue != "" && !xmlBool(db.ShowValue)}
		if len(db.Cfvo) > 0 {
			b.Min = Threshold{ThresholdType(db.Cfvo[0].Type), db.Cfvo[0].Val}
		}
		if len(db.Cfvo) > 1 {
			b.Max = Threshold{ThresholdType(db.Cfvo[1].Type), db.Cfvo[1].Val}
		}
		if len(db.Color) > 0 {
			b.Color = parseRGB(db.Color[0].RGB)
		}
		r.Bar = b
	}
	return r
}

// parseRGB reads an ARGB or RGB hex colour; anything else is nil.
func parseRGB(s string) color.Color {
	if len(s) == 6 {
		s = "FF" + s
	}
	if len(s) != 8 {
		return nil
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return nil
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: uint8(v >> 24)}
}

// readValidation reads a dataValidation element, of the main namespace
// or Excel's x14 extension (formulas in xm:f, ranges in xm:sqref). cut
// reports ranges past the limits.
func readValidation(d *xml.Decoder, se xml.StartElement, budget, items *int) (v Validation, cut bool, err error) {
	v = Validation{
		Type: ValidationType(attr(se, "type")), Operator: Operator(attr(se, "operator")),
		AllowBlank: xmlBool(attr(se, "allowBlank")), NoDropdown: xmlBool(attr(se, "showDropDown")),
		PromptTitle: attr(se, "promptTitle"), Prompt: attr(se, "prompt"),
		ErrorTitle: attr(se, "errorTitle"), Error: attr(se, "error"),
		ErrorStyle: ErrorStyle(attr(se, "errorStyle")),
	}
	v.Ranges, cut = parseSqref(attr(se, "sqref"), budget)
	if v.Type == "none" {
		v.Type = ""
	}
	if v.Operator == "between" {
		v.Operator = ""
	}
	if v.ErrorStyle == "stop" {
		v.ErrorStyle = ""
	}
	// Collect the text of formula1, formula2 and sqref children; their
	// own children (xm:f) hold it in the x14 form.
	var cur *string
	var text bytes.Buffer
	var sqref string
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			return v, cut, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				text.Reset()
				switch t.Name.Local {
				case "formula1":
					cur = &v.Formula1
				case "formula2":
					cur = &v.Formula2
				case "sqref":
					cur = &sqref
				default:
					cur = nil
				}
			}
		case xml.CharData:
			if cur != nil && text.Len() < maxFormulaBytes {
				text.Write(t)
			}
		case xml.EndElement:
			if depth == 0 {
				if sqref != "" && len(v.Ranges) == 0 {
					v.Ranges, cut = parseSqref(sqref, budget)
				}
				// Lists are split within a sheet-wide item budget: a list
				// of commas would otherwise make a string per input byte.
				if n := strings.Count(v.Formula1, ",") + 1; n <= *items && len(v.Formula1) <= maxInlineList {
					if v.List = inlineList(v.Type, v.Formula1); v.List != nil {
						*items -= n
					}
				}
				return v, cut, nil
			}
			if depth == 1 && cur != nil {
				*cur = strings.TrimSpace(text.String())
				cur = nil
			}
			depth--
		}
	}
}

// inlineList returns the items of a list validation's quoted Formula1.
// maxInlineList is the longest inline list formula split into List
// (Excel allows 255 characters); longer ones stay in Formula1 only.
const maxInlineList = 8 << 10

// maxListItems is the list items Validations makes for one sheet.
const maxListItems = 1 << 20

func inlineList(typ ValidationType, f string) []string {
	if typ != "list" || len(f) < 2 || f[0] != '"' || f[len(f)-1] != '"' {
		return nil
	}
	return strings.Split(strings.ReplaceAll(f[1:len(f)-1], `""`, `"`), ",")
}

// xDxf is a differential format as the styles part holds it.
type xDxf struct {
	Font *struct {
		B      *xVal   `xml:"b"`
		I      *xVal   `xml:"i"`
		U      *xVal   `xml:"u"`
		Strike *xVal   `xml:"strike"`
		Color  *xColor `xml:"color"`
	} `xml:"font"`
	NumFmt *struct {
		ID   int    `xml:"numFmtId,attr"`
		Code string `xml:"formatCode,attr"`
	} `xml:"numFmt"`
	Fill *struct {
		Pattern struct {
			Type string  `xml:"patternType,attr"`
			Fg   *xColor `xml:"fgColor"`
			Bg   *xColor `xml:"bgColor"`
		} `xml:"patternFill"`
	} `xml:"fill"`
	Border *struct {
		Left   *xSide `xml:"left"`
		Top    *xSide `xml:"top"`
		Right  *xSide `xml:"right"`
		Bottom *xSide `xml:"bottom"`
	} `xml:"border"`
}

type xSide struct {
	Color *xColor `xml:"color"`
}

// readDxfs returns the differential formats of the styles part, as
// Styles, reading at most maxRules of them one at a time.
func (wb *Workbook) readDxfs() []*Style {
	if wb.stylesPart == "" {
		return nil
	}
	rc, err := wb.pkg.Open(wb.stylesPart)
	if err != nil {
		return nil
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var out []*Style
	inDxfs := false
	for len(out) < maxRules {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch {
			case t.Name.Local == "dxfs":
				inDxfs = true
			case inDxfs && t.Name.Local == "dxf":
				var x xDxf
				if d.DecodeElement(&x, &t) != nil {
					return out
				}
				out = append(out, x.style())
			case t.Name.Local != "styleSheet":
				if d.Skip() != nil {
					return out
				}
			}
		case xml.EndElement:
			if t.Name.Local == "dxfs" {
				return out
			}
		}
	}
	return out
}

func (x *xDxf) style() *Style {
	st := &Style{}
	if f := x.Font; f != nil {
		st.Bold, st.Italic, st.Strike = f.B.on(), f.I.on(), f.Strike.on()
		st.Underline = f.U != nil && f.U.Val != "none"
		if f.Color != nil {
			st.Color = parseRGB(f.Color.RGB)
		}
	}
	if n := x.NumFmt; n != nil && len(n.Code) <= maxFormatCode {
		st.NumFormat = n.Code
		if st.NumFormat == "" {
			st.NumFormat = builtinFormats[n.ID]
		}
	}
	if f := x.Fill; f != nil {
		// In a differential format without a pattern type the fill's
		// colour is bgColor (as Excel writes it); with "solid" Excel
		// paints fgColor. Either falls back to the other.
		first, second := f.Pattern.Bg, f.Pattern.Fg
		if f.Pattern.Type == "solid" {
			first, second = second, first
		}
		for _, c := range []*xColor{first, second} {
			if c != nil && st.Fill == nil {
				st.Fill = parseRGB(c.RGB)
			}
		}
	}
	if bd := x.Border; bd != nil {
		for _, side := range []*xSide{bd.Left, bd.Top, bd.Right, bd.Bottom} {
			if side != nil && side.Color != nil && st.Border == nil {
				st.Border = parseRGB(side.Color.RGB)
			}
		}
	}
	return st
}

type xVal struct {
	Val string `xml:"val,attr"`
}

func (v *xVal) on() bool {
	return v != nil && v.Val != "0" && v.Val != "false"
}

// Writing.

// ErrTooManyRules is returned when a sheet would have more than 65,536
// conditional formatting rules, validations or ranges in one of them. It
// wraps ErrTooLarge.
//
// Experimental: new in 0.3.
var ErrTooManyRules = errs.Kind("xlsx: too many rules", ErrTooLarge)

var cellIsOps = map[Operator]bool{
	"between": true, "notBetween": true, "equal": true, "notEqual": true, "greaterThan": true,
	"lessThan": true, "greaterThanOrEqual": true, "lessThanOrEqual": true,
}

var thresholdTypes = map[ThresholdType]bool{"min": true, "max": true, "num": true, "percent": true, "percentile": true, "formula": true}

// AddConditionalFormat adds conditional formatting to the sheet. Rules
// get priorities in the order they are added to the sheet. It reports
// an error for a rule Write does not support or that is incomplete.
//
// Experimental: new in 0.3.
func (s *SheetWriter) AddConditionalFormat(cf ConditionalFormat) error {
	if s.w.closed {
		return ErrClosed
	}
	if len(cf.Ranges) == 0 || len(cf.Rules) == 0 {
		return errors.New("xlsx: conditional format needs ranges and rules")
	}
	if len(cf.Ranges) > maxRules || s.nRules+len(cf.Rules) > maxRules {
		return ErrTooManyRules
	}
	for _, r := range cf.Ranges {
		if err := checkRange(r); err != nil {
			return err
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<conditionalFormatting sqref="%s">`, sqref(cf.Ranges))
	for _, r := range cf.Rules {
		s.nRules++
		if err := s.writeRule(&b, r, s.nRules); err != nil {
			s.nRules -= 1
			return err
		}
	}
	b.WriteString("</conditionalFormatting>")
	s.cfXML = append(s.cfXML, b.String())
	return nil
}

func checkRange(r Range) error {
	if r.FromCol < 0 || r.FromRow < 0 || r.ToCol >= MaxCols || r.ToRow >= MaxRows || r.FromCol > r.ToCol || r.FromRow > r.ToRow {
		return fmt.Errorf("xlsx: invalid range %v", r)
	}
	return nil
}

func sqref(rs []Range) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = r.String()
	}
	return strings.Join(parts, " ")
}

func formulaText(f string) string { return strings.TrimPrefix(strings.TrimSpace(f), "=") }

func (s *SheetWriter) writeRule(b *strings.Builder, r Rule, prio int) error {
	attrs := fmt.Sprintf(` type="%s"`, r.Type)
	var body strings.Builder
	switch r.Type {
	case RuleCellIs:
		if !cellIsOps[r.Operator] {
			return fmt.Errorf("xlsx: cellIs rule with operator %q", r.Operator)
		}
		n := 1
		if r.Operator == "between" || r.Operator == "notBetween" {
			n = 2
		}
		if len(r.Formulas) < n {
			return fmt.Errorf("xlsx: cellIs %s rule needs %d formulas", r.Operator, n)
		}
		for _, f := range r.Formulas[:n] {
			if formulaText(f) == "" {
				return errors.New("xlsx: cellIs rule with an empty formula")
			}
			body.WriteString("<formula>" + opc.Escape(formulaText(f)) + "</formula>")
		}
		attrs += ` operator="` + string(r.Operator) + `"`
	case RuleExpression:
		if len(r.Formulas) < 1 || formulaText(r.Formulas[0]) == "" {
			return errors.New("xlsx: expression rule needs a formula")
		}
		body.WriteString("<formula>" + opc.Escape(formulaText(r.Formulas[0])) + "</formula>")
	case RuleColorScale:
		if len(r.Scale) < 2 || len(r.Scale) > 3 {
			return errors.New("xlsx: colour scale needs 2 or 3 stops")
		}
		body.WriteString("<colorScale>")
		for _, st := range r.Scale {
			if err := writeCfvo(&body, st.At); err != nil {
				return err
			}
		}
		for _, st := range r.Scale {
			if st.Color == nil {
				return errors.New("xlsx: colour scale stop without a colour")
			}
			fmt.Fprintf(&body, `<color rgb="%s"/>`, argb(st.Color))
		}
		body.WriteString("</colorScale>")
	case RuleDataBar:
		if r.Bar == nil || r.Bar.Color == nil {
			return errors.New("xlsx: data bar rule needs Bar with a colour")
		}
		body.WriteString("<dataBar")
		if r.Bar.HideValue {
			body.WriteString(` showValue="0"`)
		}
		body.WriteString(">")
		min, max := r.Bar.Min, r.Bar.Max
		if min.Type == "" {
			min.Type = "min"
		}
		if max.Type == "" {
			max.Type = "max"
		}
		if err := writeCfvo(&body, min); err != nil {
			return err
		}
		if err := writeCfvo(&body, max); err != nil {
			return err
		}
		fmt.Fprintf(&body, `<color rgb="%s"/></dataBar>`, argb(r.Bar.Color))
	default:
		return fmt.Errorf("xlsx: rule type %q cannot be written", r.Type)
	}
	if r.Style != nil && (r.Type == RuleCellIs || r.Type == RuleExpression) {
		attrs += fmt.Sprintf(` dxfId="%d"`, s.w.styles.dxf(r.Style))
	}
	fmt.Fprintf(b, `<cfRule%s priority="%d"`, attrs, prio)
	if r.StopIfTrue {
		b.WriteString(` stopIfTrue="1"`)
	}
	b.WriteString(">" + body.String() + "</cfRule>")
	return nil
}

func writeCfvo(b *strings.Builder, t Threshold) error {
	if !thresholdTypes[t.Type] {
		return fmt.Errorf("xlsx: threshold type %q", t.Type)
	}
	if t.Type == "min" || t.Type == "max" {
		fmt.Fprintf(b, `<cfvo type="%s"/>`, t.Type)
		return nil
	}
	if t.Value == "" {
		return fmt.Errorf("xlsx: %s threshold needs a value", t.Type)
	}
	fmt.Fprintf(b, `<cfvo type="%s" val="%s"/>`, t.Type, opc.Escape(formulaText(t.Value)))
	return nil
}

var validationTypes = map[ValidationType]bool{"list": true, "whole": true, "decimal": true, "date": true, "time": true, "textLength": true, "custom": true}

// AddValidation adds a data validation to the sheet.
//
// Experimental: new in 0.3.
func (s *SheetWriter) AddValidation(v Validation) error {
	if s.w.closed {
		return ErrClosed
	}
	if len(v.Ranges) == 0 {
		return errors.New("xlsx: validation needs ranges")
	}
	if len(v.Ranges) > maxRules || len(s.valXML) >= maxRules {
		return ErrTooManyRules
	}
	for _, r := range v.Ranges {
		if err := checkRange(r); err != nil {
			return err
		}
	}
	if !validationTypes[v.Type] {
		return fmt.Errorf("xlsx: validation type %q", v.Type)
	}
	op := v.Operator
	if op == "" {
		op = "between"
	}
	if !cellIsOps[op] {
		return fmt.Errorf("xlsx: validation operator %q", v.Operator)
	}
	f1, f2 := formulaText(v.Formula1), formulaText(v.Formula2)
	if v.Type == "list" && len(v.List) > 0 {
		for _, it := range v.List {
			if strings.ContainsAny(it, `,"`) {
				return fmt.Errorf("xlsx: list item %q has a comma or quote", it)
			}
		}
		f1 = `"` + strings.Join(v.List, ",") + `"`
		if utf16Len(f1)-2 > 255 {
			return errors.New("xlsx: inline list longer than 255 characters")
		}
	}
	if f1 == "" {
		return errors.New("xlsx: validation needs Formula1 or List")
	}
	twoFormulas := (op == "between" || op == "notBetween") && v.Type != "list" && v.Type != "custom"
	if twoFormulas && f2 == "" {
		return fmt.Errorf("xlsx: %s validation needs Formula2", op)
	}
	switch v.ErrorStyle {
	case "", "stop", "warning", "information":
	default:
		return fmt.Errorf("xlsx: error style %q", v.ErrorStyle)
	}
	// Excel's limits, in UTF-16 units: longer texts make it repair the
	// file.
	if utf16Len(v.PromptTitle) > 32 || utf16Len(v.ErrorTitle) > 32 {
		return errors.New("xlsx: validation title longer than 32 characters")
	}
	if utf16Len(v.Prompt) > 255 || utf16Len(v.Error) > 255 {
		return errors.New("xlsx: validation message longer than 255 characters")
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<dataValidation type="%s"`, v.Type)
	if v.ErrorStyle != "" && v.ErrorStyle != "stop" {
		fmt.Fprintf(&b, ` errorStyle="%s"`, v.ErrorStyle)
	}
	if op != "between" && v.Type != "list" && v.Type != "custom" {
		fmt.Fprintf(&b, ` operator="%s"`, op)
	}
	if v.AllowBlank {
		b.WriteString(` allowBlank="1"`)
	}
	if v.NoDropdown {
		b.WriteString(` showDropDown="1"`)
	}
	b.WriteString(` showInputMessage="1" showErrorMessage="1"`)
	for _, a := range [][2]string{{"errorTitle", v.ErrorTitle}, {"error", v.Error}, {"promptTitle", v.PromptTitle}, {"prompt", v.Prompt}} {
		if a[1] != "" {
			fmt.Fprintf(&b, ` %s="%s"`, a[0], opc.Escape(a[1]))
		}
	}
	fmt.Fprintf(&b, ` sqref="%s"><formula1>%s</formula1>`, sqref(v.Ranges), opc.Escape(f1))
	if twoFormulas {
		fmt.Fprintf(&b, `<formula2>%s</formula2>`, opc.Escape(f2))
	}
	b.WriteString("</dataValidation>")
	s.valXML = append(s.valXML, b.String())
	return nil
}

// utf16Len returns the length of s in UTF-16 code units, as Excel counts.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// dxf returns the index of a differential format for a rule's style.
func (t *styleTable) dxf(s *Style) int {
	var b strings.Builder
	b.WriteString("<dxf>")
	if s.Bold || s.Italic || s.Underline || s.Strike || s.Color != nil {
		b.WriteString("<font>")
		if s.Bold {
			b.WriteString("<b/>")
		}
		if s.Italic {
			b.WriteString("<i/>")
		}
		if s.Strike {
			b.WriteString("<strike/>")
		}
		if s.Underline {
			b.WriteString("<u/>")
		}
		if s.Color != nil {
			fmt.Fprintf(&b, `<color rgb="%s"/>`, argb(s.Color))
		}
		b.WriteString("</font>")
	}
	if s.NumFormat != "" {
		fmt.Fprintf(&b, `<numFmt numFmtId="%d" formatCode="%s"/>`, t.numFmt(s.NumFormat), opc.Escape(s.NumFormat))
	}
	if s.Fill != nil {
		// As Excel writes it: no pattern type, the colour in bgColor.
		fmt.Fprintf(&b, `<fill><patternFill><bgColor rgb="%s"/></patternFill></fill>`, argb(s.Fill))
	}
	if s.Border != nil {
		c := argb(s.Border)
		side := func(n string) string { return fmt.Sprintf(`<%s style="thin"><color rgb="%s"/></%s>`, n, c, n) }
		b.WriteString("<border>" + side("left") + side("right") + side("top") + side("bottom") + "</border>")
	}
	b.WriteString("</dxf>")
	return intern(&t.dxfs, t.dxfIdx, b.String())
}
