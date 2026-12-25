package odf

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Limits of LibreOffice Calc, which also bound what Write accepts.
const (
	maxSheetRows = 1 << 20
	maxSheetCols = 1 << 14
)

// Write writes s as an OpenDocument spreadsheet (.ods): the sheets with
// their names and hidden flags, typed cells (numbers, percentages,
// currency, dates, times, booleans, strings) with their formulas, and
// merged ranges and the cells' Style. Runs of empty cells, of cells that
// only look the same, and of empty rows are written repeated. A look that
// reaches column 1,024 or row 65,536 on cells without content is written
// but read back only as far as the rest of the sheet reaches (see
// Sheet.Rows). A cell's Text is the text shown until the file is
// recalculated; when it is empty, Write makes it from Value. Dates,
// times, percentages and currency get number formats so applications
// show them as such. A spreadsheet with no sheets is written with one
// empty sheet, "Sheet1".
//
// Write takes trusted input, but checks it so the file reads back:
// sheet names must be unique and valid in LibreOffice, numbers and
// booleans must be valid for their types, dates and times must be
// given, styles must hold valid values (see CellStyle), and a spreadsheet
// may hold at most MaxCells cells
// (counting empty cells before the last one of each row and empty rows
// before the last row), or Write returns ErrTooLarge.
func (s *Spreadsheet) Write(w io.Writer) error {
	p, err := s.parts()
	if err != nil {
		return err
	}
	var c strings.Builder
	c.WriteString(xmlHeader)
	c.WriteString(`<office:document-content ` + xmlns + ` office:version="1.3"><office:automatic-styles>`)
	c.WriteString(p.auto)
	c.WriteString(`</office:automatic-styles>`)
	c.WriteString(p.body)
	c.WriteString(`</office:document-content>`)

	styles := xmlHeader + `<office:document-styles ` + xmlns + ` office:version="1.3">` + odsStyles +
		`<office:automatic-styles>` + odsLayout + `</office:automatic-styles>` + odsMaster + `</office:document-styles>`
	return writePackage(w, "application/vnd.oasis.opendocument.spreadsheet", []part{
		{"content.xml", "text/xml", []byte(c.String())},
		{"styles.xml", "text/xml", []byte(styles)},
		{"meta.xml", "text/xml", metaXML("", "", "", "", "")},
	})
}

// WriteFlat writes s as a flat XML spreadsheet (.fods): what Write
// writes, as one XML file. A flat file is one part to a reader, so
// ReadSpreadsheet refuses one over Options.MaxPartSize (256 MiB by
// default) unless given a larger one.
func (s *Spreadsheet) WriteFlat(w io.Writer) error {
	p, err := s.parts()
	if err != nil {
		return err
	}
	return writeFlat(w, "application/vnd.oasis.opendocument.spreadsheet",
		metaElement("", "", "", "", ""), odsStyles,
		`<office:automatic-styles>`, p.auto, odsLayout, `</office:automatic-styles>`, odsMaster, p.body)
}

const (
	odsStyles = `<office:styles><style:default-style style:family="table-cell"><style:text-properties fo:font-size="10pt"/></style:default-style><style:style style:name="Default" style:family="table-cell"/></office:styles>`
	odsLayout = `<style:page-layout style:name="pm1"><style:page-layout-properties style:writing-mode="lr-tb"/></style:page-layout>`
	odsMaster = `<office:master-styles><style:master-page style:name="Default" style:page-layout-name="pm1"/></office:master-styles>`
)

// odsParts are the automatic styles and the body of a spreadsheet.
type odsParts struct{ auto, body string }

