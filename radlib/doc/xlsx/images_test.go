package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

var smokeDir = flag.String("smokedir", "", "write the smoke-test files to this directory (TestSmokeFiles)")

func testPNG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 128, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func testJPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{200, uint8(x), uint8(y), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// mediaWorkbook writes a workbook with images and comments on its first
// sheet, and returns it with the images as added.
func mediaWorkbook(t testing.TB) ([]byte, []Image, []Comment) {
	t.Helper()
	pngData, jpgData := testPNG(t, 40, 20), testJPEG(t, 64, 48)
	imgs := []Image{
		{Anchor: Anchor{From: Marker{Col: 2, Row: 2}}, Data: pngData, Name: "Logo", AltText: "A gradient"},
		{Anchor: Anchor{From: Marker{Col: 4, Row: 2, DX: 3, DY: 1.5}, To: &Marker{Col: 8, Row: 10, DX: 0, DY: 0}}, Data: jpgData},
		{Anchor: Anchor{From: Marker{DX: 300, DY: 200}, Width: 60, Height: 30, Absolute: true}, Data: pngData, ContentType: "image/png"},
		{Anchor: Anchor{From: Marker{Col: 1, Row: 12}, Width: 90}, Data: pngData},
	}
	comments := []Comment{
		{Col: 1, Row: 1, Author: "Tester", Text: "Tester:\nCheck this value"},
		{Col: 0, Row: 0, Author: "Other", Text: "First cell & <markup>"},
		{Col: 3, Row: 4, Author: "Tester", Text: "Third"},
	}
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("Data")
	s.WriteRow("a", 1)
	s.WriteRow("b", 2)
	for _, img := range imgs {
		if err := s.AddImage(img); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range comments {
		if err := s.AddComment(c); err != nil {
			t.Fatal(err)
		}
	}
	s2, _ := w.NewSheet("More")
	s2.WriteRow("x")
	if err := s2.AddComment(Comment{Col: 0, Row: 0, Author: "Tester", Text: "On sheet two"}); err != nil {
		t.Fatal(err)
	}
	if err := s2.AddImage(Image{Data: jpgData}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), imgs, comments
}

func TestImagesRoundTrip(t *testing.T) {
	data, in, _ := mediaWorkbook(t)
	wb := openBytes(t, data)
	got, err := wb.Sheets[0].Images()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(in) {
		t.Fatalf("got %d images, want %d", len(got), len(in))
	}
	want := []Anchor{
		{From: Marker{Col: 2, Row: 2}, Width: 30, Height: 15},
		{From: Marker{Col: 4, Row: 2, DX: 3, DY: 1.5}, To: &Marker{Col: 8, Row: 10}},
		{From: Marker{DX: 300, DY: 200}, Width: 60, Height: 30, Absolute: true},
		{From: Marker{Col: 1, Row: 12}, Width: 90, Height: 45},
	}
	for i, g := range got {
		if !reflect.DeepEqual(g.Anchor, want[i]) {
			t.Errorf("image %d anchor %+v (to %+v), want %+v", i, g.Anchor, g.Anchor.To, want[i])
		}
		if !bytes.Equal(g.Data, in[i].Data) {
			t.Errorf("image %d data differs", i)
		}
	}
	if got[0].Name != "Logo" || got[0].AltText != "A gradient" || got[1].Name != "Picture 2" {
		t.Errorf("names %q %q %q", got[0].Name, got[0].AltText, got[1].Name)
	}
	if got[0].ContentType != "image/png" || got[1].ContentType != "image/jpeg" {
		t.Errorf("types %q %q", got[0].ContentType, got[1].ContentType)
	}
	// The PNG was added three times from one slice: one part, read once.
	if &got[0].Data[0] != &got[2].Data[0] || &got[0].Data[0] != &got[3].Data[0] {
		t.Error("images of one part do not share data")
	}
	z, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	media := 0
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "xl/media/") {
			media++
		}
	}
	// One PNG and one JPEG, shared between the sheets.
	if media != 2 {
		t.Errorf("%d media parts, want 2", media)
	}
	more, err := wb.Sheets[1].Images()
	if err != nil || len(more) != 1 || more[0].Anchor.Width != 48 || more[0].Anchor.Height != 36 {
		t.Errorf("sheet two: %+v %v", more, err)
	}

	wb, err = Open(bytes.NewReader(data), int64(len(data)), &Options{NoImages: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err = wb.Sheets[0].Images()
	if err != nil || len(got) != 4 || got[0].Data != nil || got[0].ContentType != "image/png" {
		t.Errorf("NoImages: %d images, %v", len(got), err)
	}
}

func TestCommentsRoundTrip(t *testing.T) {
	data, _, in := mediaWorkbook(t)
	wb := openBytes(t, data)
	got, err := wb.Sheets[0].Comments()
	if err != nil {
		t.Fatal(err)
	}
	// Written by row, then column.
	want := []Comment{in[1], in[0], in[2]}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	got, err = wb.Sheets[1].Comments()
	if err != nil || len(got) != 1 || got[0].Text != "On sheet two" {
		t.Errorf("sheet two: %+v %v", got, err)
	}
	// Cells still read as before.
	rows, err := wb.Sheets[0].ReadAll()
	if err != nil || len(rows) != 2 || rows[1][0] != "b" {
		t.Errorf("rows %v %v", rows, err)
	}
	// Shape IDs differ between the sheets' VML drawings.
	z, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	ids := map[string]bool{}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".vml") {
			continue
		}
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		for _, part := range strings.Split(string(b), `id="_x0000_s`)[1:] {
			id, _, _ := strings.Cut(part, `"`)
			if ids[id] {
				t.Errorf("shape ID %s used twice", id)
			}
			ids[id] = true
		}
	}
	if len(ids) != 4 {
		t.Errorf("%d shape IDs, want 4", len(ids))
	}
}

