package xlsx

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"image/color"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// RuleType is the kind of a conditional formatting rule.
type RuleType string

// Rule types AddConditionalFormat supports.
const (
	RuleCellIs     RuleType = "cellIs"     // compare the cell with Formulas, by Operator
	RuleExpression RuleType = "expression" // Formulas[0] is true for the cell
	RuleColorScale RuleType = "colorScale" // colours from Scale
	RuleDataBar    RuleType = "dataBar"    // a bar from Bar
)

// The other rule types AddConditionalFormat supports.
const (
	RuleIconSet           RuleType = "iconSet"           // an icon from Icons
	RuleContainsText      RuleType = "containsText"      // the cell has Text in it
	RuleNotContainsText   RuleType = "notContainsText"   // the cell does not have Text in it
	RuleBeginsWith        RuleType = "beginsWith"        // the cell begins with Text
	RuleEndsWith          RuleType = "endsWith"          // the cell ends with Text
	RuleTop10             RuleType = "top10"             // the Rank highest (or lowest) values
	RuleAboveAverage      RuleType = "aboveAverage"      // above (or below) the average
	RuleDuplicateValues   RuleType = "duplicateValues"   // values that occur more than once
	RuleUniqueValues      RuleType = "uniqueValues"      // values that occur once
	RuleContainsBlanks    RuleType = "containsBlanks"    // empty cells, or only spaces
	RuleNotContainsBlanks RuleType = "notContainsBlanks" // cells with something in them
	RuleContainsErrors    RuleType = "containsErrors"    // cells with an error value
	RuleNotContainsErrors RuleType = "notContainsErrors" // cells without one
	RuleTimePeriod        RuleType = "timePeriod"        // dates in Period
)

// TimePeriod is when the dates of a RuleTimePeriod rule are, seen from
// the day the workbook is looked at. Weeks start on Sunday.
type TimePeriod string

// Time periods.
const (
	PeriodToday     TimePeriod = "today"
	PeriodYesterday TimePeriod = "yesterday"
	PeriodTomorrow  TimePeriod = "tomorrow"
	PeriodLast7Days TimePeriod = "last7Days"
	PeriodThisWeek  TimePeriod = "thisWeek"
	PeriodLastWeek  TimePeriod = "lastWeek"
	PeriodNextWeek  TimePeriod = "nextWeek"
	PeriodThisMonth TimePeriod = "thisMonth"
	PeriodLastMonth TimePeriod = "lastMonth"
	PeriodNextMonth TimePeriod = "nextMonth"
)

// IconSetType is Excel's name of the icons of an IconSet: "3Arrows",
// "4Rating", "5Quarters" and so on. The number at the start says how many
// icons it has.
type IconSetType string

// Icon sets AddConditionalFormat supports. Sets added in Excel 2010
// (stars, triangles, boxes) are not among them.
const (
	Icons3Arrows         IconSetType = "3Arrows"         // three arrows
	Icons3ArrowsGray     IconSetType = "3ArrowsGray"     // three grey arrows
	Icons3Flags          IconSetType = "3Flags"          // three flags
	Icons3TrafficLights1 IconSetType = "3TrafficLights1" // three traffic lights
	Icons3TrafficLights2 IconSetType = "3TrafficLights2" // three traffic lights with a rim
	Icons3Signs          IconSetType = "3Signs"          // three signs
	Icons3Symbols        IconSetType = "3Symbols"        // three symbols in circles
	Icons3Symbols2       IconSetType = "3Symbols2"       // three symbols
	Icons4Arrows         IconSetType = "4Arrows"         // four arrows
	Icons4ArrowsGray     IconSetType = "4ArrowsGray"     // four grey arrows
	Icons4RedToBlack     IconSetType = "4RedToBlack"     // four circles, red to black
	Icons4Rating         IconSetType = "4Rating"         // four bar ratings
	Icons4TrafficLights  IconSetType = "4TrafficLights"  // four traffic lights
	Icons5Arrows         IconSetType = "5Arrows"         // five arrows
	Icons5ArrowsGray     IconSetType = "5ArrowsGray"     // five grey arrows
	Icons5Rating         IconSetType = "5Rating"         // five bar ratings
	Icons5Quarters       IconSetType = "5Quarters"       // five quartered circles
)