func (s *Spreadsheet) parts() (odsParts, error) {
	var none odsParts
	sheets := s.Sheets
	if len(sheets) == 0 {
		sheets = []*Sheet{{Name: "Sheet1"}}
	}
	names := map[string]bool{}
	cells := 0
	for _, sh := range sheets {
		if sh == nil {
			return none, errors.New("odf: nil sheet")
		}
		n := strings.ToLower(sh.Name)
		if sh.Name == "" || strings.ContainsAny(sh.Name, "[]*?:/\\") || strings.HasPrefix(sh.Name, "'") || strings.HasSuffix(sh.Name, "'") {
			return none, fmt.Errorf("odf: invalid sheet name %q", sh.Name)
		}
		if names[n] {
			return none, fmt.Errorf("odf: duplicate sheet name %q", sh.Name)
		}
		names[n] = true
		if len(sh.Rows) > maxSheetRows {
			return none, fmt.Errorf("odf: sheet %q has more than %d rows", sh.Name, maxSheetRows)
		}
		for _, r := range sh.Rows {
			if len(r) > maxSheetCols {
				return none, fmt.Errorf("odf: sheet %q has a row of more than %d cells", sh.Name, maxSheetCols)
			}
			cells += max(len(r), 1)
			if cells > MaxCells {
				return none, ErrTooLarge
			}
		}
	}
	ow := &odsWriter{numberStyles: map[string]string{}, cellStyles: map[cellKey]string{}}
	var body strings.Builder
	for _, sh := range sheets {
		if err := ow.sheet(&body, sh); err != nil {
			return none, err
		}
	}
	var c strings.Builder
	c.WriteString(`<style:style style:name="ta1" style:family="table" style:master-page-name="Default"><style:table-properties table:display="true" style:writing-mode="lr-tb"/></style:style>`)
	c.WriteString(`<style:style style:name="ta2" style:family="table" style:master-page-name="Default"><style:table-properties table:display="false" style:writing-mode="lr-tb"/></style:style>`)
	c.WriteString(ow.dataStyles.String())
	c.WriteString(ow.styleXML.String())
	return odsParts{c.String(), `<office:body><office:spreadsheet>` + body.String() + `</office:spreadsheet></office:body>`}, nil
}

type odsWriter struct {
	dataStyles, styleXML strings.Builder
	// numberStyles maps a data style key ("date", "currency USD") to
	// its data style name, and cellStyles a look to its cell style name.
	numberStyles map[string]string
	cellStyles   map[cellKey]string
}

type cellKey struct {
	number string // the data style key, or ""
	look   CellStyle
}

func (ow *odsWriter) sheet(b *strings.Builder, sh *Sheet) error {
	style := "ta1"
	if sh.Hidden {
		style = "ta2"
	}
	fmt.Fprintf(b, `<table:table table:name="%s" table:style-name="%s">`, esc(sh.Name), style)
	cols := 1
	for _, r := range sh.Rows {
		cols = max(cols, len(r))
	}
	if cols > 1 {
		fmt.Fprintf(b, `<table:table-column table:number-columns-repeated="%d"/>`, cols)
	} else {
		b.WriteString(`<table:table-column/>`)
	}
	// Trailing empty rows are left out; the reader drops them too.
	last := len(sh.Rows) - 1
	for last >= 0 && emptyRow(sh.Rows[last]) {
		last--
	}
	empty := 0
	flushEmpty := func() {
		switch {
		case empty == 1:
			b.WriteString(`<table:table-row><table:table-cell/></table:table-row>`)
		case empty > 1:
			fmt.Fprintf(b, `<table:table-row table:number-rows-repeated="%d"><table:table-cell/></table:table-row>`, empty)
		}
		empty = 0
	}
	for i := 0; i <= last; i++ {
		r := sh.Rows[i]
		if emptyRow(r) {
			empty++
			continue
		}
		flushEmpty()
		b.WriteString(`<table:table-row>`)
		end := len(r)
		for end > 0 && r[end-1] == (Cell{}) {
			end--
		}
		blank := 0
		for j := 0; j < end; j++ {
			c := r[j]
			if c == (Cell{}) {
				blank++
				continue
			}
			writeBlank(b, blank)
			blank = 0
			// Cells that are only a look, side by side, are one element.
			n := 1
			if c == (Cell{Style: c.Style}) {
				for j+n < end && r[j+n] == c {
					n++
				}
			}
			if err := ow.cell(b, c, n); err != nil {
				return fmt.Errorf("odf: sheet %q cell %d,%d: %w", sh.Name, j, i, err)
			}
			j += n - 1
		}
		b.WriteString(`</table:table-row>`)
	}
	if last < 0 {
		// A table needs a row.
		b.WriteString(`<table:table-row><table:table-cell/></table:table-row>`)
	}
	b.WriteString(`</table:table>`)
	return nil
}

func emptyRow(r []Cell) bool {
	for _, c := range r {
		if c != (Cell{}) {
			return false
		}
	}
	return true
}

func writeBlank(b *strings.Builder, n int) {
	switch {
	case n == 1:
		b.WriteString(`<table:table-cell/>`)
	case n > 1:
		fmt.Fprintf(b, `<table:table-cell table:number-columns-repeated="%d"/>`, n)
	}
}

// currencySymbols are shown for the common currency codes; others show
// the code.
var currencySymbols = map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥", "CNY": "¥", "INR": "₹", "KRW": "₩", "CHF": "CHF"}

