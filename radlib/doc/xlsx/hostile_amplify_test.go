package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.7 bug hunt: small files and format codes that
// cost seconds or hundreds of megabytes.

const ampT = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"

// ampBook builds a workbook with one sheet, s1, from the pieces given.
func ampBook(t *testing.T, sheets, data, sst, format string) []byte {
	t.Helper()
	rel := func(id, typ, target string) string {
		return `<Relationship Id="` + id + `" Type="` + ampT + typ + `" Target="` + target + `"/>`
	}
	parts := map[string]string{
		"_rels/.rels":                `<Relationships>` + rel("r", "officeDocument", "xl/workbook.xml") + `</Relationships>`,
		"xl/workbook.xml":            `<workbook xmlns:r="x"><sheets>` + sheets + `</sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships>` + rel("s1", "worksheet", "worksheets/sheet1.xml") + rel("st", "styles", "styles.xml") + rel("ss", "sharedStrings", "sharedStrings.xml") + `</Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData>` + data + `</sheetData></worksheet>`,
		"xl/sharedStrings.xml":       `<sst>` + sst + `</sst>`,
		"xl/styles.xml":              `<styleSheet><numFmts><numFmt numFmtId="200" formatCode="` + format + `"/></numFmts><cellXfs><xf numFmtId="0"/><xf numFmtId="200"/></cellXfs></styleSheet>`,
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, s := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const ampSheet = `<sheet name="a" r:id="s1"/>`

func ampOpen(t *testing.T, b []byte) *Workbook {
	t.Helper()
	wb, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return wb
}

// ampCost runs f and fails if it allocates more than maxMB or takes much
// longer than maxTime.
func ampCost(t *testing.T, maxMB uint64, maxTime time.Duration, f func()) {
	t.Helper()
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	d := testutil.Cost(f)
	runtime.ReadMemStats(&b)
	if testutil.RaceEnabled {
		maxTime *= 10
		maxMB *= 2
	}
	if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > maxMB {
		t.Errorf("allocated %d MB, want at most %d", mb, maxMB)
	}
	if d > maxTime {
		t.Errorf("took %v, want at most %v", d, maxTime)
	}
}

func TestLongFormatCodeCost(t *testing.T) {
	for _, c := range []struct {
		name, code string
		v          float64
		calls      int
	}{
		{"literals", strings.Repeat("x", 1000) + "0", 1, 1000},
		{"optional decimals", "0." + strings.Repeat("#", 1000), 1, 2000},
		{"commas", "0" + strings.Repeat(",", 1000), 1, 20000},
		{"fraction digits of a second", "ss." + strings.Repeat("0", 1000), 1.5, 1000},
		{"exponent digits", "0E+" + strings.Repeat("0", 1000), 1, 1000},
	} {
		t.Run(c.name, func(t *testing.T) {
			ampCost(t, 600, 3*time.Second, func() {
				for range c.calls {
					FormatNumber(c.v, c.code, false)
				}
			})
		})
	}
}

// A format of many digits asks for denominators up to 9999, which costs
// about what 999 does. Trying each one would cost ten times as much. The
// two are timed against each other, so a slow machine slows both.
func TestLongFractionCost(t *testing.T) {
	format := func(code string) func() {
		return func() {
			for range 2000 {
				FormatNumber(0.1234567, code, false)
			}
		}
	}
	testutil.CheckRatio(t, 4, format("# ???/???"), format("# ?????/?????"))
	// Two thousand cells stay within a few kilobytes each.
	ampCost(t, 6, time.Minute, format("# ?????/?????"))
}

// Fractions are the closest ones with the digits of the format.
func TestNearestFractionMatchesSearch(t *testing.T) {
	for _, v := range []float64{0, 0.5, 1.0 / 3, 0.1234567, 0.999999, 0.0001, 0.00004, 3.14159265358979, 2.71828, 0.2625, 1234.5678, 1e-9, 0.5000001} {
		for _, digits := range []int{3, 4} {
			maxDen := []int{3: 999, 4: 9999}[digits]
			num, den, best := 0, 1, -1.0
			for d := 1; d <= maxDen; d++ {
				n := float64(int(v*float64(d) + 0.5))
				e := v - n/float64(d)
				if e < 0 {
					e = -e
				}
				if best < 0 || e < best-1e-12 {
					best, num, den = e, int(n), d
				}
			}
			code := strings.Repeat("?", digits) + "/" + strings.Repeat("?", digits)
			gn, gd, ok := strings.Cut(strings.ReplaceAll(FormatNumber(v, code, false), " ", ""), "/")
			want := strconv.Itoa(num) + "/" + strconv.Itoa(den)
			if got := gn + "/" + gd; !ok || num != 0 && got != want {
				t.Errorf("%v as %s: %q, want %q", v, code, got, want)
			}
		}
	}
}

func TestTextFormatRepeatsText(t *testing.T) {
	b := ampBook(t, ampSheet, `<row>`+strings.Repeat(`<c t="s" s="1"><v>0</v></c>`, 20)+`</row>`,
		`<si><t>`+strings.Repeat("a", 64<<10)+`</t></si>`, strings.Repeat("@", 1000))
	s := ampOpen(t, b).Sheets[0]
	ampCost(t, 100, 5*time.Second, func() {
		rows, err := s.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if n := len(rows[0][0]); n > 1<<20 {
			t.Errorf("a cell of %d bytes from a 64 KiB string", n)
		}
	})
}

func TestReadAllTextBound(t *testing.T) {
	b := ampBook(t, ampSheet, strings.Repeat(`<row><c t="s" s="1"><v>0</v></c></row>`, 5000),
		`<si><t>`+strings.Repeat("a", 64<<10)+`</t></si>`, `&quot;x&quot;@`)
	if _, err := ampOpen(t, b).Sheets[0].ReadAll(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("320 MiB of formatted text: %v, want ErrTooLarge", err)
	}
}

func TestSheetListedTwice(t *testing.T) {
	b := ampBook(t, strings.Repeat(ampSheet, 100), "", "", "0")
	if n := len(ampOpen(t, b).Sheets); n != 1 {
		t.Errorf("%d sheets from one part", n)
	}
}

func TestNestedSharedStringsCost(t *testing.T) {
	b := ampBook(t, ampSheet, "", strings.Repeat(`<si>`, 200)+`<t>_x0041_`+strings.Repeat("a", 1<<20)+`</t>`+strings.Repeat(`</si>`, 200), "0")
	ampCost(t, 100, 5*time.Second, func() { ampOpen(t, b) })
}

func TestSharedFormulaBound(t *testing.T) {
	data := `<row><c><f t="shared" si="0">` + `"` + strings.Repeat("x", 4000) + `"</f></c></row>` +
		strings.Repeat(`<row><c><f t="shared" si="0"/></c></row>`, 170000)
	rows, err := ampOpen(t, ampBook(t, ampSheet, data, "", "0")).Sheets[0].Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
	}
	if !errors.Is(rows.Err(), ErrTooLarge) {
		t.Errorf("650 MiB of formulas: %v, want ErrTooLarge", rows.Err())
	}
}

func TestLongNamespaceCost(t *testing.T) {
	data := `<worksheet xmlns="` + strings.Repeat("u", 16<<20) + `"><sheetData/>` + strings.Repeat(`<conditionalFormatting/>`, 5000) + `</worksheet>`
	var in, out bytes.Buffer
	b := ampBook(t, ampSheet, "", "", "0")
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(&out)
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			w, err := z.Create(f.Name)
			if err != nil {
				t.Fatal(err)
			}
			in.WriteString(data)
			w.Write(in.Bytes())
			continue
		}
		if err := z.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	s := ampOpen(t, out.Bytes()).Sheets[0]
	ampCost(t, 200, 2*time.Second, func() {
		if _, err := s.ConditionalFormats(); err != nil {
			t.Error(err)
		}
	})
}