// Comment shape IDs run past one block of 1024.
func TestCommentsManyBlocks(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("A")
	for i := range 1500 {
		if err := s.AddComment(Comment{Col: i % 10, Row: i / 10, Text: "n"}); err != nil {
			t.Fatal(err)
		}
	}
	s2, _ := w.NewSheet("B")
	s2.AddComment(Comment{Text: "x"})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	var vml []string
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, ".vml") {
			rc, _ := f.Open()
			d, _ := io.ReadAll(rc)
			rc.Close()
			vml = append(vml, string(d))
		}
	}
	if len(vml) != 2 || !strings.Contains(vml[0], `data="1,2"`) || !strings.Contains(vml[1], `data="3"`) ||
		!strings.Contains(vml[0], `_x0000_s2049"`) || !strings.Contains(vml[1], `_x0000_s3073"`) {
		t.Error("shape ID blocks wrong")
	}
	wb := openBytes(t, b.Bytes())
	cs, err := wb.Sheets[0].Comments()
	if err != nil || len(cs) != 1500 {
		t.Errorf("%d comments, %v", len(cs), err)
	}
}

func TestAddImageErrors(t *testing.T) {
	pngData := testPNG(t, 4, 4)
	gif := []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("A")
	to := func(c, r int) *Marker { return &Marker{Col: c, Row: r} }
	for i, img := range []Image{
		{},
		{Data: []byte("not an image")},
		{Data: gif},
		{Data: pngData, ContentType: "image/jpeg"},
		{Data: pngData, Anchor: Anchor{From: Marker{Col: -1}}},
		{Data: pngData, Anchor: Anchor{From: Marker{Row: MaxRows}}},
		{Data: pngData, Anchor: Anchor{From: Marker{Col: 3}, To: to(2, 5)}},
		{Data: pngData, Anchor: Anchor{From: Marker{Row: 3}, To: to(2, 2)}},
		{Data: pngData, Anchor: Anchor{From: Marker{Col: 3, DX: 5}, To: &Marker{Col: 3, Row: 1, DX: 4}}},
		{Data: pngData, Anchor: Anchor{To: to(1, 1), Width: 5}},
		{Data: pngData, Anchor: Anchor{To: to(1, 1), Absolute: true}},
		{Data: pngData, Anchor: Anchor{From: Marker{Col: 1}, Absolute: true}},
		{Data: pngData, Anchor: Anchor{Width: -1}},
		{Data: pngData, Anchor: Anchor{Width: 1e12}},
		{Data: pngData, Anchor: Anchor{From: Marker{DX: 1e300}}},
	} {
		if err := s.AddImage(img); err == nil {
			t.Errorf("%d: accepted", i)
		}
	}
	if err := s.AddImage(Image{Data: pngData, ContentType: "image/png"}); err != nil {
		t.Error(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.AddImage(Image{Data: pngData}); err != ErrClosed {
		t.Errorf("after Close: %v", err)
	}
	wb := openBytes(t, b.Bytes())
	imgs, err := wb.Sheets[0].Images()
	if err != nil || len(imgs) != 1 {
		t.Errorf("%d images, %v", len(imgs), err)
	}
}

func TestAddCommentErrors(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("A")
	if err := s.AddComment(Comment{Col: 1, Row: 1, Text: "a"}); err != nil {
		t.Fatal(err)
	}
	for i, c := range []Comment{
		{Col: 1, Row: 1, Text: "again"},
		{Col: -1},
		{Row: MaxRows},
		{Col: MaxCols},
		{Text: strings.Repeat("\U0001F600", 16384)},
	} {
		if err := s.AddComment(c); err == nil {
			t.Errorf("%d: accepted", i)
		}
	}
	// A note at the last cell keeps its VML anchor inside the sheet.
	if err := s.AddComment(Comment{Col: MaxCols - 1, Row: MaxRows - 1, Text: "corner"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.AddComment(Comment{Text: "late"}); err != ErrClosed {
		t.Errorf("after Close: %v", err)
	}
	cs, err := openBytes(t, b.Bytes()).Sheets[0].Comments()
	if err != nil || len(cs) != 2 || cs[1].Text != "corner" {
		t.Errorf("%+v %v", cs, err)
	}
}

// excelDrawing is a drawing part shaped like Excel's: a two-cell picture,
// a one-cell picture in markup compatibility content, a chart frame, a
// group and a shape, which are left out.
const excelDrawing = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">` +
	`<xdr:twoCellAnchor editAs="oneCell"><xdr:from><xdr:col>2</xdr:col><xdr:colOff>12700</xdr:colOff><xdr:row>3</xdr:row><xdr:rowOff>25400</xdr:rowOff></xdr:from><xdr:to><xdr:col>5</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>9</xdr:row><xdr:rowOff>63500</xdr:rowOff></xdr:to>` +
	`<xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="Picture 1" descr="Company logo"><a:extLst><a:ext uri="{FF2B5EF4-FFF2-40B4-BE49-F238E27FC236}"/></a:extLst></xdr:cNvPr><xdr:cNvPicPr><a:picLocks noChangeAspect="1"/></xdr:cNvPicPr></xdr:nvPicPr>` +
	`<xdr:blipFill><a:blip xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:embed="rId1" cstate="print"><a:extLst><a:ext uri="{28A0092B-C50C-407E-A947-70E740481C1C}"/></a:extLst></a:blip><a:stretch><a:fillRect/></a:stretch></xdr:blipFill>` +
	`<xdr:spPr><a:xfrm><a:off x="1231900" y="596900"/><a:ext cx="1828800" cy="1219200"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></xdr:spPr></xdr:pic><xdr:clientData/></xdr:twoCellAnchor>` +
	`<xdr:oneCellAnchor><xdr:from><xdr:col>0</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>12</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from><xdr:ext cx="635000" cy="317500"/>` +
	`<mc:AlternateContent><mc:Choice Requires="a14"><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="3" name="Picture 2"/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId2"/></xdr:blipFill><xdr:spPr/></xdr:pic></mc:Choice>` +
	`<mc:Fallback><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="3" name="Picture 2 fallback"/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId1"/></xdr:blipFill><xdr:spPr/></xdr:pic></mc:Fallback></mc:AlternateContent><xdr:clientData/></xdr:oneCellAnchor>` +
	`<xdr:twoCellAnchor><xdr:from><xdr:col>8</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>1</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from><xdr:to><xdr:col>14</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>15</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:to>` +
	`<xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="4" name="Chart 3"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr><xdr:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/></xdr:xfrm><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" r:id="rId3"/></a:graphicData></a:graphic></xdr:graphicFrame><xdr:clientData/></xdr:twoCellAnchor>` +
	`<xdr:twoCellAnchor><xdr:from><xdr:col>1</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>1</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from><xdr:to><xdr:col>2</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>2</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:to>` +
	`<xdr:grpSp><xdr:nvGrpSpPr><xdr:cNvPr id="5" name="Group 4"/><xdr:cNvGrpSpPr/></xdr:nvGrpSpPr><xdr:grpSpPr/><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="6" name="In group"/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId1"/></xdr:blipFill><xdr:spPr/></xdr:pic></xdr:grpSp><xdr:clientData/></xdr:twoCellAnchor>` +
	`<xdr:absoluteAnchor><xdr:pos x="127000" y="254000"/><xdr:ext cx="1270000" cy="635000"/><xdr:sp macro="" textlink=""><xdr:nvSpPr><xdr:cNvPr id="7" name="Rectangle 6"/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr/></xdr:sp><xdr:clientData/></xdr:absoluteAnchor>` +
	`<xdr:absoluteAnchor><xdr:pos x="127000" y="254000"/><xdr:ext cx="1270000" cy="635000"/><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="8" name="Abs"/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId2"/></xdr:blipFill><xdr:spPr/></xdr:pic><xdr:clientData/></xdr:absoluteAnchor>` +
	`<xdr:oneCellAnchor><xdr:from><xdr:col>0</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>0</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from><xdr:ext cx="1" cy="1"/><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="9" name="Linked"/></xdr:nvPicPr><xdr:blipFill><a:blip r:link="rId4"/></xdr:blipFill></xdr:pic><xdr:clientData/></xdr:oneCellAnchor>` +
	`</xdr:wsDr>`

// excelComments is a comments part shaped like Excel's legacy notes:
// a bold author run, rich text and a phonetic run.
const excelComments = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<comments xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="xr" xmlns:xr="http://schemas.microsoft.com/office/spreadsheetml/2014/revision"><authors><author>Tester</author><author>tc={A1B2}</author></authors><commentList>` +
	`<comment ref="B2" authorId="0" shapeId="0" xr:uid="{00000000-0006-0000-0000-000001000000}"><text><r><rPr><b/><sz val="9"/><color indexed="81"/><rFont val="Tahoma"/><family val="2"/></rPr><t>Tester:</t></r><r><rPr><sz val="9"/><color indexed="81"/><rFont val="Tahoma"/><family val="2"/></rPr><t xml:space="preserve">
Check the total</t></r></text></comment>` +
	`<comment ref="C5" authorId="1" shapeId="0"><text><t>[Threaded comment]

Your version of Excel allows you to read this threaded comment.
Comment:
    Looks good</t><rPh sb="0" eb="1"><t>phonetic</t></rPh></text></comment>` +
	`<comment ref="ZZZ" authorId="0"><text><t>bad ref</t></text></comment>` +
	`<comment ref="A1" authorId="9"><text><t>Line_x000D_end</t></text></comment>` +
	`</commentList></comments>`

func excelMediaFiles(t testing.TB) []byte {
	return excelFiles(t, `<pageMargins left="0.7" right="0.7" top="0.75" bottom="0.75" header="0.3" footer="0.3"/><drawing r:id="rId1"/><legacyDrawing r:id="rId3"/>`, excelStyles,
		`<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/vmlDrawing" Target="../drawings/vmlDrawing1.vml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="../comments1.xml"/><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		map[string]string{
			"xl/drawings/drawing1.xml": excelDrawing,
			"xl/drawings/_rels/drawing1.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image2.jpeg"/><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/>` +
				`<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart" Target="../charts/chart1.xml"/><Relationship Id="rId4" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="file:///C:/pic.png" TargetMode="External"/></Relationships>`,
			"xl/media/image1.png":         string(testPNG(t, 8, 8)),
			"xl/media/image2.jpeg":        string(testJPEG(t, 8, 8)),
			"xl/comments1.xml":            excelComments,
			"xl/drawings/vmlDrawing1.vml": `<xml xmlns:v="urn:schemas-microsoft-com:vml"/>`,
		})
}

func TestReadMediaExcelShaped(t *testing.T) {
	wb := openBytes(t, excelMediaFiles(t))
	imgs, err := wb.Sheets[0].Images()
	if err != nil {
		t.Fatal(err)
	}
	type got struct {
		Name, Alt, CT string
		A             Anchor
		N             int
	}
	var g []got
	for _, im := range imgs {
		g = append(g, got{im.Name, im.AltText, im.ContentType, im.Anchor, len(im.Data)})
	}
	png1, jpg1 := len(testPNG(t, 8, 8)), len(testJPEG(t, 8, 8))
	want := []got{
		{"Picture 1", "Company logo", "image/png", Anchor{From: Marker{Col: 2, Row: 3, DX: 1, DY: 2}, To: &Marker{Col: 5, Row: 9, DY: 5}}, png1},
		{"Picture 2 fallback", "", "image/png", Anchor{From: Marker{Row: 12}, Width: 50, Height: 25}, png1},
		{"Abs", "", "image/jpeg", Anchor{From: Marker{DX: 10, DY: 20}, Width: 100, Height: 50, Absolute: true}, jpg1},
	}
	if !reflect.DeepEqual(g, want) {
		t.Errorf("got  %+v\nwant %+v", g, want)
	}
	cs, err := wb.Sheets[0].Comments()
	if err != nil {
		t.Fatal(err)
	}
	wantC := []Comment{
		{Col: 1, Row: 1, Author: "Tester", Text: "Tester:\nCheck the total"},
		{Col: 2, Row: 4, Author: "tc={A1B2}", Text: "[Threaded comment]\n\nYour version of Excel allows you to read this threaded comment.\nComment:\n    Looks good"},
		{Col: 0, Row: 0, Text: "Line\rend"},
	}
	if !reflect.DeepEqual(cs, wantC) {
		t.Errorf("got  %q\nwant %q", cs, wantC)
	}
	// Sheets without drawings or comments have none.
	if imgs, err := wb.Sheets[1].Images(); err != nil || imgs != nil {
		t.Errorf("sheet two images %v %v", imgs, err)
	}
	if cs, err := wb.Sheets[1].Comments(); err != nil || cs != nil {
		t.Errorf("sheet two comments %v %v", cs, err)
	}
}

func TestReadMediaBroken(t *testing.T) {
	anchor := func(from string) string {
		return `<xdr:oneCellAnchor><xdr:from>` + from + `</xdr:from><xdr:ext cx="12700" cy="12700"/><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="P"/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId1"/></xdr:blipFill></xdr:pic><xdr:clientData/></xdr:oneCellAnchor>`
	}
	for _, tc := range []struct {
		name, drawing string
		n             int
		err           bool
	}{
		{"bad col", anchor(`<xdr:col>x</xdr:col><xdr:row>0</xdr:row>`), 0, false},
		{"negative row", anchor(`<xdr:col>0</xdr:col><xdr:row>-1</xdr:row>`), 0, false},
		{"huge offset", anchor(`<xdr:col>0</xdr:col><xdr:colOff>99999999999999999</xdr:colOff><xdr:row>0</xdr:row>`), 0, false},
		{"no from", `<xdr:oneCellAnchor><xdr:ext cx="1" cy="1"/><xdr:pic><xdr:blipFill><a:blip r:embed="rId1"/></xdr:blipFill></xdr:pic></xdr:oneCellAnchor>`, 0, false},
		{"missing part", strings.ReplaceAll(anchor(`<xdr:col>0</xdr:col><xdr:row>0</xdr:row>`), "rId1", "rId9"), 0, false},
		{"good", anchor(`<xdr:col>0</xdr:col><xdr:row>0</xdr:row>`), 1, false},
		{"truncated", anchor(`<xdr:col>0</xdr:col><xdr:row>0</xdr:row>`)[:80], 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := excelFiles(t, `<drawing r:id="rId1"/>`, "",
				`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
				map[string]string{
					"xl/drawings/drawing1.xml":            `<xdr:wsDr xmlns:xdr="x" xmlns:a="a" xmlns:r="r">` + tc.drawing + map[bool]string{false: `</xdr:wsDr>`}[tc.err],
					"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/></Relationships>`,
					"xl/media/image1.png":                 "png",
				})
			imgs, err := openBytes(t, data).Sheets[0].Images()
			if len(imgs) != tc.n || (err != nil) != tc.err {
				t.Errorf("%d images, err %v", len(imgs), err)
			}
		})
	}
}