// IconSet puts an icon in each cell, chosen by the cell's value.
type IconSet struct {
	// Set names the icons; "" means Icons3TrafficLights1.
	// AddConditionalFormat refuses a name that has no constant.
	Set IconSetType
	// Stops are where each icon starts, lowest first, one per icon: a
	// value gets the icon of the last stop it reaches. The first is the
	// lowest icon's and is not compared. nil means equal percent steps.
	Stops []IconStop
	// Reverse shows the icons in the opposite order.
	Reverse bool
	// HideValue shows the icon without the cell's value.
	HideValue bool
}

// IconStop is where one icon of an IconSet starts.
type IconStop struct {
	// At is the value. Types "num", "percent", "percentile" and
	// "formula" are allowed.
	At Threshold
	// Strict takes only values above At; otherwise a value equal to it
	// too.
	Strict bool
}

// ConditionalFormat gives cells a look that depends on their values.
type ConditionalFormat struct {
	// Ranges are the cells the rules apply to.
	Ranges []Range
	// Rules are the rules in file order; Rule.Priority says which wins.
	Rules []Rule
}

// Operator is a comparison in a Rule or a Validation: "between",
// "notBetween", "equal", "notEqual", "greaterThan", "lessThan",
// "greaterThanOrEqual" or "lessThanOrEqual". Other rule types may use
// values of their own ("containsText", ...).
type Operator string

// ThresholdType says what a Threshold's Value is: "min", "max", "num",
// "percent", "percentile" or "formula".
type ThresholdType string

// ValidationType is what a Validation allows: "list", "whole",
// "decimal", "date", "time", "textLength" or "custom" ("" when reading
// means any value, used for an input prompt alone).
type ValidationType string

// ErrorStyle says what happens when a validated value is refused: "" or
// "stop" (the value is refused), "warning" or "information" (the user
// may keep the value).
type ErrorStyle string

// Rule is one conditional formatting rule.
type Rule struct {
	Type RuleType
	// Operator compares for RuleCellIs. Other rule types may use it too.
	Operator Operator
	// Formulas are the rule's formulas, without "=", as Excel stores
	// them: relative references are relative to the top-left cell of the
	// first range. With several ranges, put first one that starts in the
	// top row and leftmost column of them all: some programs
	// (LibreOffice) take that corner whatever the order.
	Formulas []string
	// Style is the look applied when the rule holds (a differential
	// format): Bold, Italic, Underline, Strike, Color, Fill, Border and
	// NumFormat are used. When reading, colours not given as RGB (theme
	// colours) are nil.
	Style *Style
	// StopIfTrue stops rules of lower priority when this one holds.
	StopIfTrue bool
	// Priority orders rules across the sheet, 1 first: of two rules that
	// set the same thing, the one with the lower number wins.
	// ConditionalFormats fills it. When writing, rules with a Priority
	// come first, lowest first, and rules with 0 or less follow; equal
	// ones keep the order they were added in. The file numbers them from 1
	// in that order, so the numbers read back can differ but not the order.
	Priority int
	// Scale has the 2 or 3 stops of a RuleColorScale.
	Scale []ColorStop
	// Bar describes a RuleDataBar.
	Bar *DataBar

	// Icons describes a RuleIconSet.
	Icons *IconSet
	// Text is what a RuleContainsText, RuleNotContainsText,
	// RuleBeginsWith or RuleEndsWith rule looks for, without regard to
	// case, at most 255 characters; in the two contains rules each ?, *
	// and ~ counts twice, as the formula must escape it.
	// AddConditionalFormat builds the rule's formula from Text; when Text
	// is "" (Excel rules that look for another cell's text), Formulas[0]
	// is written as the formula.
	Text string
	// Rank is how many cells a RuleTop10 rule picks, 1 to 1000 (0 means
	// 10); with Percent set it is a percentage of the cells, 1 to 100.
	Rank int
	// Percent makes Rank a percentage of the cells; Bottom picks the
	// lowest values instead of the highest (RuleTop10).
	Percent, Bottom bool
	// Below picks values below the average instead of above it;
	// EqualAverage includes the average itself (RuleAboveAverage).
	Below, EqualAverage bool
	// StdDev, 1 to 3, asks for that many standard deviations from the
	// average (RuleAboveAverage); 0 means the average itself.
	StdDev int
	// Period is when the dates of a RuleTimePeriod rule are.
	Period TimePeriod
}