// ampMany builds a workbook of n sheets, each a part of its own with the
// given relationships; extra and bookRels are added to it.
func ampMany(t *testing.T, n int, sheetRels, bookRels string, extra map[string]string, each ...string) *Workbook {
	t.Helper()
	parts := map[string]string{"_rels/.rels": `<Relationships><Relationship Id="r" Type="` + ampT + `officeDocument" Target="xl/workbook.xml"/></Relationships>`}
	var sheets, rels strings.Builder
	rels.WriteString(bookRels)
	for i := range n {
		id := "s" + strconv.Itoa(i)
		sheets.WriteString(`<sheet name="` + id + `" r:id="` + id + `"/>`)
		rels.WriteString(`<Relationship Id="` + id + `" Type="` + ampT + `worksheet" Target="` + id + `.xml"/>`)
		parts["xl/"+id+".xml"] = `<worksheet/>`
		own := ""
		if i < len(each) {
			own = each[i] // a relationship of this sheet alone
		}
		parts["xl/_rels/"+id+".xml.rels"] = `<Relationships>` + sheetRels + own + `</Relationships>`
	}
	parts["xl/workbook.xml"] = `<workbook xmlns:r="x"><sheets>` + sheets.String() + `</sheets></workbook>`
	parts["xl/_rels/workbook.xml.rels"] = `<Relationships>` + rels.String() + `</Relationships>`
	for k, v := range extra {
		parts[k] = v
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, s := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return ampOpen(t, out.Bytes())
}

// A comments part that several sheets refer to is read for each of them.
func TestSheetsSharingAPart(t *testing.T) {
	wb := ampMany(t, 30, `<Relationship Id="c" Type="`+ampT+`comments" Target="c.xml"/>`, "", map[string]string{
		"xl/c.xml": `<comments><authors><author>a</author></authors><commentList><comment ref="A1" authorId="0"><text><t>x</t></text></comment></commentList></comments>`,
	})
	total := 0
	for i := len(wb.Sheets) - 1; i >= 0; i-- {
		c, err := wb.Sheets[i].Comments()
		if err != nil {
			t.Fatal(err)
		}
		total += len(c)
	}
	if total != 30 {
		t.Errorf("%d comments, want one for each of 30 sheets", total)
	}
}

// Past maxRepeatedParts only the first sheet gets a shared part, and the
// others an error rather than nothing.
func TestSheetsSharingALargePart(t *testing.T) {
	rels := `<Relationship Id="c" Type="` + ampT + `comments" Target="c.xml"/><Relationship Id="d" Type="` + ampT + `drawing" Target="d.xml"/>`
	wb := ampMany(t, 300, rels, "", map[string]string{
		"xl/c.xml": `<comments><commentList><comment ref="A1"><text><t>` + strings.Repeat("x", 1<<19) + `</t></text></comment></commentList></comments>`,
		"xl/d.xml": `<wsDr/>`,
	})
	ampCost(t, 100, 5*time.Second, func() {
		for i, s := range wb.Sheets {
			c, err := s.Comments()
			if i == 0 && (err != nil || len(c) != 1) || i > 0 && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("sheet %d: %d comments, %v", i, len(c), err)
			}
			if _, err := s.Images(); i > 0 && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("sheet %d: Images: %v", i, err)
			}
		}
	})
	// No limit: every sheet has its comments.
	wb.maxPart = math.MaxInt64
	if c, err := wb.Sheets[1].Comments(); err != nil || len(c) != 1 {
		t.Errorf("no limit: %d comments, %v", len(c), err)
	}
}

