package docx

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func bhZip(t testing.TB, files map[string][]byte) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, c := range files {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Deflate})
		w.Write(c)
	}
	zw.Close()
	return b.Bytes()
}

const bhW = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`

func bhPkg(extra map[string][]byte, rels string) []byte {
	m := map[string][]byte{
		"[Content_Types].xml":          []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`),
		"_rels/.rels":                  []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels + `</Relationships>`),
	}
	for k, v := range extra {
		m[k] = v
	}
	return bhZip(nil, m)
}

func TestMalformedStylesWrongRoot(t *testing.T) {
	data := bhPkg(map[string][]byte{
		"word/document.xml": []byte(`<w:document ` + bhW + `><w:body><w:p/></w:body></w:document>`),
		"word/styles.xml":   []byte(`<other/>`),
	}, `<Relationship Id="s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`)
	_, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Log(err)
	}
}

func TestMalformedNumberingWrongRoot(t *testing.T) {
	data := bhPkg(map[string][]byte{
		"word/document.xml":  []byte(`<w:document ` + bhW + `><w:body><w:p/></w:body></w:document>`),
		"word/numbering.xml": []byte(`<other/>`),
	}, `<Relationship Id="s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering" Target="numbering.xml"/>`)
	_, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Log(err)
	}
}

func TestMalformedNotesWrongRoot(t *testing.T) {
	data := bhPkg(map[string][]byte{
		"word/document.xml":  []byte(`<w:document ` + bhW + `><w:body><w:p/></w:body></w:document>`),
		"word/footnotes.xml": []byte(`<other/>`),
	}, `<Relationship Id="s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footnotes" Target="footnotes.xml"/>`)
	_, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Log(err)
	}
}

func TestMalformedSdtNoContentBlock(t *testing.T) {
	data := bhPkg(map[string][]byte{
		"word/document.xml": []byte(`<w:document ` + bhW + `><w:body><w:sdt><w:sdtPr/></w:sdt></w:body></w:document>`),
	}, ``)
	_, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Log(err)
	}
}

func TestMalformedSdtNoContentInline(t *testing.T) {
	data := bhPkg(map[string][]byte{
		"word/document.xml": []byte(`<w:document ` + bhW + `><w:body><w:p><w:sdt><w:sdtPr/></w:sdt></w:p></w:body></w:document>`),
	}, ``)
	_, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Log(err)
	}
}

// image read once per reference
func TestImageSharedAcrossReferences(t *testing.T) {
	const refs = 50
	img := bytes.Repeat([]byte{0}, 4<<20)
	var body strings.Builder
	for i := 0; i < refs; i++ {
		body.WriteString(`<w:p><w:r><w:drawing><a:blip xmlns:a="x" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:embed="i"/></w:drawing></w:r></w:p>`)
	}
	data := bhPkg(map[string][]byte{
		"word/document.xml": []byte(`<w:document ` + bhW + `><w:body>` + body.String() + `</w:body></w:document>`),
		"word/media/a.png":  img,
	}, `<Relationship Id="i" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/a.png"/>`)
	t.Logf("file size %d bytes", len(data))
	d, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	var first []byte
	n := 0
	for _, b := range d.Blocks {
		for _, r := range b.(*Paragraph).Runs {
			if r.Image == nil {
				continue
			}
			n++
			if first == nil {
				first = r.Image.Data
			} else if &first[0] != &r.Image.Data[0] {
				t.Fatal("image references do not share one backing array")
			}
		}
	}
	if n != refs {
		t.Fatalf("got %d images, want %d", n, refs)
	}
}
