package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

func cellImagesWorkbook(t testing.TB) ([]byte, []byte, []byte) {
	png, jpg := testPNG(t, 40, 20), testJPEG(t, 16, 16)
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("Pics")
	for _, row := range [][]any{
		{"Name", "Picture"},
		{"first", CellImage{Data: png, AltText: `A <logo> & "mark"`}},
		{"second", Styled{Value: CellImage{Data: jpg}, Style: &Style{Fill: rgb(1, 2, 3)}}},
		// The same picture again shares its part.
		{"third", CellImage{Data: png, AltText: `A <logo> & "mark"`}, CellImage{Data: png}},
	} {
		if err := s.WriteRow(row...); err != nil {
			t.Fatal(err)
		}
	}
	// A picture placed over the cells shares the part too.
	if err := s.AddImage(Image{Data: png, Anchor: Anchor{From: Marker{Col: 4}}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), png, jpg
}

func TestCellImages(t *testing.T) {
	data, png, jpg := cellImagesWorkbook(t)
	keep(t, "cellimages.xlsx", data)
	s := openBytes(t, data).Sheets[0]
	got, err := s.CellImages()
	if err != nil {
		t.Fatal(err)
	}
	want := []CellImage{
		{Col: 1, Row: 1, Data: png, ContentType: "image/png", AltText: `A <logo> & "mark"`},
		{Col: 1, Row: 2, Data: jpg, ContentType: "image/jpeg"},
		{Col: 1, Row: 3, Data: png, ContentType: "image/png", AltText: `A <logo> & "mark"`},
		{Col: 2, Row: 3, Data: png, ContentType: "image/png"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d pictures: %+v", len(got), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Col != w.Col || g.Row != w.Row || g.ContentType != w.ContentType || g.AltText != w.AltText || !bytes.Equal(g.Data, w.Data) {
			t.Errorf("picture %d: %d,%d %s %q %d bytes", i, g.Col, g.Row, g.ContentType, g.AltText, len(g.Data))
		}
	}
	if imgs, err := s.Images(); err != nil || len(imgs) != 1 {
		t.Errorf("Images: %d %v", len(imgs), err)
	}
	rows, err := s.ReadAll()
	if err != nil || rows[1][0] != "first" || rows[1][1] != "#VALUE!" {
		t.Errorf("rows %q %v", rows, err)
	}

	sheet := partOf(t, data, "xl/worksheets/sheet1.xml")
	inOrder(t, sheet, `<c r="B2" t="e" vm="1"><v>#VALUE!</v></c>`, `vm="2"`, `<c r="B4" t="e" vm="1">`, `<c r="C4" t="e" vm="3">`)
	inOrder(t, partOf(t, data, "xl/metadata.xml"), `<metadataTypes count="1">`, `<futureMetadata name="XLRICHVALUE" count="3">`, `<xlrd:rvb i="2"/>`, `<valueMetadata count="3">`, `<rc t="1" v="2"/>`)
	inOrder(t, partOf(t, data, "xl/richData/rdrichvalue.xml"), `count="3"`, `<rv s="1"><v>0</v><v>5</v><v>A &lt;logo&gt;`, `<rv s="0"><v>1</v><v>5</v></rv>`, `<rv s="0"><v>0</v><v>5</v></rv>`)
	if n := strings.Count(partOf(t, data, "xl/richData/richValueRel.xml"), "<rel "); n != 2 {
		t.Errorf("%d rich value relationships", n)
	}
	for _, name := range []string{"xl/richData/rdrichvaluestructure.xml", "xl/richData/rdRichValueTypes.xml", "xl/richData/_rels/richValueRel.xml.rels", "xl/media/image1.png", "xl/media/image2.jpeg"} {
		if partOf(t, data, name) == "" {
			t.Errorf("no %s", name)
		}
	}
	if partOf(t, data, "xl/media/image3.png") != "" {
		t.Error("a picture was stored twice")
	}

	s = openBytes(t, data).Sheets[0]
	s.wb.maxPart = 10
	if _, err := s.CellImages(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("small budget: %v", err)
	}
}

func TestCellImageErrors(t *testing.T) {
	w := NewWriter(io.Discard, nil)
	s, _ := w.NewSheet("S")
	for _, img := range []CellImage{
		{},
		{Data: []byte("GIF89a")},
		{Data: testPNG(t, 1, 1), AltText: strings.Repeat("x", 32768)},
	} {
		if err := s.WriteRow(img); err == nil {
			t.Errorf("accepted %d bytes", len(img.Data))
		}
	}
}

// LibreOffice opens a workbook with pictures in cells; it has no such
// pictures and shows #VALUE!.
func TestCellImagesLibreOffice(t *testing.T) {
	data, _, _ := cellImagesWorkbook(t)
	csv := string(soffice.Convert(t, "cellimages.xlsx", data, "csv"))
	if !strings.Contains(csv, "first,#VALUE!") {
		t.Errorf("csv %q", csv)
	}
}

// A refused row leaves nothing behind: the workbook is the one written
// without it.
func TestCellImageRefusedRow(t *testing.T) {
	png, jpg := testPNG(t, 4, 4), testJPEG(t, 4, 4)
	write := func(refused bool) []byte {
		var b bytes.Buffer
		w := NewWriter(&b, &WriterOptions{Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		s, _ := w.NewSheet("S")
		if err := s.WriteRow("h1", "h2"); err != nil {
			t.Fatal(err)
		}
		if refused {
			// Each row also has values that must not stay.
			for _, bad := range []CellImage{
				{},
				{Data: []byte("GIF89a")},
				{Data: png, AltText: strings.Repeat("x", 32768)},
			} {
				err := s.WriteStyledRow(&Style{Bold: true}, "a long text only in this row", Link{URL: "https://example.com/"},
					CellImage{Data: jpg, AltText: "of the refused row"}, bad, 1)
				if err == nil {
					t.Fatalf("accepted %d bytes", len(bad.Data))
				}
				if s.NextRow() != 1 {
					t.Fatalf("NextRow %d after a refused row", s.NextRow())
				}
			}
		}
		if err := s.WriteRow("after", CellImage{Data: png, AltText: "kept"}); err != nil {
			t.Fatal(err)
		}
		s.AutoFit()
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	got := write(true)
	if !bytes.Equal(got, write(false)) {
		t.Errorf("refused rows changed the workbook: %s", partOf(t, got, "xl/worksheets/sheet1.xml"))
	}
	s := openBytes(t, got).Sheets[0]
	rows, err := s.ReadAll()
	if err != nil || len(rows) != 2 || rows[1][0] != "after" {
		t.Errorf("rows %q %v", rows, err)
	}
}

// A small picture down a long sheet is ordinary: the limit on the pictures
// over the cells does not apply to pictures in them.
func TestCellImageCount(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("S")
	row := make([]any, 1024)
	for i := range row {
		row[i] = CellImage{Data: testPNG(t, 1, 1)}
	}
	n := maxImages + len(row)
	for range n / len(row) {
		if err := s.WriteRow(row...); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := openBytes(t, b.Bytes()).Sheets[0].CellImages()
	if err != nil || len(got) != n {
		t.Errorf("read %d of %d pictures, %v", len(got), n, err)
	}
}

func TestCellImageLongAltText(t *testing.T) {
	// Each of these is written as 7 bytes.
	alt := strings.Repeat("\x01", maxAltText)
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("S")
	if err := s.WriteRow(CellImage{Data: testPNG(t, 1, 1), AltText: alt}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := openBytes(t, b.Bytes()).Sheets[0].CellImages()
	if err != nil || len(got) != 1 || got[0].AltText != alt {
		t.Errorf("description lost: %d pictures, %v", len(got), err)
	}
}

// richWorkbook is a workbook made by hand whose only sheet has the given
// cells and one picture, described by alt.
type richWorkbook struct {
	cells    string // c elements
	future   string // futureMetadata elements
	blocks   int    // value metadata blocks, all naming the first
	alt      string
	relAttrs string // more attributes of the rich value relationship
	rels     int    // rich value relationships, all naming the picture
	target   string // the picture's part, else i.png
}

const richBlock = `<bk><extLst><ext><rvb i="%d"/></ext></extLst></bk>`

func (r richWorkbook) open(t *testing.T) *Sheet {
	if r.cells == "" {
		r.cells = `<c r="A1" t="e" vm="1"/>`
	}
	if r.future == "" {
		r.future = `<futureMetadata name="XLRICHVALUE">` + fmt.Sprintf(richBlock, 0) + `</futureMetadata>`
	}
	target := r.target
	if target == "" {
		target = "i.png"
	}
	const rels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	rel := func(id, typ, target string) string {
		return `<Relationship Id="` + id + `" Type="x/` + typ + `" Target="` + target + `"/>`
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="png" ContentType="image/png"/></Types>`,
		"_rels/.rels":         rels + rel("r", "officeDocument", "xl/workbook.xml") + `</Relationships>`,
		"xl/workbook.xml":     `<workbook xmlns:r="x"><sheets><sheet name="S" r:id="s"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": rels + rel("s", "worksheet", "s.xml") + rel("m", "sheetMetadata", "m.xml") +
			rel("a", "richValueRel", "rr.xml") + rel("b", "rdRichValue", "rv.xml") + rel("c", "rdRichValueStructure", "st.xml") + `</Relationships>`,
		"xl/s.xml": `<worksheet><sheetData><row r="1">` + r.cells + `</row></sheetData></worksheet>`,
		"xl/m.xml": `<metadata><metadataTypes><metadataType name="XLRICHVALUE"/></metadataTypes>` + r.future +
			`<valueMetadata>` + strings.Repeat(`<bk><rc t="1" v="0"/></bk>`, max(r.blocks, 1)) + `</valueMetadata></metadata>`,
		"xl/rv.xml":            `<rvData><rv s="0"><v>0</v><v>` + r.alt + `</v></rv><rv s="0"><v>0</v><v>second</v></rv></rvData>`,
		"xl/st.xml":            `<rvStructures><s t="_localImage"><k n="_rvRel:LocalImageIdentifier"/><k n="Text"/></s></rvStructures>`,
		"xl/rr.xml":            `<richValueRels>` + strings.Repeat(`<rel `+r.relAttrs+` id="i"/>`, max(r.rels, 1)) + `</richValueRels>`,
		"xl/_rels/rr.xml.rels": rels + rel("i", "image", target) + `</Relationships>`,
		"xl/i.png":             "png",
	} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return openBytes(t, b.Bytes()).Sheets[0]
}

// A description is decoded once, however many value metadata blocks name
// its picture, and the cells that show it share it.
func TestCellImagesSharedDescription(t *testing.T) {
	s := richWorkbook{
		cells:  `<c r="A1" t="e" vm="1"/><c r="B1" t="e" vm="1000"/>`,
		blocks: 1000,
		alt:    "_x0041_" + strings.Repeat("y", 131000),
	}.open(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := s.CellImages()
	runtime.ReadMemStats(&after)
	if err != nil || len(got) != 2 || len(got[0].AltText) != 131001 || got[1].AltText != got[0].AltText || string(got[1].Data) != "png" {
		t.Fatalf("%d pictures, %v", len(got), err)
	}
	// A copy for each block would be over 128 MiB.
	if n := after.TotalAlloc - before.TotalAlloc; n > 32<<20 {
		t.Errorf("allocated %d MiB", n>>20)
	}
}

// Only the first list of rich value blocks is used: following every one for
// every cell block takes the product of the two.
func TestCellImagesOneFutureMetadata(t *testing.T) {
	list := func(i int) string {
		return `<futureMetadata name="XLRICHVALUE">` + fmt.Sprintf(richBlock, i) + `</futureMetadata>`
	}
	got, err := richWorkbook{alt: "first", future: list(0) + list(1)}.open(t).CellImages()
	if err != nil || len(got) != 1 || got[0].AltText != "first" {
		t.Errorf("%+v %v", got, err)
	}
}

// A relationship's attributes are read once, not for every block.
func TestCellImagesManyAttributes(t *testing.T) {
	var attrs strings.Builder
	for i := range 150_000 {
		fmt.Fprintf(&attrs, `a%d="" `, i)
	}
	s := richWorkbook{blocks: 150_000, relAttrs: attrs.String()}.open(t)
	start := time.Now()
	if got, err := s.CellImages(); err != nil || len(got) != 1 {
		t.Fatalf("%d pictures, %v", len(got), err)
	}
	// Reading them for every block takes over 40 seconds.
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
}

// The part a relationship names is looked up once, not for every entry
// naming it: its name can be of any length.
func TestCellImagesLongTarget(t *testing.T) {
	s := richWorkbook{rels: 20_000, target: strings.Repeat("a", 1<<20)}.open(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := s.CellImages()
	runtime.ReadMemStats(&after)
	if err != nil || len(got) != 0 {
		t.Fatalf("%d pictures, %v", len(got), err)
	}
	// Looking the name up each time copies 20 GiB.
	if n := after.TotalAlloc - before.TotalAlloc; n > 256<<20 {
		t.Errorf("allocated %d MiB", n>>20)
	}
}

// WriteRow takes a *CellImage as it takes a CellImage, and a nil one as an
// empty cell.
func TestCellImagePointer(t *testing.T) {
	png := testPNG(t, 4, 4)
	img := CellImage{Data: png, AltText: "logo"}
	style := &Style{Bold: true}
	write := func(rows ...[]any) []byte {
		var b bytes.Buffer
		w := NewWriter(&b, &WriterOptions{Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		s, _ := w.NewSheet("S")
		for _, row := range rows {
			if err := s.WriteRow(row...); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.WriteRow(&CellImage{Data: []byte("GIF89a")}); err == nil {
			t.Error("accepted a GIF")
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	var none *CellImage
	got := write([]any{&img, none, "after", Styled{Value: &img, Style: style}, Styled{Value: none, Style: style}})
	want := write([]any{img, nil, "after", Styled{Value: img, Style: style}, Styled{Value: nil, Style: style}})
	if !bytes.Equal(got, want) {
		t.Errorf("sheet %s", partOf(t, got, "xl/worksheets/sheet1.xml"))
	}
	imgs, err := openBytes(t, got).Sheets[0].CellImages()
	if err != nil || len(imgs) != 2 || imgs[0].AltText != "logo" {
		t.Errorf("pictures %d %v", len(imgs), err)
	}
}