// checkMediaWorkbook checks LibreOffice's re-save of mediaWorkbook.
func checkMediaWorkbook(t *testing.T, wb *Workbook) {
	t.Helper()
	imgs, err := wb.Sheets[0].Images()
	if err != nil {
		t.Fatal(err)
	}
	if len(imgs) != 4 {
		t.Fatalf("%d images after LibreOffice", len(imgs))
	}
	for i, im := range imgs {
		if _, _, err := image.DecodeConfig(bytes.NewReader(im.Data)); err != nil {
			t.Errorf("image %d: %v", i, err)
		}
	}
	if a := imgs[0].Anchor; a.From.Col != 2 || a.From.Row != 2 {
		t.Errorf("first image at %+v", a)
	}
	cs, err := wb.Sheets[0].Comments()
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, c := range cs {
		texts = append(texts, CellName(c.Col, c.Row)+"="+c.Text)
	}
	want := "A1=First cell & <markup>|B2=Tester:\nCheck this value|D5=Third"
	if strings.Join(texts, "|") != want {
		t.Errorf("comments %q", texts)
	}
}

// Our files load in LibreOffice, and its re-save reads back: images
// and comments written by a second writer.
func TestMediaLibreOffice(t *testing.T) {
	data, _, _ := mediaWorkbook(t)
	checkMediaWorkbook(t, openBytes(t, soffice.Convert(t, "media.xlsx", data, "xlsx")))
}

func TestMediaLibreOfficeFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "interop", "lo-media.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	checkMediaWorkbook(t, openBytes(t, data))
}

// TestSmokeFiles writes the files of the 0.3 smoke list with
// -smokedir=DIR; without it, it only checks that they can be made.
func TestSmokeFiles(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, &WriterOptions{Title: "radgo smoke test"})
	s, _ := w.NewSheet("Features")
	s.WriteStyledRow(&Style{Bold: true}, "Value", "Noted", "Scale", "Pick", "Over 1.5")
	for i := range 20 {
		v := []any{i*2 - 4, nil, i * i, nil, nil}
		if i == 0 {
			v[1] = "hover me"
		}
		s.WriteRow(v...)
	}
	add := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	add(s.AddImage(Image{Anchor: Anchor{From: Marker{Col: 2, Row: 2}}, Data: testPNG(t, 120, 60), AltText: "PNG at C3"}))
	add(s.AddImage(Image{Anchor: Anchor{From: Marker{Col: 4, Row: 2}, To: &Marker{Col: 8, Row: 10}}, Data: testJPEG(t, 160, 120), AltText: "JPEG over E3:H10"}))
	add(s.AddComment(Comment{Col: 1, Row: 1, Author: "Tester", Text: "Tester:\nThe note on B2"}))
	r := func(s string) Range { rg, _ := ParseRange(s); return rg }
	add(s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{r("A1:A10")}, Rules: []Rule{
		{Type: RuleCellIs, Operator: "greaterThan", Formulas: []string{"5"}, Style: &Style{Fill: rgb(0xC6, 0xEF, 0xCE)}},
		{Type: RuleCellIs, Operator: "lessThan", Formulas: []string{"0"}, Style: &Style{Fill: rgb(0xFF, 0xC7, 0xCE)}},
	}}))
	add(s.AddConditionalFormat(ConditionalFormat{Ranges: []Range{r("C1:C20")}, Rules: []Rule{
		{Type: RuleColorScale, Scale: []ColorStop{{At: Threshold{Type: "min"}, Color: rgb(0xF8, 0x69, 0x6B)}, {At: Threshold{Type: "max"}, Color: rgb(0x63, 0xBE, 0x7B)}}},
		{Type: RuleDataBar, Bar: &DataBar{Min: Threshold{Type: "min"}, Max: Threshold{Type: "max"}, Color: rgb(0x63, 0x8E, 0xC6)}},
	}}))
	add(s.AddValidation(Validation{Ranges: []Range{r("D2")}, Type: "list", List: []string{"Red", "Green", "Blue"}}))
	add(s.AddValidation(Validation{Ranges: []Range{r("E2")}, Type: "decimal", Operator: "greaterThan", Formula1: "1.5", ErrorTitle: "Too small", Error: "Must be over 1.5"}))
	add(w.Close())
	wb := openBytes(t, b.Bytes())
	if imgs, _ := wb.Sheets[0].Images(); len(imgs) != 2 {
		t.Errorf("%d images", len(imgs))
	}
	if *smokeDir != "" {
		if err := os.WriteFile(filepath.Join(*smokeDir, "features.xlsx"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func FuzzDrawing(f *testing.F) {
	f.Add(excelDrawing)
	f.Add(`<xdr:wsDr xmlns:xdr="x"><xdr:twoCellAnchor><xdr:from><xdr:col>1</xdr:col><xdr:row>1</xdr:row></xdr:from><xdr:to><xdr:col>2</xdr:col><xdr:row>2</xdr:row></xdr:to><xdr:pic><xdr:blipFill><a:blip xmlns:a="a" r:embed="rId1" xmlns:r="r"/></xdr:blipFill></xdr:pic></xdr:twoCellAnchor></xdr:wsDr>`)
	f.Fuzz(func(t *testing.T, drawing string) {
		data := excelFiles(t, `<drawing r:id="rId1"/>`, "",
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="../comments1.xml"/>`,
			map[string]string{
				"xl/drawings/drawing1.xml":            drawing,
				"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/></Relationships>`,
				"xl/media/image1.png":                 "png",
				"xl/comments1.xml":                    drawing,
			})
		wb, err := Open(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			return
		}
		imgs, _ := wb.Sheets[0].Images()
		for _, im := range imgs {
			if im.Anchor.From.Col < 0 || im.Anchor.From.Row < 0 || (im.Anchor.To != nil && im.Anchor.To.Col >= MaxCols) {
				t.Fatalf("bad anchor %+v", im.Anchor)
			}
		}
		wb.Sheets[0].Comments()
	})
}

// AddImage copies the data: a reused buffer writes each picture.
func TestAddImageCopies(t *testing.T) {
	a, b2 := testPNG(t, 4, 4), testPNG(t, 4, 4)
	b2 = testPNG(t, 5, 4)
	buf := append([]byte(nil), a...)
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("A")
	to := &Marker{Col: 2, Row: 2}
	if err := s.AddImage(Image{Data: buf, Anchor: Anchor{To: to}}); err != nil {
		t.Fatal(err)
	}
	to.Col = 0 // after AddImage: not used
	buf = append(buf[:0], b2...)
	if err := s.AddImage(Image{Data: buf}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	imgs, err := openBytes(t, b.Bytes()).Sheets[0].Images()
	if err != nil || len(imgs) != 2 {
		t.Fatalf("%d images, %v", len(imgs), err)
	}
	if !bytes.Equal(imgs[0].Data, a) || !bytes.Equal(imgs[1].Data, b2) {
		t.Error("image data changed with the caller's buffer")
	}
	if imgs[0].Anchor.To == nil || imgs[0].Anchor.To.Col != 2 {
		t.Errorf("anchor %+v", imgs[0].Anchor.To)
	}
}

// A sheet with a multiple of 1023 notes keeps its shape IDs in its own
// blocks.
func TestCommentsBlockEdge(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("A")
	for i := range 1024 {
		s.AddComment(Comment{Col: i % 8, Row: i / 8, Text: "n"})
	}
	s2, _ := w.NewSheet("B")
	s2.AddComment(Comment{Text: "x"})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".vml") {
			continue
		}
		rc, _ := f.Open()
		d, _ := io.ReadAll(rc)
		rc.Close()
		v := string(d)
		blocks, _, _ := strings.Cut(strings.SplitN(v, `data="`, 2)[1], `"`)
		for _, part := range strings.Split(v, `id="_x0000_s`)[1:] {
			idText, _, _ := strings.Cut(part, `"`)
			id, _ := strconv.Atoi(idText)
			if id%1024 == 0 || !slices.Contains(strings.Split(blocks, ","), strconv.Itoa(id/1024)) {
				t.Errorf("%s: shape %d outside blocks %s", f.Name, id, blocks)
			}
		}
	}
}

// Image data read by one Images call is bounded by MaxPartSize.
func TestImagesBudget(t *testing.T) {
	var tail, rels strings.Builder
	extra := map[string]string{}
	tail.WriteString(`<xdr:wsDr xmlns:xdr="x" xmlns:a="a" xmlns:r="r">`)
	for i := range 4 {
		fmt.Fprintf(&tail, `<xdr:oneCellAnchor><xdr:from><xdr:col>0</xdr:col><xdr:row>%d</xdr:row></xdr:from><xdr:ext cx="1" cy="1"/><xdr:pic><xdr:blipFill><a:blip r:embed="rId%d"/></xdr:blipFill></xdr:pic></xdr:oneCellAnchor>`, i, i+1)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image%d.png"/>`, i+1, i+1)
		extra[fmt.Sprintf("xl/media/image%d.png", i+1)] = strings.Repeat(string(rune('a'+i)), 1000)
	}
	tail.WriteString(`</xdr:wsDr>`)
	extra["xl/drawings/drawing1.xml"] = tail.String()
	extra["xl/drawings/_rels/drawing1.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`
	data := excelFiles(t, `<drawing r:id="rId1"/>`, "",
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`+
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`, extra)
	wb, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 2500})
	if err != nil {
		t.Fatal(err)
	}
	imgs, err := wb.Sheets[0].Images()
	if !errors.Is(err, ErrTooLarge) || len(imgs) != 2 {
		t.Errorf("%d images, %v", len(imgs), err)
	}
	for _, max := range []int64{0, -1} {
		wb, err = Open(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: max})
		if err != nil {
			t.Fatal(err)
		}
		imgs, err := wb.Sheets[0].Images()
		if err != nil || len(imgs) != 4 || len(imgs[3].Data) != 1000 {
			t.Errorf("limit %d: %d images, %v", max, len(imgs), err)
		}
	}
	// One part over the limit.
	wb, err = Open(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 999})
	if err != nil {
		t.Fatal(err)
	}
	if imgs, err := wb.Sheets[0].Images(); !errors.Is(err, ErrTooLarge) || len(imgs) != 0 {
		t.Errorf("part over limit: %d images, %v", len(imgs), err)
	}
}

