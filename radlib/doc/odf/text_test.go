package odf

import (
	"bytes"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// sample.odt and sample.fodt are LibreOffice 24.2 conversions of a DOCX
// written by doc/docx from Markdown; reading them must give that
// Markdown back.
const sampleMD = "# Title words\n\nSome *emphasis*, **strong**, `code`, ~~gone~~ and a [link](https://example.com/a_b).\n\n" +
	"- one\n- two\n    - nested\n- ☒ done\n- ☐ todo\n\n3. three\n4. four\n\n> quoted text\n\n```\ncode block\n  indented\n```\n\n" +
	"| A | B |\n| --- | --- |\n| 1 | *2* |\n\nText with a note.[^1]\n\n![a picture](img)\n\n| merged | x |\n| --- | --- |\n| 1 | 2 |\n\nEnd[^2]\n\n[^1]: The note.\n\n[^2]: An endnote.\n"

func TestReadText(t *testing.T) {
	for _, f := range []string{"testdata/sample.odt", "testdata/sample.fodt"} {
		d, err := ReadTextFile(f, nil)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if got := d.Markdown(func(*docx.Image) string { return "img" }); got != sampleMD {
			t.Errorf("%s:\n%s\nwant:\n%s", f, got, sampleMD)
		}
		if d.Title != "ODF sample" || d.Author != "Tester" || d.Created.IsZero() || d.PageSize.Width != 612 {
			t.Errorf("%s: properties %q %q %v %v", f, d.Title, d.Author, d.Created, d.PageSize)
		}
		var img *docx.Image
		for _, b := range d.Blocks {
			if p, ok := b.(*docx.Paragraph); ok && len(p.Runs) > 0 && p.Runs[0].Image != nil {
				img = p.Runs[0].Image
			}
		}
		if img == nil || img.ContentType != "image/png" || len(img.Data) == 0 || img.Width < 71 || img.Width > 73 {
			t.Errorf("%s: image %+v", f, img)
		}
	}
}

func TestReadTextNoImages(t *testing.T) {
	d, err := ReadTextFile("testdata/sample.odt", &Options{NoImages: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range d.Blocks {
		if p, ok := b.(*docx.Paragraph); ok {
			for _, r := range p.Runs {
				if r.Image != nil && r.Image.Data != nil {
					t.Error("image data loaded")
				}
			}
		}
	}
}

func TestWrongKind(t *testing.T) {
	if _, err := ReadTextFile("testdata/formats.ods", nil); err == nil {
		t.Error("spreadsheet read as text")
	}
	if _, err := ReadSpreadsheetFile("testdata/sample.odt", nil); err == nil {
		t.Error("text read as spreadsheet")
	}
	if _, err := ReadText(bytes.NewReader([]byte("nope")), 4, nil); err == nil {
		t.Error("garbage accepted")
	}
}

func FuzzReadText(f *testing.F) {
	for _, name := range []string{"testdata/sample.odt", "testdata/sample.fodt"} {
		if b, err := os.ReadFile(name); err == nil {
			f.Add(b)
		}
	}
	var headed bytes.Buffer
	if err := WriteFlatText(&headed, headedDocument(f)); err != nil {
		f.Fatal(err)
	}
	f.Add(headed.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := ReadText(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 1 << 20})
		if err != nil {
			return
		}
		d.Text()
		d.Markdown(nil)
		// What was read can be written, as well-formed XML.
		var b bytes.Buffer
		if err := WriteFlatText(&b, d); err == nil {
			wellFormed(t, b.Bytes())
		}
	})
}
