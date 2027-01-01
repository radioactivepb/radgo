package xlsx

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// ErrFormat reports a file that is not a readable XLSX workbook.
var ErrFormat = errors.New("xlsx: not a valid workbook")

// openErr wraps the error of a part that Open or Rows could not read:
// ErrFormat, and ErrTooLarge too for a part past MaxPartSize or
// MaxTotalSize. what names the part, or is "".
func openErr(what string, err error) error {
	if what != "" {
		what += ": "
	}
	if errors.Is(err, opc.ErrTooLarge) {
		return fmt.Errorf("%w: %w: %s%w", ErrFormat, ErrTooLarge, what, err)
	}
	return fmt.Errorf("%w: %s%v", ErrFormat, what, err)
}

// Options configure reading.
type Options struct {
	// MaxPartSize limits the decompressed size of each part of the file
	// (sheets, shared strings), in bytes; 0 means 512 MiB. Parts together
	// have the same limit on what they decompress to far past their
	// compressed sizes: see Open and Sheet.Images. A negative value means
	// no limit, for trusted files only: a zip entry of a few KiB can then
	// decompress to more bytes than memory holds. It also lifts the
	// totals on long and shared formulas (Sheet.Rows), on formatted text
	// (ReadAll) and on comments and drawings that sheets share.
	MaxPartSize int64
	// MaxTotalSize limits what all the parts read may decompress to
	// together, in bytes. 0, the default, and negative values mean no
	// limit, so that large documents open; MaxPartSize applies either way.
	// It counts the bytes that are decompressed, not the sizes the file
	// states, from Open on and over all later calls, such as Sheet.Rows and
	// Sheet.Images. A part read again counts only for what it gives beyond
	// the most read from it before, so reading a sheet twice counts it
	// once; parts that are not read, such as images with
	// NoImages, don't count. Open and the call that passes the limit give
	// an error wrapping ErrTooLarge, and so do later calls that need more
	// of the file.
	//
	// Experimental: new in 1.2.
	MaxTotalSize int64
	// NoImages makes Sheet.Images and Sheet.CellImages skip loading image
	// data (Image.Data and CellImage.Data stay nil).
	NoImages bool
}

// Workbook is an open XLSX (or XLSM) file.
type Workbook struct {
	// Sheets in workbook order, hidden ones included.
	Sheets []*Sheet
	// Date1904 reports the 1904 date system (old Mac files); Cell.Time
	// accounts for it.
	Date1904 bool

	pkg     *opc.Reader
	closer  io.Closer
	strings []string
	formats []string // number format code by cell style index

	// stylesPart is the styles part, read again for differential
	// formats; tails caches each sheet's conditional formats and
	// validations.
	stylesPart string
	// personsPart names the authors of threaded comments.
	personsPart string
	// The parts that describe pictures in cells.
	metadataPart, valueRelPart, richValuePart, structurePart string

	tails    *tailCache
	shared   *sharedParts
	noImages bool
	maxPart  int64 // MaxPartSize with defaults applied
}

// Sheet is a worksheet of a workbook.
type Sheet struct {
	Name string
	// Hidden is set for sheets that Excel hides ("hidden" or "veryHidden").
	Hidden bool

	wb   *Workbook
	part string
}

// OpenFile opens an XLSX file. Close it when done.
func OpenFile(name string, opt *Options) (*Workbook, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	wb, err := Open(f, st.Size(), opt)
	if err != nil {
		f.Close()
		return nil, err
	}
	wb.closer = f
	return wb, nil
}

// Close closes the file opened by OpenFile; for Open it does nothing.
func (wb *Workbook) Close() error {
	if wb.closer != nil {
		return wb.closer.Close()
	}
	return nil
}