// The bounds leave room for the largest ordinary sheets.
func TestBoundsAllowLargeSheets(t *testing.T) {
	cells := make([]Cell, 1000)
	for i := range cells {
		cells[i] = Cell{Col: i, Type: Number, Value: "45000.123456", Format: "yyyy-mm-dd hh:mm:ss"}
	}
	left := maxReadAllText
	Row{Cells: cells}.strings(&left)
	if left != maxReadAllText {
		t.Errorf("1000 dates took %d bytes off the bound on formatted text", maxReadAllText-left)
	}
	// 900 bytes of formula in every row of a full sheet.
	if used := MaxRows * (900 - freeFormulaBytes); used > maxSharedBytes {
		t.Errorf("a full column with a formula of 900 bytes: %d, past %d", used, maxSharedBytes)
	}
}

func TestWorkbookPartsReadOnce(t *testing.T) {
	rel := func(typ, target string) string {
		return `<Relationship Id="` + target + `" Type="` + typ + `" Target="` + target + `"/>`
	}
	t.Run("persons", func(t *testing.T) {
		parts := map[string]string{"xl/p.xml": `<personList>` + strings.Repeat(`<person displayName="n" id="i"/>`, 20000) + `</personList>`}
		var sheetRels []string
		for i := range 100 {
			n := strconv.Itoa(i)
			parts["xl/t"+n+".xml"] = `<ThreadedComments/>`
			sheetRels = append(sheetRels, rel(ampT+"threadedComment", "t"+n+".xml"))
		}
		// Each sheet has threads of its own.
		wb := ampMany(t, 100, "", rel(ampT+"person", "p.xml"), parts, sheetRels...)
		ampCost(t, 200, 5*time.Second, func() {
			for _, s := range wb.Sheets {
				if _, err := s.Threads(); err != nil {
					t.Fatal(err)
				}
			}
		})
	})
	t.Run("cell pictures", func(t *testing.T) {
		wb := ampMany(t, 100, "", rel(ampT+"sheetMetadata", "m.xml")+
			rel("http://schemas.microsoft.com/office/2022/10/relationships/richValueRel", "v.xml")+
			rel("http://schemas.microsoft.com/office/2017/06/relationships/rdRichValue", "r.xml")+
			rel("http://schemas.microsoft.com/office/2017/06/relationships/rdRichValueStructure", "s.xml"),
			map[string]string{
				"xl/m.xml": `<metadata/>`, "xl/v.xml": `<richValueRels/>`, "xl/s.xml": `<rvStructures/>`,
				"xl/r.xml": `<rvData>` + strings.Repeat(`<rv s="0"><v>0</v></rv>`, 20000) + `</rvData>`,
			})
		ampCost(t, 200, 5*time.Second, func() {
			for _, s := range wb.Sheets {
				if _, err := s.CellImages(); err != nil {
					t.Fatal(err)
				}
			}
		})
	})
}

