package xlsx

import (
	"bytes"
	"errors"
	"fmt"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Formula is a cell formula without the leading "=", such as
// "SUM(B2:B10)". Excel and LibreOffice calculate it when they open the
// file.
type Formula string

// Link is a cell showing Text that links to URL (a web or mailto
// address).
type Link struct {
	Text, URL string
}

// Styled is a value with a style, for WriteRow.
type Styled struct {
	Value any
	Style *Style
}

// Align is horizontal alignment.
type Align int

// Alignments.
const (
	AlignDefault Align = iota // text left, numbers right
	AlignLeft
	AlignCenter
	AlignRight
)

// Style is how a cell looks. The zero Style is the default look; styles
// are stored once per distinct value, so share or copy them freely.
type Style struct {
	Bold, Italic, Underline, Strike bool
	FontName                        string      // default Calibri
	FontSize                        float64     // points; default 11
	Color                           color.Color // text colour
	Fill                            color.Color // background colour
	// NumFormat is an Excel number format code, such as "0.00%",
	// "#,##0" or "yyyy-mm-dd". Times default to "yyyy-mm-dd hh:mm:ss"
	// (or "yyyy-mm-dd" at midnight).
	NumFormat string
	Align     Align
	Wrap      bool        // wrap text in the cell
	Border    color.Color // a thin border around the cell, in this colour
}

// WriterOptions configure a Writer.
type WriterOptions struct {
	Title, Author string
	// Created is the creation time stored in the file; zero means now.
	Created time.Time
}

// Writer writes an XLSX workbook. Add sheets with NewSheet, write their
// rows, then Close. Sheets are kept in memory until Close.
type Writer struct {
	out     io.Writer
	opt     WriterOptions
	sheets  []*SheetWriter
	strs    []string
	strIdx  map[string]int
	styles  *styleTable
	closed  bool
	defined []string // definedName elements
	// media numbers image parts; shapeBlocks counts the VML shape ID
	// blocks of 1024 used by comments.
	media       int
	shapeBlocks int
	mediaParts  map[[32]byte]*mediaPart
	// pictures are the distinct pictures that are cell values, numbered
	// from 1 in pictureIdx.
	pictures   []cellPicture
	pictureIdx map[cellPicture]int
}

// NewWriter returns a Writer that writes a workbook to w.
func NewWriter(w io.Writer, opt *WriterOptions) *Writer {
	wr := &Writer{out: w, strIdx: map[string]int{}, styles: newStyleTable()}
	if opt != nil {
		wr.opt = *opt
	}
	if wr.opt.Created.IsZero() {
		wr.opt.Created = time.Now()
	}
	return wr
}

const relBase = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"

// ErrClosed is returned when a closed Writer is used.
var ErrClosed = errors.New("xlsx: writer closed")

// SheetWriter writes the rows of one sheet, from the top down.
type SheetWriter struct {
	w      *Writer
	name   string
	buf    bytes.Buffer
	row    int // next row
	maxCol int
	widths map[int]float64
	chars  map[int]int // longest text seen per column, for AutoFit
	merges []Range
	freeze [2]int // rows, cols
	filter *Range
	links  []sheetLink
	hidden bool
	// cfXML and valXML are the conditionalFormatting and
	// dataValidation elements added; nRules counts the rules.
	cfXML  []string
	valXML []string
	nRules int
	// images and comments are the pictures and notes added; commented
	// holds the cells with a comment.
	images    []sheetImage
	comments  []Comment
	commented map[[2]int]bool
	// threads are the threaded comments added, nPosts their messages.
	threads []Thread
	nPosts  int
}

type sheetLink struct {
	col, row int
	url      string
}

// NewSheet adds a sheet. Names are 1 to 31 characters, cannot contain
// : \ / ? * [ ] or start or end with an apostrophe, and must be unique
// (ignoring case). After Close it returns ErrClosed.
func (w *Writer) NewSheet(name string) (*SheetWriter, error) {
	if w.closed {
		return nil, ErrClosed
	}
	if name == "" || utf8.RuneCountInString(name) > 31 || strings.ContainsAny(name, ":\\/?*[]") || strings.HasPrefix(name, "'") || strings.HasSuffix(name, "'") {
		return nil, fmt.Errorf("xlsx: invalid sheet name %q", name)
	}
	for _, s := range w.sheets {
		if strings.EqualFold(s.name, name) {
			return nil, fmt.Errorf("xlsx: duplicate sheet name %q", name)
		}
	}
	s := &SheetWriter{w: w, name: name, widths: map[int]float64{}, chars: map[int]int{}, maxCol: -1}
	w.sheets = append(w.sheets, s)
	return s, nil
}

// Name returns the sheet's name.
func (s *SheetWriter) Name() string { return s.name }

// NextRow returns the 0-based index of the row the next WriteRow writes.
func (s *SheetWriter) NextRow() int { return s.row }

// SkipRows leaves n rows empty.
func (s *SheetWriter) SkipRows(n int) {
	if n > 0 {
		s.row += n
	}
}

// Hide hides the sheet in Excel's tabs.
func (s *SheetWriter) Hide() { s.hidden = true }

// WriteRow writes the next row, one value per column from column A.
// Values can be strings, numbers, bools, time.Time, nil (an empty cell),
// Formula, Link, CellImage or *CellImage (a nil one is an empty cell), or
// Styled to give any of them a style; other types are written as
// fmt.Sprint text. When it returns an error, such as
// for a CellImage that is not a PNG or JPEG, nothing of the row is written
// and NextRow does not change.
func (s *SheetWriter) WriteRow(values ...any) error {
	return s.WriteStyledRow(nil, values...)
}

// WriteStyledRow is WriteRow with a style for the values that are not
// Styled themselves, such as a bold header row.
func (s *SheetWriter) WriteStyledRow(style *Style, values ...any) error {
	if s.w.closed {
		return ErrClosed
	}
	if s.row >= MaxRows {
		return errors.New("xlsx: too many rows")
	}
	if len(values) > MaxCols {
		return errors.New("xlsx: too many columns")
	}
	// Pictures are the only values that can be refused: take them first,
	// so that a refused row leaves nothing behind.
	pictures, err := s.rowPictures(values)
	if err != nil {
		return err
	}
	r := s.row
	s.row++
	fmt.Fprintf(&s.buf, `<row r="%d">`, r+1)
	for col, v := range values {
		st := style
		if sv, ok := v.(Styled); ok {
			v, st = sv.Value, sv.Style
		}
		if p, ok := v.(*CellImage); ok {
			if p != nil {
				v = *p
			} else {
				v = nil
			}
		}
		if _, ok := v.(CellImage); ok {
			s.pictureCell(col, r, pictures[0], st)
			pictures = pictures[1:]
			continue
		}
		s.writeCell(col, r, v, st)
	}
	s.buf.WriteString("</row>")
	return nil
}

// writeCell writes one value; pictures are written by pictureCell.
func (s *SheetWriter) writeCell(col, row int, v any, st *Style) {
	if v == nil && st == nil {
		return
	}
	ref := CellName(col, row)
	s.maxCol = max(s.maxCol, col)
	var num string
	isNum, isTime := false, false
	switch x := v.(type) {
	case nil:
		s.buf.WriteString(`<c r="` + ref + `"` + s.styleAttr(st, false, false) + `/>`)
		return
	case string:
		s.text(ref, x, st)
		return
	case []byte:
		s.text(ref, string(x), st)
		return
	case bool:
		b := "0"
		if x {
			b = "1"
		}
		s.buf.WriteString(`<c r="` + ref + `" t="b"` + s.styleAttr(st, false, false) + `><v>` + b + `</v></c>`)
		s.note(col, 5)
		return
	case Formula:
		f := strings.TrimPrefix(string(x), "=")
		s.buf.WriteString(`<c r="` + ref + `"` + s.styleAttr(st, false, false) + `><f>` + opc.Escape(f) + `</f></c>`)
		return
	case Link:
		s.links = append(s.links, sheetLink{col, row, x.URL})
		if st == nil {
			st = &Style{Color: color.RGBA{0x05, 0x63, 0xC1, 0xFF}, Underline: true}
		}
		text := x.Text
		if text == "" {
			text = x.URL
		}
		s.text(ref, text, st)
		return
	case time.Time:
		num, isNum, isTime = strconv.FormatFloat(TimeSerial(x), 'g', -1, 64), true, true
		if st == nil || st.NumFormat == "" {
			c := Style{}
			if st != nil {
				c = *st
			}
			if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 && x.Nanosecond() == 0 {
				c.NumFormat = "yyyy-mm-dd"
			} else {
				c.NumFormat = "yyyy-mm-dd hh:mm:ss"
			}
			st = &c
		}
	case int:
		num, isNum = strconv.Itoa(x), true
	case int8, int16, int32, int64:
		num, isNum = fmt.Sprint(x), true
	case uint, uint8, uint16, uint32, uint64, uintptr:
		num, isNum = fmt.Sprint(x), true
	case float32:
		num, isNum = formatFloat(float64(x), 32)
	case float64:
		num, isNum = formatFloat(x, 64)
	default:
		if t, ok := v.(fmt.Stringer); ok {
			s.text(ref, t.String(), st)
		} else {
			s.text(ref, fmt.Sprint(v), st)
		}
		return
	}
	if !isNum {
		// NaN and infinities have no Excel value: write an error.
		s.buf.WriteString(`<c r="` + ref + `" t="e"` + s.styleAttr(st, false, false) + `><v>#NUM!</v></c>`)
		return
	}
	_ = isTime
	s.buf.WriteString(`<c r="` + ref + `"` + s.styleAttr(st, false, false) + `><v>` + num + `</v></c>`)
	s.note(col, len(num))
}

func formatFloat(f float64, bits int) (string, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", false
	}
	return strconv.FormatFloat(f, 'g', -1, bits), true
}