// Open reads a workbook's sheet list, shared strings and styles. Sheet
// data is read when asked for. A sheet listed with the same part as one
// before it is left out.
//
// Unless Options.MaxPartSize is negative, the XML parts read (sheets,
// shared strings, comments and so on) may together decompress to
// MaxPartSize beyond 256 times their compressed sizes; a part is counted
// once, however often it is read, and one past the total gives an error
// wrapping ErrTooLarge. So does a part read whole (the workbook, styles
// and relationships) with more than 2,097,152 tags, or more than 524,288
// plus 32 for each byte of the file. Workbooks are far below both.
func Open(r io.ReaderAt, size int64, opt *Options) (*Workbook, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	pkg, err := opc.NewReaderTotal(r, size, o.MaxPartSize, o.MaxTotalSize)
	if err != nil {
		return nil, openErr("", err)
	}
	main, err := pkg.MainPart("/officeDocument")
	if err != nil {
		return nil, openErr("", err)
	}
	wb := &Workbook{pkg: pkg, tails: &tailCache{}, noImages: o.NoImages, maxPart: o.MaxPartSize}
	switch {
	case wb.maxPart == 0:
		wb.maxPart = 512 << 20
	case wb.maxPart < 0:
		wb.maxPart = math.MaxInt64
	}
	b, err := pkg.ReadXML(main)
	if err != nil {
		return nil, openErr("", err)
	}
	var doc struct {
		Pr struct {
			Date1904 string `xml:"date1904,attr"`
		} `xml:"workbookPr"`
		Sheets []struct {
			Name  string     `xml:"name,attr"`
			State string     `xml:"state,attr"`
			Attrs []xml.Attr `xml:",any,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%w: workbook: %v", ErrFormat, err)
	}
	wb.Date1904 = xmlBool(doc.Pr.Date1904)
	rels, err := pkg.Rels(main)
	if err != nil {
		return nil, openErr("", err)
	}
	relByID := map[string]opc.Rel{}
	// sstErr is why the shared strings could not be read: without them
	// cells would lose their text, so Open fails.
	var sstErr error
	for _, rel := range rels {
		relByID[rel.ID] = rel
		if !rel.External {
			for _, p := range []struct {
				typ  string
				part *string
			}{
				{"/person", &wb.personsPart}, {"/sheetMetadata", &wb.metadataPart}, {"/richValueRel", &wb.valueRelPart},
				{"/rdRichValue", &wb.richValuePart}, {"/rdRichValueStructure", &wb.structurePart},
			} {
				if rel.HasType(p.typ) && *p.part == "" {
					*p.part = rel.Target
				}
			}
		}
		if rel.External && rel.HasType("/sharedStrings") {
			sstErr = fmt.Errorf("%w: shared strings outside the file", ErrFormat)
		}
	}
	opc.FirstPart(rels, "/sharedStrings", func(part string) bool {
		wb.strings, sstErr = readSharedStrings(pkg, part)
		return sstErr == nil
	})
	if sstErr != nil {
		return nil, sstErr
	}
	var stylesErr error
	opc.FirstPart(rels, "/styles", func(part string) bool {
		// The differential formats are read on their own, so a part
		// whose cell formats are broken can still have them.
		formats, err := readStyles(pkg, part)
		wb.formats = formats
		if err == nil || wb.stylesPart == "" && pkg.Has(part) {
			wb.stylesPart = part
		}
		// A part refused for the file's size fails the workbook: cells
		// would lose their formats without an error.
		if errors.Is(err, opc.ErrBudget) {
			stylesErr = openErr("styles", err)
			return true
		}
		return err == nil
	})
	// Broken styles are passed over, but not those refused for the total.
	if err := pkg.TotalErr(); err != nil {
		return nil, openErr("", err)
	}
	if stylesErr != nil {
		return nil, stylesErr
	}
	// Each sheet has a part of its own. A file naming one part many times
	// would have it read as often by a program that reads every sheet.
	used := map[string]bool{}
	for _, s := range doc.Sheets {
		var id string
		for _, a := range s.Attrs {
			if a.Name.Local == "id" {
				id = a.Value
			}
		}
		rel, ok := relByID[id]
		if !ok || rel.External || !rel.HasType("/worksheet") {
			continue // chart sheets, dialog sheets, broken references
		}
		if used[partKey(rel.Target)] {
			continue
		}
		used[partKey(rel.Target)] = true
		wb.Sheets = append(wb.Sheets, &Sheet{Name: s.Name, Hidden: s.State == "hidden" || s.State == "veryHidden", wb: wb, part: rel.Target})
	}
	wb.shared = &sharedParts{sheets: slices.Clone(wb.Sheets), imageLeft: wb.maxPart}
	return wb, nil
}

// Sheet returns the sheet with the given name, or nil.
func (wb *Workbook) Sheet(name string) *Sheet {
	for _, s := range wb.Sheets {
		if s.Name == name {
			return s
		}
	}
	for _, s := range wb.Sheets {
		if strings.EqualFold(s.Name, name) {
			return s
		}
	}
	return nil
}

func xmlBool(s string) bool { return s == "1" || s == "true" }

// readSharedStrings reads the shared string table: plain and rich text,
// without phonetic runs.
func readSharedStrings(pkg *opc.Reader, part string) ([]string, error) {
	rc, err := pkg.OpenXML(part)
	if err != nil {
		return nil, openErr("", err)
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var out []string
	var cur strings.Builder
	inSI, inT, skip := false, false, 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, openErr("shared strings", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "rPh":
				skip++
			case "t":
				inT = inSI && skip == 0
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				// Once for each item: one nested in another would give
				// its text again at every level.
				if inSI {
					inSI = false
					out = append(out, unescapeX(cur.String()))
				}
			case "rPh":
				skip--
			case "t":
				inT = false
			}
		case xml.CharData:
			if inT {
				cur.Write(t)
			}
		}
	}
}

// escapedUnit reads a leading _xHHHH_ escape.
func escapedUnit(s string) (rune, bool) {
	if len(s) < 7 || s[0] != '_' || s[1] != 'x' || s[6] != '_' {
		return 0, false
	}
	v, err := strconv.ParseUint(s[2:6], 16, 16)
	return rune(v), err == nil
}

// unescapeX decodes OOXML escapes one UTF-16 code unit at a time.
func unescapeX(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if r, ok := escapedUnit(s[i:]); ok {
			i += 7
			if 0xd800 <= r && r <= 0xdbff {
				if low, ok := escapedUnit(s[i:]); ok && 0xdc00 <= low && low <= 0xdfff {
					r = utf16.DecodeRune(r, low)
					i += 7
				}
			}
			b.WriteRune(r)
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// maxFormatCode is the longest number format code read from a file, in
// bytes. Excel limits codes to 255 characters; longer ones cost time for
// every cell using them, so they are read as "General".
const maxFormatCode = 1024

// readStyles returns the number format code of each cell style (cellXfs).
func readStyles(pkg *opc.Reader, part string) (formats []string, _ error) {
	b, err := pkg.ReadXML(part)
	if err != nil {
		return nil, err
	}
	var doc struct {
		NumFmts []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmts>numFmt"`
		Xfs []struct {
			NumFmtID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	custom := map[int]string{}
	for _, f := range doc.NumFmts {
		if len(f.Code) > maxFormatCode {
			continue // shown as General
		}
		custom[f.ID] = f.Code
	}
	out := make([]string, len(doc.Xfs))
	for i, x := range doc.Xfs {
		if c, ok := custom[x.NumFmtID]; ok {
			out[i] = c
		} else {
			out[i] = builtinFormats[x.NumFmtID]
		}
		if out[i] == "" {
			out[i] = "General"
		}
	}
	return out, nil
}

// CellType is the kind of value a cell holds.
type CellType int

// Cell types. Dates are numbers with a date format (Cell.IsDate).
const (
	Empty CellType = iota
	Number
	String
	Bool
	Error
)

// Cell is a cell's content.
type Cell struct {
	Col, Row int // 0-based
	Type     CellType
	// Value is the stored value: the number as written ("3.5"), the
	// text, "TRUE" or "FALSE", or the error ("#DIV/0!"). For formulas it
	// is the result Excel last calculated.
	Value string
	// Formula is the cell's formula without the leading "=", or "".
	Formula string
	// Format is the number format code, such as "0.00%" or "yyyy-mm-dd";
	// "General" when the cell has none or a code longer than 1024 bytes.
	Format string

	date1904 bool
}

// Name returns the cell's A1-style name.
func (c Cell) Name() string { return CellName(c.Col, c.Row) }

// Float returns a number cell's value.
func (c Cell) Float() (float64, bool) {
	if c.Type != Number {
		return 0, false
	}
	v, err := strconv.ParseFloat(c.Value, 64)
	return v, err == nil
}

// Bool returns a boolean cell's value.
func (c Cell) Bool() bool { return c.Type == Bool && c.Value == "TRUE" }

// IsDate reports whether the cell is a number shown as a date or time.
func (c Cell) IsDate() bool { return c.Type == Number && isDateFormat(c.Format) }

// Time converts a number cell to a time, for cells that IsDate. Times
// carry no time zone in Excel; the result is in UTC.
func (c Cell) Time() (time.Time, bool) {
	v, ok := c.Float()
	if !ok {
		return time.Time{}, false
	}
	return SerialTime(v, c.date1904), true
}

// String returns the cell's value as Excel shows it: numbers and dates
// through their format, booleans as TRUE or FALSE, text as is or through
// its format's text section. A format that shows the text several times
// leaves it as it is when the result would pass 64 KiB.
func (c Cell) String() string {
	if c.Type != Number {
		if c.Type == String && c.Format != "" && c.Format != "General" && c.Format != "@" {
			return formatText(c.Value, c.Format)
		}
		return c.Value
	}
	v, ok := c.Float()
	if !ok {
		return c.Value
	}
	return FormatNumber(v, c.Format, c.date1904)
}

// SerialTime converts an Excel serial date (days since 1899-12-30, or
// since 1904-01-01 in the 1904 system) to a time in UTC. Serials before
// 1900-03-01 account for Excel treating 1900 as a leap year.
func SerialTime(serial float64, date1904 bool) time.Time {
	if math.IsNaN(serial) || math.IsInf(serial, 0) || math.Abs(serial) > 3e6 {
		return time.Time{}
	}
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if date1904 {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	} else if serial < 61 && serial >= 1 {
		serial++ // Excel's fictional 1900-02-29 is serial 60
	}
	days := math.Floor(serial)
	ms := math.Round((serial - days) * 86400e3)
	return base.AddDate(0, 0, int(days)).Add(time.Duration(ms) * time.Millisecond)
}

// TimeSerial converts a time to an Excel serial date in the 1900 system;
// the time zone is ignored (the wall clock time is kept).
func TimeSerial(t time.Time) float64 {
	y, m, d := t.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	// Unix seconds, not time.Duration, which saturates after 292 years.
	days := float64((day.Unix() - base.Unix()) / 86400)
	if days < 61 && days >= 1 {
		days--
	}
	secs := float64(t.Hour()*3600+t.Minute()*60+t.Second()) + float64(t.Nanosecond())/1e9
	return days + secs/86400
}

// Row is one row of a sheet: its cells that have content, in file order
// (column order in files that follow the format).
type Row struct {
	Index int // 0-based
	Cells []Cell
}

// Strings returns the row's cells as displayed (Cell.String), with empty
// strings for columns without a cell, from column A to the last column
// that has one. Once number formats have made 64 MiB of text for the
// row, cells with text show their value as it is.
func (r Row) Strings() []string {
	left := maxRowText
	return r.strings(&left)
}

// Bounds on the text that number formats make: a file holds a code and a
// shared string once, and every cell that uses them gets a result of its
// own. maxReadAllText is ReadAll's for a sheet, maxRowText is Strings'
// for a row.
var maxReadAllText = 1 << 28 // a variable for the tests

const (
	maxRowText = 1 << 26
	// freeCellText of each result does not count: a sheet of 16 million
	// dates or numbers is large, not hostile.
	freeCellText = 64
)

// strings is Strings, taking the bytes of the formatted text off *left.
// Once it is used up, cells with text show their value as it is.
func (r Row) strings(left *int) []string {
	if len(r.Cells) == 0 {
		return nil
	}
	n, ordered := 0, true
	for _, c := range r.Cells {
		ordered = ordered && c.Col >= n
		n = max(n, c.Col+1)
	}
	out := make([]string, n)
	// A file can repeat a cell; the last one is shown, and only it is
	// formatted.
	var last []int
	if !ordered {
		last = make([]int, n)
		for i, c := range r.Cells {
			last[c.Col] = i
		}
	}
	for i, c := range r.Cells {
		if last != nil && last[c.Col] != i {
			continue
		}
		if c.Type == String && *left < 0 {
			out[c.Col] = c.Value
			continue
		}
		out[c.Col] = c.String()
		// Text that a format shows as it is shares the cell's own.
		if c.Type == Number || c.Type == String && out[c.Col] != c.Value {
			*left -= max(len(out[c.Col])-freeCellText, 0)
		}
	}
	return out
}

// Rows reads a sheet row by row, without loading it whole:
//
//	rows, err := sheet.Rows()
//	...
//	defer rows.Close()
//	for rows.Next() {
//		row := rows.Row()
//		...
//	}
//	if err := rows.Err(); err != nil { ... }
type Rows struct {
	s      *Sheet
	rc     io.ReadCloser
	d      *xml.Decoder
	row    Row
	err    error
	next   int // index of the next row when rows omit r
	shared map[string]sharedFormula
	fbytes int // bytes of over-long formulas produced so far
	sbytes int // bytes past freeFormulaBytes of shared formulas
	merged []Range
	done   bool
}

type sharedFormula struct {
	col, row int
	text     string
}

// Rows starts reading the sheet's rows. Unless Options.MaxPartSize is
// negative, reading stops with ErrTooLarge on a sheet whose formulas over
// 8,192 bytes add up to more than 64 MiB, or whose shared formulas add up
// to more than 512 MiB, counting only what each cell's formula has past
// 512 bytes.
func (s *Sheet) Rows() (*Rows, error) {
	rc, err := s.wb.pkg.OpenXML(s.part)
	if err != nil {
		return nil, openErr("", err)
	}
	return &Rows{s: s, rc: rc, d: xml.NewDecoder(rc), shared: map[string]sharedFormula{}}, nil
}

// Close stops reading.
func (r *Rows) Close() error {
	r.done = true
	return r.rc.Close()
}

// Err returns the error that stopped Next, if any.
func (r *Rows) Err() error { return r.err }

// Row returns the row read by the last successful Next. Its Cells slice
// is reused by the next call.
func (r *Rows) Row() Row { return r.row }

// Next reads the next row that has cells (or is listed in the file); it
// returns false at the end of the sheet or on error.
func (r *Rows) Next() bool {
	if r.done || r.err != nil {
		return false
	}
	for {
		tok, err := r.d.Token()
		if err != nil {
			if err != io.EOF {
				r.err = openErr(r.s.Name, err)
			}
			r.done = true
			return false
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "row":
			idx := r.next
			if v := attr(se, "r"); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= MaxRows {
					idx = n - 1
				}
			}
			r.next = idx + 1
			r.row = Row{Index: idx, Cells: r.row.Cells[:0]}
			if err := r.readRow(); err != nil {
				if errors.Is(err, ErrTooLarge) {
					r.err = err
					return false
				}
				r.err = openErr(fmt.Sprintf("%s row %d", r.s.Name, idx+1), err)
				return false
			}
			return true
		case "mergeCell":
			if rg, err := ParseRange(attr(se, "ref")); err == nil {
				r.merged = append(r.merged, rg)
			}
		}
	}
}

// Merged returns the merged cell ranges, which follow the rows in the
// file: complete once Next has returned false.
func (r *Rows) Merged() []Range { return r.merged }

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// readRow reads the cells of a row up to its end tag.
func (r *Rows) readRow() error {
	nextCol := 0
	for {
		tok, err := r.d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "row" {
				return nil
			}
		case xml.StartElement:
			if t.Name.Local != "c" {
				if err := r.d.Skip(); err != nil {
					return err
				}
				continue
			}
			c, err := r.readCell(t, nextCol)
			if err != nil {
				return err
			}
			nextCol = c.Col + 1
			if c.Type != Empty || c.Formula != "" {
				r.row.Cells = append(r.row.Cells, c)
			}
		}
	}
}

func (r *Rows) readCell(se xml.StartElement, col int) (Cell, error) {
	c := Cell{Col: col, Row: r.row.Index, Format: "General", date1904: r.s.wb.Date1904}
	typ := "n"
	for _, a := range se.Attr {
		switch a.Name.Local {
		case "r":
			if cc, _, err := ParseCell(a.Value); err == nil {
				c.Col = cc
			}
		case "t":
			typ = a.Value
		case "s":
			if i, err := strconv.Atoi(a.Value); err == nil && i >= 0 && i < len(r.s.wb.formats) {
				c.Format = r.s.wb.formats[i]
			}
		}
	}
	var v, inline strings.Builder
	var f struct {
		text    strings.Builder
		typ, si string
		present bool
	}
	depth := 0
	where := ""
	for {
		tok, err := r.d.Token()
		if err != nil {
			return c, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "v", "f":
				where = t.Name.Local
				if where == "f" {
					f.present = true
					f.typ, f.si = attr(t, "t"), attr(t, "si")
				}
			case "t":
				where = "t"
			case "rPh":
				if err := r.d.Skip(); err != nil {
					return c, err
				}
				depth--
			}
		case xml.EndElement:
			if depth == 0 {
				c = finishCell(c, typ, v.String(), inline.String(), r, f.present, f.text.String(), f.typ, f.si)
				if r.s.wb.maxPart != math.MaxInt64 && (r.fbytes > maxFormulaBytes || r.sbytes > maxSharedBytes) {
					return c, ErrTooLarge
				}
				return c, nil
			}
			depth--
			where = ""
		case xml.CharData:
			switch where {
			case "v":
				v.Write(t)
			case "f":
				f.text.Write(t)
			case "t":
				inline.Write(t)
			}
		}
	}
}