// Every drawing and comments part a sheet refers to is read, once.
func TestMediaSeveralParts(t *testing.T) {
	pic := func(row int) string {
		return fmt.Sprintf(`<xdr:wsDr xmlns:xdr="x" xmlns:a="a" xmlns:r="r"><xdr:oneCellAnchor><xdr:from><xdr:col>0</xdr:col><xdr:row>%d</xdr:row></xdr:from><xdr:ext cx="1" cy="1"/><xdr:pic><xdr:blipFill><a:blip r:embed="rId1"/></xdr:blipFill></xdr:pic></xdr:oneCellAnchor></xdr:wsDr>`, row)
	}
	imgRels := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/></Relationships>`
	note := func(ref string) string {
		return `<comments xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><authors><author>A</author></authors><commentList><comment ref="` + ref + `" authorId="0"><text><t>` + strings.Repeat("x", 600) + `</t></text></comment></commentList></comments>`
	}
	const rel = `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/%s" Target="../%s"/>`
	data := excelFiles(t, "", "",
		fmt.Sprintf(rel, 1, "drawing", "drawings/drawing1.xml")+fmt.Sprintf(rel, 2, "drawing", "drawings/drawing2.xml")+fmt.Sprintf(rel, 3, "drawing", "drawings/DRAWING1.xml")+
			fmt.Sprintf(rel, 4, "comments", "comments1.xml")+fmt.Sprintf(rel, 5, "comments", "comments2.xml")+fmt.Sprintf(rel, 6, "comments", "Comments1.XML"),
		map[string]string{
			"xl/drawings/drawing1.xml": pic(1), "xl/drawings/drawing2.xml": pic(2),
			"xl/drawings/_rels/drawing1.xml.rels": imgRels, "xl/drawings/_rels/drawing2.xml.rels": imgRels,
			"xl/media/image1.png": "png",
			"xl/comments1.xml":    note("A1"), "xl/comments2.xml": note("B2"),
		})
	wb := openBytes(t, data)
	imgs, err := wb.Sheets[0].Images()
	if err != nil || len(imgs) != 2 || imgs[1].Anchor.From.Row != 2 || &imgs[0].Data[0] != &imgs[1].Data[0] {
		t.Errorf("images %+v %v", imgs, err)
	}
	cs, err := wb.Sheets[0].Comments()
	if err != nil || len(cs) != 2 || cs[1].Row != 1 {
		t.Errorf("%d comments, %v", len(cs), err)
	}
	// Comment text read is bounded by MaxPartSize in all.
	wb, err = Open(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 1000})
	if err != nil {
		t.Fatal(err)
	}
	cs, err = wb.Sheets[0].Comments()
	if !errors.Is(err, ErrTooLarge) || len(cs) != 1 {
		t.Errorf("budget: %d comments, %v", len(cs), err)
	}
}