// text writes a shared string cell.
func (s *SheetWriter) text(ref, t string, st *Style) {
	if len(t) > 32767 {
		// Excel's limit; do not cut a rune in half (at most UTFMax-1 bytes back, so
		// invalid UTF-8 keeps its length).
		cut := 32767
		for cut > 32767-utf8.UTFMax && !utf8.RuneStart(t[cut]) {
			cut--
		}
		t = t[:cut]
	}
	idx, ok := s.w.strIdx[t]
	if !ok {
		idx = len(s.w.strs)
		s.w.strs = append(s.w.strs, t)
		s.w.strIdx[t] = idx
	}
	wrap := strings.Contains(t, "\n")
	s.buf.WriteString(`<c r="` + ref + `" t="s"` + s.styleAttr(st, wrap, true) + `><v>` + strconv.Itoa(idx) + `</v></c>`)
	col, _, _ := ParseCell(ref)
	longest := 0
	for _, line := range strings.Split(t, "\n") {
		longest = max(longest, utf8.RuneCountInString(line))
	}
	s.note(col, longest)
}

func (s *SheetWriter) note(col, n int) {
	if n > s.chars[col] {
		s.chars[col] = n
	}
}

func (s *SheetWriter) styleAttr(st *Style, wrap, text bool) string {
	if wrap && (st == nil || !st.Wrap) {
		c := Style{}
		if st != nil {
			c = *st
		}
		c.Wrap = true
		st = &c
	}
	if st == nil {
		return ""
	}
	i := s.w.styles.index(st)
	if i == 0 {
		return ""
	}
	return ` s="` + strconv.Itoa(i) + `"`
}