func finishCell(c Cell, typ, v, inline string, r *Rows, hasF bool, ftext, ftyp, si string) Cell {
	switch typ {
	case "s":
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && i >= 0 && i < len(r.s.wb.strings) {
			c.Type, c.Value = String, r.s.wb.strings[i]
		}
	case "inlineStr":
		c.Type, c.Value = String, unescapeX(inline)
	case "str":
		c.Type, c.Value = String, unescapeX(v)
	case "b":
		c.Type, c.Value = Bool, "FALSE"
		if strings.TrimSpace(v) == "1" {
			c.Value = "TRUE"
		}
	case "e":
		c.Type, c.Value = Error, v
	case "d":
		// ISO 8601 date (rare): store as a serial number.
		if t, err := time.Parse("2006-01-02T15:04:05", strings.TrimSuffix(v, "Z")); err == nil {
			c.Type, c.Value = Number, strconv.FormatFloat(TimeSerial(t), 'g', -1, 64)
		} else if t, err := time.Parse("2006-01-02", v); err == nil {
			c.Type, c.Value = Number, strconv.FormatFloat(TimeSerial(t), 'g', -1, 64)
		}
	default:
		if v = strings.TrimSpace(v); v != "" {
			if _, err := strconv.ParseFloat(v, 64); err == nil {
				c.Type, c.Value = Number, v
			}
		}
	}
	if hasF {
		switch {
		case ftyp == "shared" && si != "":
			if ftext != "" {
				r.shared[si] = sharedFormula{c.Col, c.Row, ftext}
				c.Formula = ftext
			} else if m, ok := r.shared[si]; ok {
				c.Formula = shiftFormula(m.text, c.Col-m.col, c.Row-m.row)
				r.sbytes += max(len(c.Formula)-freeFormulaBytes, 0)
			}
		default:
			c.Formula = ftext
		}
		if len(c.Formula) > 8192 { // Excel's formula limit: only hostile files exceed it
			r.fbytes += len(c.Formula)
		}
	}
	return c
}