// Threshold is a point of a colour scale, data bar or icon set, with Value the
// number or formula for every Type but "min" and "max".
type Threshold struct {
	Type  ThresholdType
	Value string
}

// ColorStop is a colour of a colour scale at a threshold.
type ColorStop struct {
	At Threshold
	// Color is nil when read from a file that gives a theme colour;
	// AddConditionalFormat needs one.
	Color color.Color
}

// DataBar draws a bar in each cell, from Min to Max.
type DataBar struct {
	// Min and Max are the values of the shortest and longest bar; a zero
	// Threshold means the lowest and the highest value of the cells.
	Min, Max Threshold
	// Color is nil when read from a file that gives a theme colour;
	// AddConditionalFormat needs one.
	Color color.Color
	// HideValue shows the bar without the cell's value.
	HideValue bool
}

// Validation limits what can be typed into cells.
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
	// List is an inline list of choices. Validations fills it when Formula1 is
	// a quoted list of up to 8 KiB (longer ones, and all past 1,048,576
	// items in a sheet, are in Formula1 only); when writing, a non-empty
	// List is used instead of Formula1 and must fit in 255 characters,
	// without commas or quotes in its items. A file can hold a list with
	// commas in its items beside the formula: Validations gives those items in
	// List, and in Formula1 what Excel gives programs that do not know
	// them, with the items run together. AddValidation refuses such a
	// List.
	List []string
	// AllowBlank accepts empty cells; NoDropdown hides a list's
	// drop-down arrow.
	AllowBlank, NoDropdown bool
	// PromptTitle and Prompt are shown when a cell is selected;
	// ErrorTitle and Error when a value is refused. AddValidation takes
	// titles of at most 32 characters and texts of at most 255.
	PromptTitle, Prompt, ErrorTitle, Error string
	// ErrorStyle is how a refused value is treated; "" means "stop".
	ErrorStyle ErrorStyle
	// NoErrorMessage turns the refusal off: any value can be typed, and
	// no error is shown. NoInputMessage keeps PromptTitle and Prompt
	// from being shown. The texts are kept either way.
	//
	// Experimental: new in 0.7.
	NoErrorMessage, NoInputMessage bool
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
// order. Rules that Excel 2010 and later keep in the sheet's extension
// list (their icon sets, rules that refer to other sheets) are not read.
// The first call of ConditionalFormats or Validations reads the
// sheet part once (skipping its cells) and keeps both; the slices are
// shared with later calls and must not be modified. A sheet with more than
// 65,536 rules, 65,536 ranges in one format, or 1,048,576 ranges in all
// its formats and validations gives an error wrapping ErrTooLarge. On any
// error, the formats read before it are returned with it.
func (s *Sheet) ConditionalFormats() ([]ConditionalFormat, error) {
	t := s.readTail()
	return t.cfs, t.cfErr
}

// Validations returns the sheet's data validations, including those
// Excel keeps in its extension list (lists from other sheets). It has
// the limits of ConditionalFormats, with 65,536 validations; on any error,
// the validations read before it are returned with it.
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
	rc, err := s.wb.pkg.OpenXML(s.part)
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
			// A namespace name is shared by every element in it, so only
			// a short one is searched.
			if t.cfErr != nil || len(se.Name.Space) <= 256 && strings.Contains(se.Name.Space, "schemas.microsoft.com") {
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
	Gte  string `xml:"gte,attr"`
}

type xColor struct {
	RGB string `xml:"rgb,attr"`
}