func TestWholePartsBoundedByFileSize(t *testing.T) {
	for name, b := range map[string][]byte{
		"styles":   ampBook(t, ampSheet, "", "", `0"/>`+strings.Repeat(`<a/>`, 3<<19)+`<numFmt formatCode="0`),
		"workbook": ampBook(t, ampSheet+strings.Repeat(`<a/>`, 3<<19), "", "", "0"),
	} {
		ampCost(t, 200, 5*time.Second, func() {
			_, err := Open(bytes.NewReader(b), int64(len(b)), nil)
			if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) {
				t.Errorf("%s of 1.5M elements in %d bytes: %v", name, len(b), err)
			}
		})
	}
}

// All the sheets have one limit on what they decompress to far past their
// compressed sizes.
func TestSheetsTotal(t *testing.T) {
	space := strings.Repeat(" ", 900<<10)
	sheet := `<worksheet><sheetData><row><c><v>1</v></c></row></sheetData>` + space + `</worksheet>`
	parts := map[string]string{
		"_rels/.rels":                `<Relationships><Relationship Id="r" Type="` + ampT + `officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<workbook xmlns:r="x"><sheets><sheet name="a" r:id="a"/><sheet name="b" r:id="b"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="a" Type="` + ampT + `worksheet" Target="a.xml"/><Relationship Id="b" Type="` + ampT + `worksheet" Target="b.xml"/></Relationships>`,
		"xl/a.xml":                   sheet,
		"xl/b.xml":                   sheet,
	}
	b := ampZipParts(t, parts)
	wb, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxPartSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // a sheet counts once
		if rows, err := wb.Sheets[0].ReadAll(); err != nil || len(rows) != 1 {
			t.Fatalf("first sheet: %d rows, %v", len(rows), err)
		}
	}
	if _, err := wb.Sheets[1].ReadAll(); !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) {
		t.Errorf("second sheet: %v", err)
	}
	for _, s := range ampOpen(t, b).Sheets {
		if _, err := s.ReadAll(); err != nil {
			t.Error(err)
		}
	}
}

func ampZipParts(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, s := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// ampPictures gives each of n sheets a drawing of its own with one picture:
// the part pic(i) names, of size zero bytes.
func ampPictures(t *testing.T, n, size int, pic func(int) string) *Workbook {
	t.Helper()
	extra := map[string]string{}
	var each []string
	for i := range n {
		id := strconv.Itoa(i)
		each = append(each, `<Relationship Id="d" Type="`+ampT+`drawing" Target="d`+id+`.xml"/>`)
		extra["xl/d"+id+".xml"] = `<wsDr xmlns:r="x"><oneCellAnchor><from><col>0</col><row>0</row></from><ext cx="1" cy="1"/>` +
			`<pic><blipFill><blip r:embed="i"/></blipFill></pic></oneCellAnchor></wsDr>`
		extra["xl/_rels/d"+id+".xml.rels"] = `<Relationships><Relationship Id="i" Type="` + ampT + `image" Target="` + pic(i) + `"/></Relationships>`
		extra["xl/"+pic(i)] = strings.Repeat("\x00", size)
	}
	return ampMany(t, n, "", "", extra, each...)
}

// A picture that many sheets show is read at most twice, not once for each.
func TestPictureOnManySheetsCost(t *testing.T) {
	wb := ampPictures(t, 40, 16<<20, func(int) string { return "p.png" })
	var all []Image
	ampCost(t, 150, 5*time.Second, func() {
		for _, s := range wb.Sheets {
			im, err := s.Images()
			if err != nil || len(im) != 1 {
				t.Fatalf("%d images, %v", len(im), err)
			}
			all = append(all, im...)
		}
	})
	for i, im := range all {
		if len(im.Data) != 16<<20 {
			t.Fatalf("sheet %d: %d bytes", i, len(im.Data))
		}
		if i > 1 && &im.Data[0] != &all[1].Data[0] {
			t.Fatalf("sheet %d has a copy of its own", i)
		}
	}
	// A sheet asked again reads its own again.
	wb = ampPictures(t, 1, 100, func(int) string { return "p.png" })
	a, _ := wb.Sheets[0].Images()
	b, _ := wb.Sheets[0].Images()
	if len(a) != 1 || len(b) != 1 || &a[0].Data[0] == &b[0].Data[0] {
		t.Error("one sheet's calls share data")
	}
}

// All the pictures of a workbook have one limit on what they decompress to
// past their compressed sizes.
func TestPicturesTotal(t *testing.T) {
	wb := ampPictures(t, 3, 600<<10, func(i int) string { return "p" + strconv.Itoa(i) + ".png" })
	wb.maxPart, wb.shared.imageLeft = 1<<20, 1<<20
	for range 2 { // a picture counts once
		if im, err := wb.Sheets[0].Images(); err != nil || len(im) != 1 {
			t.Fatalf("first sheet: %d images, %v", len(im), err)
		}
	}
	for _, s := range wb.Sheets[1:] {
		if _, err := s.Images(); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", s.Name, err)
		}
	}
}