// maxFormulaBytes bounds the text of over-long formulas (above Excel's
// 8,192-character limit) one Rows reader produces in total: a shared
// formula is copied into every cell that refers to it.
const maxFormulaBytes = 64 << 20

// A shared formula is stored once and made anew for every cell that uses
// it. A Rows reader counts what each one has past freeFormulaBytes, and
// gives up at maxSharedBytes of that.
const freeFormulaBytes = 512

var maxSharedBytes = 1 << 29 // a variable for the tests

// MaxReadAllCells is the most cells ReadAll returns, counting the empty
// ones that pad rows to their last cell and each empty row as one. A
// small file can describe a vast sparse grid (one cell in column XFD on
// each of many rows); ReadAll refuses such sheets with ErrTooLarge
// rather than allocate gigabytes. Sheet.Rows reads any sheet with
// memory proportional to its cells.
const MaxReadAllCells = 1 << 24

// ErrTooLarge reports a sheet or cell that exceeds a size bound. ReadAll
// returns it for a grid too big to hold; Sheet.Rows reads such sheets.
// Both return it for a sheet whose formulas expand too far (see
// Sheet.Rows). A part of the file over Options.MaxPartSize gives it too, as
// do parts that together are over Options.MaxTotalSize and a file that
// costs far more to read than its size (see Open); from Open, Rows and
// ReadAll such an error also matches ErrFormat.
var ErrTooLarge = errors.New("xlsx: sheet or cell data too large")

