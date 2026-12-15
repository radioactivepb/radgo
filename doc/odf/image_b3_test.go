package odf

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/doc/docx"
)

func TestImageSharedAcrossReferences(t *testing.T) {
	const refs = 50
	img := append([]byte("\x89PNG"), make([]byte, 4<<20)...)
	var body strings.Builder
	for i := 0; i < refs; i++ {
		body.WriteString(`<text:p><draw:frame svg:width="1cm" svg:height="1cm"><draw:image xlink:href="Pictures/a.png"/></draw:frame></text:p>`)
	}
	data := mfODT(t, "", body.String(), map[string][]byte{"Pictures/a.png": img})
	d, err := mfRead(t, data)
	if err != nil {
		t.Fatal(err)
	}
	var first []byte
	n := 0
	for _, bl := range d.Blocks {
		for _, r := range bl.(*docx.Paragraph).Runs {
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
	if n != refs || !bytes.Equal(first[:4], img[:4]) {
		t.Fatalf("got %d images", n)
	}
}