// cell writes c, standing for repeat cells.
func (ow *odsWriter) cell(b *strings.Builder, c Cell, repeat int) error {
	tag := "table:table-cell"
	if c.Covered {
		tag = "table:covered-table-cell"
	}
	b.WriteString("<" + tag)
	if repeat > 1 {
		fmt.Fprintf(b, ` table:number-columns-repeated="%d"`, repeat)
	}
	text := c.Text
	var styleKey string
	switch c.Type {
	case "":
		if c.Value != "" || c.Currency != "" {
			return errors.New("value without a type")
		}
	case "float", "percentage", "currency":
		f, err := strconv.ParseFloat(c.Value, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) || !xsdDouble(c.Value) {
			return fmt.Errorf("%s value %q is not a number", c.Type, c.Value)
		}
		fmt.Fprintf(b, ` office:value-type="%s" office:value="%s"`, c.Type, esc(c.Value))
		switch c.Type {
		case "percentage":
			styleKey = "percentage"
			if text == "" {
				text = strconv.FormatFloat(f*100, 'f', 2, 64) + "%"
			}
		case "currency":
			if c.Currency != "" {
				if !validCurrency(c.Currency) {
					return fmt.Errorf("currency code %q is not three letters", c.Currency)
				}
				fmt.Fprintf(b, ` office:currency="%s"`, c.Currency)
			}
			styleKey = "currency " + c.Currency
			if text == "" {
				text = currencyText(f, c.Currency)
			}
		default:
			if text == "" {
				text = c.Value
			}
		}
	case "date":
		// Dates are not checked further: applications write years
		// time.Parse does not take.
		if strings.TrimSpace(c.Value) == "" || strings.ContainsAny(c.Value, " \t\n") {
			return fmt.Errorf("date value %q is not an ISO date", c.Value)
		}
		fmt.Fprintf(b, ` office:value-type="date" office:date-value="%s"`, esc(c.Value))
		styleKey = "date"
		if strings.Contains(c.Value, "T") {
			styleKey = "datetime"
		}
		if text == "" {
			text = strings.Replace(c.Value, "T", " ", 1)
		}
	case "time":
		if strings.TrimSpace(c.Value) == "" || strings.ContainsAny(c.Value, " \t\n") {
			return fmt.Errorf("time value %q is not an ISO duration", c.Value)
		}
		fmt.Fprintf(b, ` office:value-type="time" office:time-value="%s"`, esc(c.Value))
		styleKey = "time"
		if text == "" {
			text = c.Value
			if d, ok := parseDuration(c.Value); ok {
				text = durationText(d)
			}
		}
	case "boolean":
		if c.Value != "true" && c.Value != "false" {
			return fmt.Errorf("boolean value %q is not true or false", c.Value)
		}
		fmt.Fprintf(b, ` office:value-type="boolean" office:boolean-value="%s"`, c.Value)
		if text == "" {
			text = strings.ToUpper(c.Value)
		}
	case "string":
		b.WriteString(` office:value-type="string"`)
		if text == "" {
			text = c.Value
		} else if c.Value != "" && c.Value != text {
			b.WriteString(` office:string-value="` + esc(c.Value) + `"`)
		}
	default:
		return fmt.Errorf("unknown value type %q", c.Type)
	}
	if c.Currency != "" && c.Type != "currency" {
		return errors.New("currency on a cell that is not currency")
	}
	key := cellKey{number: styleKey}
	if c.Style != nil {
		key.look = *c.Style
	}
	if key != (cellKey{}) {
		name, err := ow.cellStyle(key)
		if err != nil {
			return err
		}
		b.WriteString(` table:style-name="` + name + `"`)
	}
	if c.Formula != "" {
		b.WriteString(` table:formula="` + esc(c.Formula) + `"`)
	}
	if c.SpanCols < 0 || c.SpanRows < 0 || c.SpanCols > maxSheetCols || c.SpanRows > maxSheetRows {
		return errors.New("span out of range")
	}
	if c.SpanCols > 1 {
		fmt.Fprintf(b, ` table:number-columns-spanned="%d"`, c.SpanCols)
	}
	if c.SpanRows > 1 {
		fmt.Fprintf(b, ` table:number-rows-spanned="%d"`, c.SpanRows)
	}
	if text == "" {
		b.WriteString("/>")
		return nil
	}
	b.WriteString(">")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	for _, line := range strings.Split(text, "\n") {
		b.WriteString("<text:p>")
		tw := textWriter{b: b, space: true}
		tw.text(line)
		b.WriteString("</text:p>")
	}
	b.WriteString("</" + tag + ">")
	return nil
}

