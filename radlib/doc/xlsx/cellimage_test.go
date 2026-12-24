package xlsx

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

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