// ReadAll reads a whole sheet as displayed (Cell.String): one slice per
// row from the first row, each as long as its last non-empty cell, with
// empty rows as nil. It gives ErrTooLarge for sheets whose padded grid
// would exceed MaxReadAllCells, or, unless Options.MaxPartSize is
// negative, whose number formats would make more than 256 MiB of text,
// not counting 64 bytes for each cell.
func (s *Sheet) ReadAll() ([][]string, error) {
	rows, err := s.Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]string
	budget, text := MaxReadAllCells, maxReadAllText
	if s.wb.maxPart == math.MaxInt64 { // no limit
		text = math.MaxInt
	}
	for rows.Next() {
		r := rows.Row()
		if len(r.Cells) == 0 {
			continue
		}
		// The cost is what this row adds: the empty rows before it and
		// its own padded width. A row whose index goes backwards (the
		// format wants them ascending) adds no rows, so it must not
		// earn budget back.
		width := 0
		for _, c := range r.Cells {
			width = max(width, c.Col+1)
		}
		budget -= max(r.Index-len(out), 0) + width
		if budget < 0 {
			return nil, ErrTooLarge
		}
		for len(out) < r.Index {
			out = append(out, nil)
		}
		row := r.strings(&text)
		if text < 0 {
			return nil, ErrTooLarge
		}
		if r.Index < len(out) {
			out[r.Index] = row // out of order or repeated: the later row wins
			continue
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// shiftFormula moves the relative cell references of a shared formula
// by the offset between the cell using it and the one defining it. It
// runs for every cell that uses one, so it makes one allocation.
func shiftFormula(f string, dc, dr int) string {
	if dc == 0 && dr == 0 {
		return f
	}
	b := make([]byte, 0, len(f)+len(f)/4+8)
	from := 0 // f[from:i] is still to be copied as it is
	for i := 0; i < len(f); {
		c := f[i]
		if c == '"' { // string literal; a doubled quote starts it again
			j := strings.IndexByte(f[i+1:], '"')
			if j < 0 {
				break
			}
			i += j + 2
			continue
		}
		if c == '\'' { // quoted sheet name
			j := strings.IndexByte(f[i+1:], '\'')
			if j < 0 {
				break
			}
			i += j + 2
			continue
		}
		if !isRefStart(c) || i > 0 && isNameChar(f[i-1]) {
			i++
			continue
		}
		j := i
		for j < len(f) && (isNameChar(f[j]) || f[j] == '$') {
			j++
		}
		if j == len(f) || f[j] != '(' && f[j] != '!' { // else a function or sheet name
			if ref, ok := parseRef(f[i:j]); ok {
				b = append(b, f[from:i]...)
				b = ref.appendShifted(b, dc, dr)
				from = j
			}
		}
		i = j
	}
	return string(append(b, f[from:]...))
}

func isRefStart(c byte) bool {
	return c == '$' || (c|0x20) >= 'a' && (c|0x20) <= 'z'
}

func isNameChar(c byte) bool {
	return (c|0x20) >= 'a' && (c|0x20) <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.'
}

// cellRef is an A1 reference in a formula.
type cellRef struct {
	col, row       int
	absCol, absRow bool
}

// parseRef parses tok as an A1 reference, such as "$B7".
func parseRef(tok string) (r cellRef, ok bool) {
	i := 0
	if tok[0] == '$' {
		r.absCol = true
		i++
	}
	letters := i
	for i < len(tok) && (tok[i]|0x20) >= 'a' && (tok[i]|0x20) <= 'z' {
		if r.col = r.col*26 + int(tok[i]|0x20-'a') + 1; r.col > MaxCols {
			return r, false
		}
		i++
	}
	if i == letters {
		return r, false
	}
	if i < len(tok) && tok[i] == '$' {
		r.absRow = true
		i++
	}
	for ; i < len(tok); i++ {
		if tok[i] < '0' || tok[i] > '9' {
			return r, false
		}
		if r.row = r.row*10 + int(tok[i]-'0'); r.row > MaxRows {
			return r, false
		}
	}
	r.col--
	r.row--
	return r, r.row >= 0
}

// appendShifted appends the reference with its relative parts shifted.
func (r cellRef) appendShifted(b []byte, dc, dr int) []byte {
	if !r.absCol {
		r.col += dc
	}
	if !r.absRow {
		r.row += dr
	}
	if r.col < 0 || r.row < 0 || r.col >= MaxCols || r.row >= MaxRows {
		return append(b, "#REF!"...)
	}
	if r.absCol {
		b = append(b, '$')
	}
	b = append(b, ColumnName(r.col)...)
	if r.absRow {
		b = append(b, '$')
	}
	return strconv.AppendInt(b, int64(r.row)+1, 10)
}