// A drawing or comments part past MaxPartSize is ErrTooLarge.
func TestMediaPartTooLarge(t *testing.T) {
	big := strings.Repeat(" ", 5000)
	data := excelFiles(t, "", "",
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="../comments1.xml"/>`,
		map[string]string{
			"xl/drawings/drawing1.xml": `<xdr:wsDr xmlns:xdr="x">` + big + `</xdr:wsDr>`,
			"xl/comments1.xml":         `<comments>` + big + `</comments>`,
		})
	wb, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wb.Sheets[0].Images(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Images: %v", err)
	}
	if _, err := wb.Sheets[0].Comments(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Comments: %v", err)
	}
}

// A relationships part past MaxPartSize is ErrTooLarge too.
func TestMediaRelsTooLarge(t *testing.T) {
	pad := `<Relationship Id="rId9" Type="x" Target="` + strings.Repeat("a", 5000) + `"/>`
	data := excelFiles(t, "", "",
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		map[string]string{
			"xl/drawings/drawing1.xml":            `<xdr:wsDr xmlns:xdr="x"/>`,
			"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + pad + `</Relationships>`,
		})
	wb, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wb.Sheets[0].Images(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Images: %v", err)
	}
}

func TestAddImageWrapsDecodeError(t *testing.T) {
	s, err := NewWriter(io.Discard, nil).NewSheet("s")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddImage(Image{Data: []byte("not a picture")}); !errors.Is(err, image.ErrFormat) {
		t.Errorf("error %v does not wrap image.ErrFormat", err)
	}
}
