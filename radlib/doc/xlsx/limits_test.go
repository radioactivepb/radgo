package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

const officeRel = `http://schemas.openxmlformats.org/officeDocument/2006/relationships/`

func commentsBook(t testing.TB, comments string) *Sheet {
	t.Helper()
	return openBytes(t, excelFiles(t, "", "", `<Relationship Id="c1" Type="`+officeRel+`comments" Target="../comments1.xml"/>`,
		map[string]string{"xl/comments1.xml": `<comments xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` + comments + `</comments>`})).Sheets[0]
}

// Comments past a limit give ErrTooLarge with the ones before it, not a
// short list.
func TestCommentsLimits(t *testing.T) {
	const c = `<comment ref="A1" authorId="0"><text><t>x</t></text></comment>`
	const authors = `<authors><author>Ann</author></authors>`
	long := strings.Repeat("x", maxCommentText+1)
	for _, tt := range []struct {
		name, xml string
		n         int
		big       bool
	}{
		{"at the limit", authors + `<commentList>` + strings.Repeat(c, maxImages) + `</commentList>`, maxImages, false},
		{"over", authors + `<commentList>` + strings.Repeat(c, maxImages+1) + `</commentList>`, maxImages, true},
		{"text at the limit", `<commentList><comment ref="A1"><text><t>` + long[1:] + `</t></text></comment></commentList>`, 1, false},
		{"long text", `<commentList>` + c + `<comment ref="A1"><text><t>` + long + `</t></text></comment></commentList>`, 1, true},
		{"unused authors", `<authors>` + strings.Repeat(`<author/>`, maxImages+1) + `</authors><commentList>` + c + `</commentList>`, 1, false},
		{"unused long author", `<authors><author/><author>` + long + `</author></authors><commentList>` + c + `</commentList>`, 1, false},
		{"a long author", `<authors><author/><author>` + long + `</author></authors><commentList>` + c + `<comment ref="B1" authorId="1"/></commentList>`, 1, true},
		{"an author too far", `<authors>` + strings.Repeat(`<author/>`, maxImages+1) + `</authors><commentList>` + c + fmt.Sprintf(`<comment ref="B1" authorId="%d"/>`, maxImages) + `</commentList>`, 1, true},
	} {
		cs, err := commentsBook(t, tt.xml).Comments()
		if len(cs) != tt.n || errors.Is(err, ErrTooLarge) != tt.big || err != nil != tt.big {
			t.Errorf("%s: %d comments, %v", tt.name, len(cs), err)
		}
	}
}

func TestImagesLimit(t *testing.T) {
	const pic = `<oneCellAnchor><from><col>0</col><row>0</row></from><ext cx="1" cy="1"/><pic><blipFill><blip r:embed="i1"/></blipFill></pic></oneCellAnchor>`
	for _, over := range []int{0, 1} {
		s := openBytes(t, excelFiles(t, "", "", `<Relationship Id="d1" Type="`+officeRel+`drawing" Target="../drawings/drawing1.xml"/>`,
			map[string]string{
				"xl/drawings/drawing1.xml":            `<wsDr xmlns:r="` + strings.TrimSuffix(officeRel, "/") + `">` + strings.Repeat(pic, maxImages+over) + `</wsDr>`,
				"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="i1" Type="` + officeRel + `image" Target="../media/i.png"/></Relationships>`,
				"xl/media/i.png":                      "png",
			})).Sheets[0]
		imgs, err := s.Images()
		if len(imgs) != maxImages || errors.Is(err, ErrTooLarge) != (over == 1) || err != nil != (over == 1) {
			t.Errorf("%d over: %d images, %v", over, len(imgs), err)
		}
	}
}