// Text that a number format shows as it is takes no memory of its own, so a
// large sheet of texts in cells with such a format is no hostile one.
func TestFormattedTextIsFree(t *testing.T) {
	text := strings.Repeat("x", 100_000)
	for _, format := range []string{"0.00", "mm/dd/yyyy", "General", "@", ""} {
		left := maxReadAllText
		Row{Cells: []Cell{{Type: String, Value: text, Format: format}}}.strings(&left)
		if left != maxReadAllText {
			t.Errorf("%q: %d bytes counted", format, maxReadAllText-left)
		}
	}
	left := maxReadAllText
	Row{Cells: []Cell{{Type: String, Value: text, Format: `0;0;0;"y"@`}}}.strings(&left)
	if left == maxReadAllText {
		t.Error("a format that adds to the text isn't counted")
	}
}

// A negative MaxPartSize, for trusted files, lifts the fixed totals too.
// (The total on over-long formulas, a constant, is tested with them: a
// shared formula of 9,000 bytes on 8,000 rows passes 64 MiB.)
func TestNoLimitLiftsTotals(t *testing.T) {
	long := ampBook(t, ampSheet, `<row><c><f t="shared" si="0">"`+strings.Repeat("x", 9000)+`"</f></c></row>`+
		strings.Repeat(`<row><c><f t="shared" si="0"/></c></row>`, 8000), "", "0")
	for _, max := range []int64{0, -1} {
		wb, err := Open(bytes.NewReader(long), int64(len(long)), &Options{MaxPartSize: max})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := wb.Sheets[0].Rows()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			n++
		}
		rows.Close()
		if err := rows.Err(); max == 0 && !errors.Is(err, ErrTooLarge) || max < 0 && (err != nil || n != 8001) {
			t.Errorf("long shared formulas, MaxPartSize %d: %d rows, %v", max, n, err)
		}
	}

	shared, text := maxSharedBytes, maxReadAllText
	t.Cleanup(func() { maxSharedBytes, maxReadAllText = shared, text })
	maxSharedBytes, maxReadAllText = 1<<16, 1<<16

	formula := `<row><c><f t="shared" si="0">"` + strings.Repeat("x", 4000) + `"</f></c></row>` +
		strings.Repeat(`<row><c><f t="shared" si="0"/></c></row>`, 100)
	formatted := strings.Repeat(`<row><c s="1"><v>1</v></c></row>`, 1000)
	for name, b := range map[string][]byte{
		"shared formulas": ampBook(t, ampSheet, formula, "", "0"),
		"formatted text":  ampBook(t, ampSheet, formatted, "", `0 &quot;`+strings.Repeat("x", 200)+`&quot;`),
	} {
		for _, max := range []int64{0, -1} {
			wb, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxPartSize: max})
			if err != nil {
				t.Fatal(err)
			}
			rows, err := wb.Sheets[0].ReadAll()
			switch {
			case max == 0 && !errors.Is(err, ErrTooLarge):
				t.Errorf("%s: %v, want ErrTooLarge", name, err)
			case max < 0 && (err != nil || len(rows) < 100):
				t.Errorf("%s, no limit: %d rows, %v", name, len(rows), err)
			}
		}
	}
}