type xRule struct {
	Type         string `xml:"type,attr"`
	Text         string `xml:"text,attr"`
	Rank         string `xml:"rank,attr"`
	Percent      string `xml:"percent,attr"`
	Bottom       string `xml:"bottom,attr"`
	AboveAverage string `xml:"aboveAverage,attr"`
	EqualAverage string `xml:"equalAverage,attr"`
	StdDev       string `xml:"stdDev,attr"`
	TimePeriod   string `xml:"timePeriod,attr"`
	IconSet      *struct {
		Set       string  `xml:"iconSet,attr"`
		ShowValue string  `xml:"showValue,attr"`
		Reverse   string  `xml:"reverse,attr"`
		Cfvo      []xCfvo `xml:"cfvo"`
	} `xml:"iconSet"`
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
	if len(x.Text) <= maxRuleTextBytes {
		r.Text = x.Text
	}
	switch r.Type {
	case RuleTop10:
		r.Rank, _ = strconv.Atoi(x.Rank)
		r.Percent, r.Bottom = xmlBool(x.Percent), xmlBool(x.Bottom)
	case RuleAboveAverage:
		r.Below = x.AboveAverage != "" && !xmlBool(x.AboveAverage)
		r.EqualAverage = xmlBool(x.EqualAverage)
		r.StdDev, _ = strconv.Atoi(x.StdDev)
	case RuleTimePeriod:
		r.Period = TimePeriod(x.TimePeriod)
	}
	if is := x.IconSet; is != nil {
		ic := &IconSet{Set: IconSetType(is.Set), Reverse: xmlBool(is.Reverse), HideValue: is.ShowValue != "" && !xmlBool(is.ShowValue)}
		if ic.Set == "" {
			ic.Set = Icons3TrafficLights1
		}
		for i := 0; i < len(is.Cfvo) && i < 5; i++ {
			c := is.Cfvo[i]
			ic.Stops = append(ic.Stops, IconStop{At: Threshold{ThresholdType(c.Type), c.Val}, Strict: c.Gte != "" && !xmlBool(c.Gte)})
		}
		r.Icons = ic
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

// nsMC is the namespace of markup compatibility, ECMA-376 Part 3.
const nsMC = "http://schemas.openxmlformats.org/markup-compatibility/2006"

// readValidation reads a dataValidation element, of the main namespace
// or Excel's x14 extension (formulas in xm:f, ranges in xm:sqref). cut
// reports ranges past the limits.
func readValidation(d *xml.Decoder, se xml.StartElement, budget, items *int) (v Validation, cut bool, err error) {
	v = Validation{
		Type: ValidationType(attr(se, "type")), Operator: Operator(attr(se, "operator")),
		AllowBlank: xmlBool(attr(se, "allowBlank")), NoDropdown: xmlBool(attr(se, "showDropDown")),
		PromptTitle: unescapeX(attr(se, "promptTitle")), Prompt: unescapeX(attr(se, "prompt")),
		ErrorTitle: unescapeX(attr(se, "errorTitle")), Error: unescapeX(attr(se, "error")),
		ErrorStyle: ErrorStyle(attr(se, "errorStyle")),
		// Both are off when the file does not say.
		NoErrorMessage: !xmlBool(attr(se, "showErrorMessage")),
		NoInputMessage: !xmlBool(attr(se, "showInputMessage")),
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
	// own children (xm:f) hold it in the x14 form. Excel writes a list
	// with a comma in an item as x12ac:list, in an mc:AlternateContent
	// whose Fallback has a formula1 for programs that do not know it: the
	// elements of the mc namespace are looked through.
	var cur *string
	var text bytes.Buffer
	var sqref, list string
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			return v, cut, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 && t.Name.Space == nsMC {
				continue
			}
			depth++
			if depth == 1 {
				text.Reset()
				switch t.Name.Local {
				case "list":
					cur = &list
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
			if depth == 0 && t.Name.Space == nsMC {
				continue
			}
			if depth == 0 {
				if sqref != "" && len(v.Ranges) == 0 {
					v.Ranges, cut = parseSqref(sqref, budget)
				}
				// Lists are split within a sheet-wide item budget: a list
				// of commas would otherwise make a string per input byte.
				src := v.Formula1
				if list != "" {
					src = unescapeX(list)
					if v.Formula1 == "" {
						v.Formula1 = `"` + strings.ReplaceAll(src, `"`, "") + `"`
					}
				}
				if n := strings.Count(src, ",") + 1; n <= *items && len(src) <= maxInlineList {
					switch {
					case list == "":
						v.List = inlineList(v.Type, src)
					case v.Type == "list":
						v.List = splitList(src)
					}
					if v.List != nil {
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

// splitList returns the items of an x12ac:list: separated by commas, with
// those that hold one between quotes, and a quote doubled inside them.
func splitList(s string) []string {
	var out []string
	var item strings.Builder
	quoted := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' && quoted && i+1 < len(s) && s[i+1] == '"':
			item.WriteByte('"')
			i++
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			out = append(out, item.String())
			item.Reset()
		default:
			item.WriteByte(c)
		}
	}
	return append(out, item.String())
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
	rc, err := wb.pkg.OpenXML(wb.stylesPart)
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

// ErrTooManyRules is returned by AddConditionalFormat and AddValidation
// when a sheet would have more than 65,536 conditional formatting rules or
// validations, or one of them more than 65,536 ranges. It wraps
// ErrTooLarge, which is what ConditionalFormats and Validations return.
var ErrTooManyRules = errs.Kind("xlsx: too many rules", ErrTooLarge)

var cellIsOps = map[Operator]bool{
	"between": true, "notBetween": true, "equal": true, "notEqual": true, "greaterThan": true,
	"lessThan": true, "greaterThanOrEqual": true, "lessThanOrEqual": true,
}

var thresholdTypes = map[ThresholdType]bool{"min": true, "max": true, "num": true, "percent": true, "percentile": true, "formula": true}

// AddConditionalFormat adds conditional formatting to the sheet. Rules
// apply in the order of Rule.Priority; those without one follow in the
// order they are added, so formats read with ConditionalFormats keep their
// order when copied. It reports an error for a rule it does not support
// or that is incomplete, and then adds nothing.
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
	f := condFormat{sqref: sqref(cf.Ranges), rules: make([]condRule, len(cf.Rules))}
	for i, r := range cf.Rules {
		attrs, body, err := ruleXML(r, cf.Ranges[0])
		if err != nil {
			return err
		}
		f.rules[i] = condRule{priority: r.Priority, attrs: attrs, rest: ">" + body + "</cfRule>"}
		if r.StopIfTrue {
			f.rules[i].rest = ` stopIfTrue="1"` + f.rules[i].rest
		}
	}
	// Styles are added once every rule is good.
	for i, r := range cf.Rules {
		if r.Style != nil && r.Type != RuleColorScale && r.Type != RuleDataBar && r.Type != RuleIconSet {
			f.rules[i].attrs += fmt.Sprintf(` dxfId="%d"`, s.w.styles.dxf(r.Style))
		}
	}
	s.cfs = append(s.cfs, f)
	s.nRules += len(f.rules)
	return nil
}

// condFormat is a conditionalFormatting element added to a sheet.
type condFormat struct {
	sqref string
	rules []condRule
}

// condRule is a cfRule element without its priority number, which is only
// known when every rule of the sheet has been added: attrs are the
// attributes before it and rest is what follows it.
type condRule struct {
	priority    int // Rule.Priority
	number      int // the one written
	attrs, rest string
}

// writeConditionalFormats writes the sheet's conditional formats,
// numbering the rules: those with a Priority first, lowest first, then the
// others, equal ones in the order they were added.
func (s *SheetWriter) writeConditionalFormats(b *bytes.Buffer) {
	order := make([]*condRule, 0, s.nRules)
	for _, f := range s.cfs {
		for i := range f.rules {
			order = append(order, &f.rules[i])
		}
	}
	slices.SortStableFunc(order, func(a, c *condRule) int {
		if (a.priority > 0) != (c.priority > 0) {
			if a.priority > 0 {
				return -1
			}
			return 1
		}
		return cmp.Compare(max(a.priority, 0), max(c.priority, 0))
	})
	for i, r := range order {
		r.number = i + 1
	}
	for _, f := range s.cfs {
		fmt.Fprintf(b, `<conditionalFormatting sqref="%s">`, f.sqref)
		for _, r := range f.rules {
			fmt.Fprintf(b, `<cfRule%s priority="%d"%s`, r.attrs, r.number, r.rest)
		}
		b.WriteString("</conditionalFormatting>")
	}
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

// maxRuleText is the longest text a rule looks for, as Excel limits a
// string in a formula; maxRuleTextBytes bounds it when reading.
const (
	maxRuleText      = 255
	maxRuleTextBytes = 4 * maxRuleText
)

// iconSets are the icon sets of the file format and how many icons each
// has.
var iconSets = map[IconSetType]int{
	Icons3Arrows:         3,
	Icons3ArrowsGray:     3,
	Icons3Flags:          3,
	Icons3TrafficLights1: 3,
	Icons3TrafficLights2: 3,
	Icons3Signs:          3,
	Icons3Symbols:        3,
	Icons3Symbols2:       3,
	Icons4Arrows:         4,
	Icons4ArrowsGray:     4,
	Icons4RedToBlack:     4,
	Icons4Rating:         4,
	Icons4TrafficLights:  4,
	Icons5Arrows:         5,
	Icons5ArrowsGray:     5,
	Icons5Rating:         5,
	Icons5Quarters:       5,
}

// periodFormulas are the formulas Excel writes for the time periods; @ is
// the rule's cell.
var periodFormulas = map[TimePeriod]string{
	PeriodToday:     "FLOOR(@,1)=TODAY()",
	PeriodYesterday: "FLOOR(@,1)=TODAY()-1",
	PeriodTomorrow:  "FLOOR(@,1)=TODAY()+1",
	PeriodLast7Days: "AND(TODAY()-FLOOR(@,1)<=6,FLOOR(@,1)<=TODAY())",
	PeriodThisWeek:  "AND(TODAY()-ROUNDDOWN(@,0)<=WEEKDAY(TODAY())-1,ROUNDDOWN(@,0)-TODAY()<=7-WEEKDAY(TODAY()))",
	PeriodLastWeek:  "AND(TODAY()-ROUNDDOWN(@,0)>=(WEEKDAY(TODAY())),TODAY()-ROUNDDOWN(@,0)<(WEEKDAY(TODAY())+7))",
	PeriodNextWeek:  "AND(ROUNDDOWN(@,0)-TODAY()>(7-WEEKDAY(TODAY())),ROUNDDOWN(@,0)-TODAY()<(15-WEEKDAY(TODAY())))",
	PeriodThisMonth: "AND(MONTH(@)=MONTH(TODAY()),YEAR(@)=YEAR(TODAY()))",
	PeriodLastMonth: "AND(MONTH(@)=MONTH(EDATE(TODAY(),0-1)),YEAR(@)=YEAR(EDATE(TODAY(),0-1)))",
	PeriodNextMonth: "AND(MONTH(@)=MONTH(EDATE(TODAY(),0+1)),YEAR(@)=YEAR(EDATE(TODAY(),0+1)))",
}

// textFormula returns the formula of a rule that looks for text in cell.
func textFormula(typ RuleType, text, cell string) string {
	quote := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	// SEARCH takes ? and * as wildcards and ~ to escape them.
	search := "SEARCH(" + quote(strings.NewReplacer("~", "~~", "*", "~*", "?", "~?").Replace(text)) + "," + cell + ")"
	switch typ {
	case RuleContainsText:
		return "NOT(ISERROR(" + search + "))"
	case RuleNotContainsText:
		return "ISERROR(" + search + ")"
	case RuleBeginsWith:
		return "LEFT(" + cell + ",LEN(" + quote(text) + "))=" + quote(text)
	}
	return "RIGHT(" + cell + ",LEN(" + quote(text) + "))=" + quote(text)
}

func writeIconSet(b *strings.Builder, ic *IconSet) error {
	if ic == nil {
		return errors.New("xlsx: icon set rule needs Icons")
	}
	name := ic.Set
	if name == "" {
		name = Icons3TrafficLights1
	}
	n := iconSets[name]
	if n == 0 {
		return fmt.Errorf("xlsx: icon set %q", ic.Set)
	}
	stops := ic.Stops
	if stops == nil {
		for i := range n {
			// 0, 33 and 67; 0, 25, 50 and 75; 0, 20, 40, 60 and 80.
			stops = append(stops, IconStop{At: Threshold{"percent", strconv.Itoa((i*200 + n) / (2 * n))}})
		}
	}
	if len(stops) != n {
		return fmt.Errorf("xlsx: icon set %s needs %d stops, not %d", name, n, len(stops))
	}
	fmt.Fprintf(b, `<iconSet iconSet="%s"`, name)
	if ic.HideValue {
		b.WriteString(` showValue="0"`)
	}
	if ic.Reverse {
		b.WriteString(` reverse="1"`)
	}
	b.WriteString(">")
	for _, stop := range stops {
		t := stop.At
		if t.Type == "min" || t.Type == "max" {
			return fmt.Errorf("xlsx: icon set threshold type %q", t.Type)
		}
		var c strings.Builder
		if err := writeCfvo(&c, t); err != nil {
			return err
		}
		s := c.String()
		if stop.Strict {
			s = strings.TrimSuffix(s, "/>") + ` gte="0"/>`
		}
		b.WriteString(s)
	}
	b.WriteString("</iconSet>")
	return nil
}

// ruleXML returns a cfRule's attributes, without the dxfId and priority,
// and its content.
func ruleXML(r Rule, first Range) (attributes, content string, err error) {
	fail := func(err error) (string, string, error) { return "", "", err }
	attrs := fmt.Sprintf(` type="%s"`, r.Type)
	// cell is where the rule's relative references start.
	cell := CellName(first.FromCol, first.FromRow)
	formula := func(body *strings.Builder, f string) {
		body.WriteString("<formula>" + opc.Escape(f) + "</formula>")
	}
	var body strings.Builder
	switch r.Type {
	case RuleCellIs:
		if !cellIsOps[r.Operator] {
			return fail(fmt.Errorf("xlsx: cellIs rule with operator %q", r.Operator))
		}
		n := 1
		if r.Operator == "between" || r.Operator == "notBetween" {
			n = 2
		}
		if len(r.Formulas) < n {
			return fail(fmt.Errorf("xlsx: cellIs %s rule needs %d formulas", r.Operator, n))
		}
		for _, f := range r.Formulas[:n] {
			if formulaText(f) == "" {
				return fail(errors.New("xlsx: cellIs rule with an empty formula"))
			}
			body.WriteString("<formula>" + opc.Escape(formulaText(f)) + "</formula>")
		}
		attrs += ` operator="` + string(r.Operator) + `"`
	case RuleExpression:
		if len(r.Formulas) < 1 || formulaText(r.Formulas[0]) == "" {
			return fail(errors.New("xlsx: expression rule needs a formula"))
		}
		body.WriteString("<formula>" + opc.Escape(formulaText(r.Formulas[0])) + "</formula>")
	case RuleColorScale:
		if len(r.Scale) < 2 || len(r.Scale) > 3 {
			return fail(errors.New("xlsx: colour scale needs 2 or 3 stops"))
		}
		body.WriteString("<colorScale>")
		for _, st := range r.Scale {
			if err := writeCfvo(&body, st.At); err != nil {
				return fail(err)
			}
		}
		for _, st := range r.Scale {
			if st.Color == nil {
				return fail(errors.New("xlsx: colour scale stop without a colour"))
			}
			fmt.Fprintf(&body, `<color rgb="%s"/>`, argb(st.Color))
		}
		body.WriteString("</colorScale>")
	case RuleDataBar:
		if r.Bar == nil || r.Bar.Color == nil {
			return fail(errors.New("xlsx: data bar rule needs Bar with a colour"))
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
			return fail(err)
		}
		if err := writeCfvo(&body, max); err != nil {
			return fail(err)
		}
		fmt.Fprintf(&body, `<color rgb="%s"/></dataBar>`, argb(r.Bar.Color))
	case RuleIconSet:
		if err := writeIconSet(&body, r.Icons); err != nil {
			return fail(err)
		}
	case RuleContainsText, RuleNotContainsText, RuleBeginsWith, RuleEndsWith:
		op := string(r.Type)
		if r.Type == RuleNotContainsText {
			op = "notContains"
		}
		attrs += ` operator="` + op + `"`
		switch {
		case r.Text != "":
			n := utf16Len(r.Text)
			if r.Type == RuleContainsText || r.Type == RuleNotContainsText {
				// The string SEARCH takes holds a ~ before each of these.
				n += strings.Count(r.Text, "~") + strings.Count(r.Text, "*") + strings.Count(r.Text, "?")
			}
			if n > maxRuleText {
				return fail(fmt.Errorf("xlsx: %s rule text longer than %d characters", r.Type, maxRuleText))
			}
			attrs += ` text="` + opc.Escape(r.Text) + `"`
			formula(&body, textFormula(r.Type, r.Text, cell))
		case len(r.Formulas) > 0 && formulaText(r.Formulas[0]) != "":
			formula(&body, formulaText(r.Formulas[0]))
		default:
			return fail(fmt.Errorf("xlsx: %s rule needs Text", r.Type))
		}
	case RuleTop10:
		rank, most := r.Rank, 1000
		if rank == 0 {
			rank = 10
		}
		if r.Percent {
			most = 100
			attrs += ` percent="1"`
		}
		if rank < 1 || rank > most {
			return fail(fmt.Errorf("xlsx: top10 rule with rank %d, not 1 to %d", r.Rank, most))
		}
		if r.Bottom {
			attrs += ` bottom="1"`
		}
		attrs += ` rank="` + strconv.Itoa(rank) + `"`
	case RuleAboveAverage:
		if r.StdDev < 0 || r.StdDev > 3 {
			return fail(fmt.Errorf("xlsx: aboveAverage rule with %d standard deviations", r.StdDev))
		}
		if r.Below {
			attrs += ` aboveAverage="0"`
		}
		if r.EqualAverage {
			attrs += ` equalAverage="1"`
		}
		if r.StdDev > 0 {
			attrs += ` stdDev="` + strconv.Itoa(r.StdDev) + `"`
		}
	case RuleDuplicateValues, RuleUniqueValues:
	case RuleContainsBlanks:
		formula(&body, "LEN(TRIM("+cell+"))=0")
	case RuleNotContainsBlanks:
		formula(&body, "LEN(TRIM("+cell+"))>0")
	case RuleContainsErrors:
		formula(&body, "ISERROR("+cell+")")
	case RuleNotContainsErrors:
		formula(&body, "NOT(ISERROR("+cell+"))")
	case RuleTimePeriod:
		f := periodFormulas[r.Period]
		if f == "" {
			return fail(fmt.Errorf("xlsx: time period %q", r.Period))
		}
		attrs += ` timePeriod="` + string(r.Period) + `"`
		formula(&body, strings.ReplaceAll(f, "@", cell))
	default:
		return fail(fmt.Errorf("xlsx: rule type %q cannot be written", r.Type))
	}
	return attrs, body.String(), nil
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

// AddValidation adds a data validation to the sheet. It returns an error
// for one that is incomplete or has a value outside the documented
// limits, and for Type "", which Validations gives for a prompt without a
// limit.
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
	// A list written out in Formula1 has List's limit.
	if v.Type == "list" && len(f1) > 1 && f1[0] == '"' && f1[len(f1)-1] == '"' && utf16Len(f1)-2 > 255 {
		return errors.New("xlsx: inline list longer than 255 characters")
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
	if !v.NoInputMessage {
		b.WriteString(` showInputMessage="1"`)
	}
	if !v.NoErrorMessage {
		b.WriteString(` showErrorMessage="1"`)
	}
	for _, a := range [][2]string{{"errorTitle", v.ErrorTitle}, {"error", v.Error}, {"promptTitle", v.PromptTitle}, {"prompt", v.Prompt}} {
		if a[1] != "" {
			fmt.Fprintf(&b, ` %s="%s"`, a[0], opc.Escape(escapeXString(a[1])))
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