// xsdDouble reports a number in the decimal form ODF values take (no
// hex, underscores, infinities or NaN).
func xsdDouble(s string) bool {
	sign := func(s string) string {
		if s != "" && (s[0] == '+' || s[0] == '-') {
			return s[1:]
		}
		return s
	}
	mant, exp, hasExp := strings.Cut(strings.ToLower(sign(s)), "e")
	if hasExp {
		exp = sign(exp)
		if exp == "" || strings.Trim(exp, "0123456789") != "" {
			return false
		}
	}
	whole, frac, _ := strings.Cut(mant, ".")
	return whole+frac != "" && strings.Trim(whole+frac, "0123456789") == ""
}

func validCurrency(c string) bool {
	if len(c) != 3 {
		return false
	}
	for _, r := range c {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func currencyText(f float64, code string) string {
	sym, ok := currencySymbols[code]
	switch {
	case code == "":
	case !ok:
		sym = code + " "
	case sym == code:
		sym += " "
	}
	v := group(strconv.FormatFloat(math.Abs(f), 'f', 2, 64))
	if f < 0 {
		return "-" + sym + v
	}
	return sym + v
}

// group puts thousands separators in a formatted number.
func group(v string) string {
	i := strings.IndexByte(v, '.')
	if i < 0 {
		i = len(v)
	}
	var b strings.Builder
	for j := 0; j < i; j++ {
		if j > 0 && (i-j)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(v[j])
	}
	return b.String() + v[i:]
}

func durationText(d time.Duration) string {
	neg := d < 0
	if neg {
		d = -d
	}
	s := int64(d.Round(time.Second) / time.Second)
	t := fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
	if neg {
		return "-" + t
	}
	return t
}

// cellStyle returns the name of the cell style for key, adding it on
// first use.
func (ow *odsWriter) cellStyle(key cellKey) (string, error) {
	if n, ok := ow.cellStyles[key]; ok {
		return n, nil
	}
	props, err := key.look.properties()
	if err != nil {
		return "", err
	}
	cs := fmt.Sprintf("ce%d", len(ow.cellStyles)+1)
	fmt.Fprintf(&ow.styleXML, `<style:style style:name="%s" style:family="table-cell" style:parent-style-name="Default"`, cs)
	if key.number != "" {
		ow.styleXML.WriteString(` style:data-style-name="` + ow.numberStyle(key.number) + `"`)
	}
	if props == "" {
		ow.styleXML.WriteString(`/>`)
	} else {
		ow.styleXML.WriteString(`>` + props + `</style:style>`)
	}
	ow.cellStyles[key] = cs
	return cs, nil
}

// numberStyle returns the name of the data style for a key, adding it on
// first use.
func (ow *odsWriter) numberStyle(key string) string {
	if n, ok := ow.numberStyles[key]; ok {
		return n
	}
	ds := fmt.Sprintf("N%d", len(ow.numberStyles)+1)
	d := &ow.dataStyles
	hms := `<number:hours number:style="long"/><number:text>:</number:text><number:minutes number:style="long"/><number:text>:</number:text><number:seconds number:style="long"/>`
	ymd := `<number:year number:style="long"/><number:text>-</number:text><number:month number:style="long"/><number:text>-</number:text><number:day number:style="long"/>`
	switch {
	case key == "date":
		fmt.Fprintf(d, `<number:date-style style:name="%s">%s</number:date-style>`, ds, ymd)
	case key == "datetime":
		fmt.Fprintf(d, `<number:date-style style:name="%s">%s<number:text> </number:text>%s</number:date-style>`, ds, ymd, hms)
	case key == "time":
		fmt.Fprintf(d, `<number:time-style style:name="%s" number:truncate-on-overflow="false">%s</number:time-style>`, ds, hms)
	case key == "percentage":
		fmt.Fprintf(d, `<number:percentage-style style:name="%s"><number:number number:decimal-places="2" number:min-integer-digits="1"/><number:text>%%</number:text></number:percentage-style>`, ds)
	default: // currency
		code := strings.TrimPrefix(key, "currency ")
		sym, ok := currencySymbols[code]
		if !ok {
			sym = code
		}
		num := `<number:number number:decimal-places="2" number:min-integer-digits="1" number:grouping="true"/>`
		if sym == "" {
			fmt.Fprintf(d, `<number:number-style style:name="%s">%s</number:number-style>`, ds, num)
		} else {
			sep := ""
			if sym == code {
				sep = `<number:text> </number:text>` // a code, as "CHF 7.00"
			}
			fmt.Fprintf(d, `<number:currency-style style:name="%s"><number:currency-symbol>%s</number:currency-symbol>%s%s</number:currency-style>`, ds, esc(sym), sep, num)
		}
	}
	ow.numberStyles[key] = ds
	return ds
}