// SetColWidth sets a column's width, in characters of the default font.
func (s *SheetWriter) SetColWidth(col int, width float64) {
	if col >= 0 && col < MaxCols {
		s.widths[col] = width
	}
}

// AutoFit sets the width of every column written so far, and not given a
// width, from its longest text or number (an estimate: real widths
// depend on the font).
func (s *SheetWriter) AutoFit() {
	for col, n := range s.chars {
		if _, ok := s.widths[col]; !ok {
			s.widths[col] = math.Min(math.Max(float64(n)*1.1+2, 8.43), 100)
		}
	}
}

// Merge merges a range of cells into one, showing the top-left cell's
// value.
func (s *SheetWriter) Merge(r Range) {
	s.merges = append(s.merges, r)
}

// FreezePanes keeps the top rows and left columns in view while
// scrolling, such as a header row: FreezePanes(1, 0).
func (s *SheetWriter) FreezePanes(rows, cols int) {
	s.freeze = [2]int{max(rows, 0), max(cols, 0)}
}

// AutoFilter adds filter buttons to the range's first row.
func (s *SheetWriter) AutoFilter(r Range) { s.filter = &r }

// Close writes the workbook. It does not close the underlying writer.
func (w *Writer) Close() error {
	if w.closed {
		return ErrClosed
	}
	w.closed = true
	if len(w.sheets) == 0 {
		w.closed = false
		if _, err := w.NewSheet("Sheet1"); err != nil {
			return err
		}
		w.closed = true
	}
	p := opc.NewWriter(w.out)
	const (
		ctWorkbook = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
		ctSheet    = "application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"
		ctStyles   = "application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"
		ctStrings  = "application/vnd.openxmlformats-officedocument.spreadsheetml.sharedStrings+xml"
		ctCore     = "application/vnd.openxmlformats-package.core-properties+xml"
		ctApp      = "application/vnd.openxmlformats-officedocument.extended-properties+xml"
	)
	p.AddRel("", opc.RelOfficeDocument, "xl/workbook.xml", false)
	p.AddRel("", opc.RelCoreProps, "docProps/core.xml", false)
	p.AddRel("", opc.RelExtendedProps, "docProps/app.xml", false)

	var wb strings.Builder
	wb.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	wb.WriteString(`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><workbookPr/><bookViews><workbookView/></bookViews><sheets>`)
	var defined []string
	for i, s := range w.sheets {
		part := fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1)
		id := p.AddRel("xl/workbook.xml", relBase+"worksheet", part, false)
		state := ""
		if s.hidden {
			state = ` state="hidden"`
		}
		fmt.Fprintf(&wb, `<sheet name="%s" sheetId="%d"%s r:id="%s"/>`, opc.Escape(s.name), i+1, state, id)
		if s.filter != nil {
			defined = append(defined, fmt.Sprintf(`<definedName name="_xlnm._FilterDatabase" localSheetId="%d" hidden="1">%s!%s</definedName>`,
				i, opc.Escape(quoteSheet(s.name)), absRange(*s.filter)))
		}
	}
	wb.WriteString("</sheets>")
	if len(defined) > 0 {
		wb.WriteString("<definedNames>" + strings.Join(defined, "") + "</definedNames>")
	}
	wb.WriteString(`<calcPr calcId="191029" fullCalcOnLoad="1"/></workbook>`)
	for _, s := range w.sheets {
		if len(s.threads) > 0 {
			p.AddRel("xl/workbook.xml", relPersons, "xl/persons/person.xml", false)
			break
		}
	}
	p.AddRel("xl/workbook.xml", relBase+"styles", "xl/styles.xml", false)
	if len(w.strs) > 0 {
		p.AddRel("xl/workbook.xml", relBase+"sharedStrings", "xl/sharedStrings.xml", false)
	}
	if err := create(p, "xl/workbook.xml", ctWorkbook, []byte(wb.String())); err != nil {
		return err
	}
	var persons []string
	seenPersons := map[string]bool{}
	for i, s := range w.sheets {
		part := fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1)
		if err := create(p, part, ctSheet, s.xml(p, part, i+1)); err != nil {
			return err
		}
		if len(s.images) > 0 {
			if _, err := s.writeDrawing(p, i+1); err != nil {
				return err
			}
		}
		if len(s.comments) > 0 {
			if _, _, err := s.writeComments(p, i+1); err != nil {
				return err
			}
		}
		if len(s.threads) > 0 {
			if err := s.writeThreads(p, i+1, &persons, seenPersons); err != nil {
				return err
			}
		}
	}
	if len(w.pictures) > 0 {
		if err := w.writeCellImages(p); err != nil {
			return err
		}
	}
	if len(persons) > 0 {
		if err := writePersons(p, persons); err != nil {
			return err
		}
	}
	if err := create(p, "xl/styles.xml", ctStyles, w.styles.xml()); err != nil {
		return err
	}
	if len(w.strs) > 0 {
		var b bytes.Buffer
		b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
		fmt.Fprintf(&b, `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="%d" uniqueCount="%d">`, len(w.strs), len(w.strs))
		for _, t := range w.strs {
			b.WriteString("<si><t")
			if t != strings.TrimSpace(t) || strings.ContainsAny(t, "\n\t") {
				b.WriteString(` xml:space="preserve"`)
			}
			b.WriteString(">" + escapeCellText(t) + "</t></si>")
		}
		b.WriteString("</sst>")
		if err := create(p, "xl/sharedStrings.xml", ctStrings, b.Bytes()); err != nil {
			return err
		}
	}
	created := w.opt.Created.UTC().Format("2006-01-02T15:04:05Z")
	core := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">`
	if w.opt.Title != "" {
		core += "<dc:title>" + opc.Escape(w.opt.Title) + "</dc:title>"
	}
	if w.opt.Author != "" {
		core += "<dc:creator>" + opc.Escape(w.opt.Author) + "</dc:creator>"
	}
	core += `<dcterms:created xsi:type="dcterms:W3CDTF">` + created + `</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">` + created + `</dcterms:modified></cp:coreProperties>`
	if err := create(p, "docProps/core.xml", ctCore, []byte(core)); err != nil {
		return err
	}
	app := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>radgo doc/xlsx</Application></Properties>`
	if err := create(p, "docProps/app.xml", ctApp, []byte(app)); err != nil {
		return err
	}
	return p.Close()
}

func create(p *opc.Writer, name, ct string, data []byte) error {
	f, err := p.Create(name, ct)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}

// escapeCellText encodes text as escapeXString does and escapes it for
// XML.
func escapeCellText(t string) string { return opc.Escape(escapeXString(t)) }

// escapeXString encodes characters XML cannot hold (control characters)
// as _xHHHH_, as Excel does in the texts the format calls ST_Xstring; a
// literal "_x" that looks like an escape is protected. unescapeX is its
// inverse.
func escapeXString(t string) string {
	var b strings.Builder
	done := 0 // bytes of t already in b
	for i, r := range t {
		var esc string
		switch {
		case r == '_' && i+7 <= len(t) && t[i+1] == 'x' && t[i+6] == '_' && isHex4(t[i+2:i+6]):
			esc = "_x005F_"
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r', r == 0xFFFE, r == 0xFFFF:
			esc = fmt.Sprintf("_x%04X_", r)
		default:
			continue
		}
		b.WriteString(t[done:i])
		b.WriteString(esc)
		done = i + utf8.RuneLen(r)
	}
	if done == 0 {
		return t
	}
	b.WriteString(t[done:])
	return b.String()
}

func isHex4(s string) bool {
	_, err := strconv.ParseUint(s, 16, 16)
	return err == nil
}

func quoteSheet(name string) string {
	return "'" + strings.ReplaceAll(name, "'", "''") + "'"
}

func absRange(r Range) string {
	return fmt.Sprintf("$%s$%d:$%s$%d", ColumnName(r.FromCol), r.FromRow+1, ColumnName(r.ToCol), r.ToRow+1)
}

// xml returns the worksheet part.
// n numbers the sheet's drawing and comments parts.
func (s *SheetWriter) xml(p *opc.Writer, part string, n int) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	if s.row > 0 && s.maxCol >= 0 {
		fmt.Fprintf(&b, `<dimension ref="%s"/>`, Range{0, 0, s.maxCol, s.row - 1})
	}
	b.WriteString(`<sheetViews><sheetView workbookViewId="0"`)
	if s == s.w.sheets[0] {
		b.WriteString(` tabSelected="1"`)
	}
	if r, c := s.freeze[0], s.freeze[1]; r > 0 || c > 0 {
		pane := "bottomRight"
		switch {
		case c == 0:
			pane = "bottomLeft"
		case r == 0:
			pane = "topRight"
		}
		b.WriteString(">")
		b.WriteString(`<pane`)
		if c > 0 {
			fmt.Fprintf(&b, ` xSplit="%d"`, c)
		}
		if r > 0 {
			fmt.Fprintf(&b, ` ySplit="%d"`, r)
		}
		fmt.Fprintf(&b, ` topLeftCell="%s" activePane="%s" state="frozen"/><selection pane="%s"/></sheetView>`, CellName(c, r), pane, pane)
	} else {
		b.WriteString("/>")
	}
	b.WriteString(`</sheetViews><sheetFormatPr defaultRowHeight="15"/>`)
	if len(s.widths) > 0 {
		b.WriteString("<cols>")
		for col := 0; col < MaxCols && len(s.widths) > 0; col++ {
			if wd, ok := s.widths[col]; ok {
				fmt.Fprintf(&b, `<col min="%d" max="%d" width="%s" customWidth="1"/>`, col+1, col+1, strconv.FormatFloat(wd, 'f', 2, 64))
			}
			if col > s.maxCol+1 && col > maxKey(s.widths) {
				break
			}
		}
		b.WriteString("</cols>")
	}
	b.WriteString("<sheetData>")
	b.Write(s.buf.Bytes())
	b.WriteString("</sheetData>")
	if s.filter != nil {
		fmt.Fprintf(&b, `<autoFilter ref="%s"/>`, *s.filter)
	}
	if len(s.merges) > 0 {
		fmt.Fprintf(&b, `<mergeCells count="%d">`, len(s.merges))
		for _, m := range s.merges {
			fmt.Fprintf(&b, `<mergeCell ref="%s"/>`, m)
		}
		b.WriteString("</mergeCells>")
	}
	for _, cf := range s.cfXML {
		b.WriteString(cf)
	}
	if len(s.valXML) > 0 {
		fmt.Fprintf(&b, `<dataValidations count="%d">`, len(s.valXML))
		for _, v := range s.valXML {
			b.WriteString(v)
		}
		b.WriteString("</dataValidations>")
	}
	if len(s.links) > 0 {
		b.WriteString("<hyperlinks>")
		for _, l := range s.links {
			id := p.AddRel(part, opc.RelHyperlink, l.url, true)
			fmt.Fprintf(&b, `<hyperlink ref="%s" r:id="%s"/>`, CellName(l.col, l.row), id)
		}
		b.WriteString("</hyperlinks>")
	}
	b.WriteString(`<pageMargins left="0.7" right="0.7" top="0.75" bottom="0.75" header="0.3" footer="0.3"/>`)
	if len(s.images) > 0 {
		id := p.AddRel(part, relBase+"drawing", fmt.Sprintf("xl/drawings/drawing%d.xml", n), false)
		b.WriteString(`<drawing r:id="` + id + `"/>`)
	}
	if len(s.comments) > 0 {
		p.AddRel(part, relBase+"comments", fmt.Sprintf("xl/comments%d.xml", n), false)
		id := p.AddRel(part, relBase+"vmlDrawing", fmt.Sprintf("xl/drawings/vmlDrawing%d.vml", n), false)
		b.WriteString(`<legacyDrawing r:id="` + id + `"/>`)
	}
	if len(s.threads) > 0 {
		p.AddRel(part, relThreads, fmt.Sprintf("xl/threadedComments/threadedComment%d.xml", n), false)
	}
	b.WriteString(`</worksheet>`)
	return b.Bytes()
}

func maxKey(m map[int]float64) int {
	k := -1
	for c := range m {
		k = max(k, c)
	}
	return k
}