// stringsBook is a workbook whose cell A1 is shared string 0 with style 0
// and whose workbook part has the given relationships besides the sheet's.
func stringsBook(t testing.TB, rels string, parts map[string]string) []byte {
	t.Helper()
	const ns = ` xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
	const relNS = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	files := map[string]string{
		"[Content_Types].xml":        `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"_rels/.rels":                relNS + `<Relationship Id="r1" Type="` + officeRel + `officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<workbook` + ns + ` xmlns:r="` + strings.TrimSuffix(officeRel, "/") + `"><sheets><sheet name="S" r:id="s1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": relNS + `<Relationship Id="s1" Type="` + officeRel + `worksheet" Target="s.xml"/>` + rels + `</Relationships>`,
		"xl/s.xml":                   `<worksheet` + ns + `><sheetData><row r="1"><c r="A1" t="s" s="0"><v>0</v></c></row></sheetData></worksheet>`,
	}
	for k, v := range parts {
		files["xl/"+k] = v
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The shared strings and the styles are read once, from the first good
// part, however many relationships name one.
func TestRepeatedPartRels(t *testing.T) {
	sst := func(s string) string { return `<sst><si><t>` + s + `</t></si></sst>` }
	styles := func(f string) string {
		return `<styleSheet><numFmts><numFmt numFmtId="200" formatCode="` + f + `"/></numFmts><cellXfs><xf numFmtId="200"/></cellXfs></styleSheet>`
	}
	rel := func(kind, target string) string {
		return `<Relationship Id="x" Type="` + officeRel + kind + `" Target="` + target + `"/>`
	}
	parts := map[string]string{"a.xml": sst("first"), "b.xml": sst("second"), "bad.xml": "<sst><si>",
		"c.xml": styles("0.0"), "d.xml": styles("0.00")}
	data := stringsBook(t, rel("sharedStrings", "bad.xml")+rel("sharedStrings", "a.xml")+rel("sharedStrings", "b.xml")+
		rel("styles", "none.xml")+rel("styles", "c.xml")+rel("styles", "d.xml"), parts)
	rows, err := openBytes(t, data).Sheets[0].Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal(rows.Err())
	}
	if c := rows.Row().Cells; len(c) != 1 || c[0].Value != "first" || c[0].Format != "0.0" {
		t.Errorf("cells %+v", c)
	}
	// The differential formats are read even when the rest of the styles
	// part cannot be: they are read on their own.
	const dxfs = `<dxfs><dxf><font><b/></font></dxf></dxfs>`
	wb := openBytes(t, excelFiles(t, `<conditionalFormatting sqref="A1"><cfRule type="expression" dxfId="0" priority="1"><formula>1</formula></cfRule></conditionalFormatting>`,
		`<cellXfs><xf numFmtId="x"/></cellXfs>`+dxfs, "", nil))
	if cfs, err := wb.Sheets[0].ConditionalFormats(); err != nil || len(cfs) != 1 || cfs[0].Rules[0].Style == nil || !cfs[0].Rules[0].Style.Bold {
		t.Errorf("formats %+v, %v, want a bold style", cfs, err)
	}

	// Without shared strings the cells would lose their text.
	for name, r := range map[string]string{
		"broken":   rel("sharedStrings", "bad.xml"),
		"missing":  rel("sharedStrings", "none.xml"),
		"external": strings.Replace(rel("sharedStrings", "http://x/a.xml"), "/>", ` TargetMode="External"/>`, 1),
	} {
		data := stringsBook(t, r, parts)
		if _, err := Open(bytes.NewReader(data), int64(len(data)), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%s shared strings: %v, want ErrFormat", name, err)
		}
	}

	// Repeats cost no memory: 200 relationships to one 1 MB table.
	parts["a.xml"] = sst(strings.Repeat("x", 1<<20))
	once := stringsBook(t, rel("sharedStrings", "a.xml"), parts)
	many := stringsBook(t, strings.Repeat(rel("sharedStrings", "a.xml"), 200), parts)
	open := func(data []byte) func() {
		return func() { openBytes(t, data) }
	}
	if a, b := allocated(open(once)), allocated(open(many)); b > 2*a {
		t.Errorf("%d bytes allocated for one relationship, %d for 200", a, b)
	}
}

func allocated(f func()) uint64 {
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	f()
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc
}

func TestErrTooManyRulesIsErrTooLarge(t *testing.T) {
	if !errors.Is(ErrTooManyRules, ErrTooLarge) {
		t.Error("ErrTooManyRules does not wrap ErrTooLarge")
	}
}
